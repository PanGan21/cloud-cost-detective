package bigquery

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"

	"golang.org/x/oauth2"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Values of the requests of section 5.12.7.
const (
	pageRows = 10_000
	// waitMs is lower than the time limit of 30 seconds of a request, so that BigQuery answers first.
	waitMs = 20_000
)

// client sends the requests of one test or one fetch through the guards.
type client struct {
	http     *http.Client
	guard    *guard
	token    oauth2.TokenSource
	tokenErr *lastError
	ref      TableRef
	auth     string
}

// baseTransport is the network transport. It ignores the proxy environment variables (section 10.1, item 11).
func baseTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: retry.ConnectTimeout}).DialContext
	t.TLSHandshakeTimeout = retry.ConnectTimeout
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	t.Proxy = nil
	return t
}

// newClient signs in and returns the client of a connection. The guards are outside the retries and outside the
// token transport, so that a blocked request gives one log entry, no new try, and no token request.
func (c *Connector) newClient(ctx context.Context, conn connectors.Connection, cfg Config, ref TableRef) (*client, error) {
	ops := c.AllowedOperations()
	tokenErr := &lastError{next: newGuard(c.retry(), tokenHost, ops, ref, 0, c.log, conn.ID)}
	src, err := tokenSource(ctx, cfg, conn.Secret, &http.Client{Transport: tokenErr, CheckRedirect: noRedirect})
	if err != nil {
		return nil, err
	}
	g := newGuard(&oauth2.Transport{Source: src, Base: c.retry()}, bigQueryHost, ops, ref, cfg.limitBytes(), c.log, conn.ID)
	return &client{
		http:  &http.Client{Transport: g, CheckRedirect: noRedirect},
		guard: g, token: src, tokenErr: tokenErr, ref: ref, auth: cfg.Auth,
	}, nil
}

// retry is the retry transport of section 5.9.3 over the network transport.
func (c *Connector) retry() http.RoundTripper {
	r := retry.New(rewind{c.transport()})
	c.tune(r)
	return r
}

// noRedirect makes the client follow no redirect. The retry transport changes a 3xx answer into an error.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// rewind gives each try of a request a new copy of its body, because the retry transport sends one request again.
type rewind struct{ next http.RoundTripper }

func (r rewind) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		req = req.Clone(req.Context())
		req.Body = body
	}
	return r.next.RoundTrip(req)
}

// signIn gets the first token. The test and the fetch call it first, so that a refused sign-in has its own text.
func (cl *client) signIn(ctx context.Context) error {
	if _, err := cl.token.Token(); err != nil {
		if terr := cl.tokenErr.get(); terr != nil {
			err = terr
		}
		var u *url.Error
		var re *oauth2.RetrieveError
		if ctx.Err() == nil && !errors.As(err, &u) && !errors.As(err, &re) && !errors.Is(err, connectors.ErrBlocked) {
			return domain.Errorf(domain.KindInvalid, renewFix(cl.auth), "The Google credentials are not valid.")
		}
		return cl.failure(ctx, err)
	}
	return nil
}

// lastError keeps the last transport error of the token requests. The oauth2 library formats this error with %v,
// so the error of Token no longer shows a network failure.
type lastError struct {
	next http.RoundTripper
	mu   sync.Mutex
	err  error
}

func (l *lastError) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := l.next.RoundTrip(req)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.err = nil
	if err != nil {
		l.err = &url.Error{Op: req.Method, URL: "https://" + req.URL.Host, Err: err}
	}
	return res, err
}

func (l *lastError) get() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// statusError is a BigQuery answer with a status that is not 2xx. reason is the first reason of the error body.
// The connector never shows the message of the body, because it can contain table data.
type statusError struct {
	code   int
	reason string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("BigQuery answered with the status %d", e.code)
}

// getTable sends tables.get.
func (cl *client) getTable(ctx context.Context) (tableAnswer, error) {
	var t tableAnswer
	p := "/bigquery/v2/projects/" + cl.ref.Project + "/datasets/" + cl.ref.Dataset + "/tables/" + cl.ref.Table
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+bigQueryHost+p, nil)
	if err != nil {
		return t, err
	}
	return t, cl.send(ctx, req, &t)
}

// postQuery sends jobs.query. It is the only POST of the connector (section 10.1, item 5).
func postQuery(ctx context.Context, cl *client, body queryRequest) (queryAnswer, error) {
	var a queryAnswer
	body.RequestID = newRequestID()
	b, err := json.Marshal(body)
	if err != nil {
		return a, err
	}
	u := "https://" + bigQueryHost + "/bigquery/v2/projects/" + cl.ref.Project + "/queries"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return a, err
	}
	req.Header.Set("Content-Type", "application/json")
	return a, cl.send(ctx, req, &a)
}

// getResults sends getQueryResults for the next page of a job, or to wait for the job.
func (cl *client) getResults(ctx context.Context, job, location, pageToken string) (queryAnswer, error) {
	var a queryAnswer
	q := url.Values{"location": {location}, "maxResults": {strconv.Itoa(pageRows)}, "timeoutMs": {strconv.Itoa(waitMs)}}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	u := url.URL{Scheme: "https", Host: bigQueryHost, Path: "/bigquery/v2/projects/" + cl.ref.Project + "/queries/" + job, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return a, err
	}
	return a, cl.send(ctx, req, &a)
}

// query runs one query and gives each row to each. It follows the pages and waits for the job (section 5.12.7,
// request 5). It returns the first answer, for example for totalBytesProcessed of a dry run.
func (cl *client) query(ctx context.Context, body queryRequest, each func(row []string) error) (queryAnswer, error) {
	first, err := postQuery(ctx, cl, body)
	if err != nil {
		return first, err
	}
	a := first
	for {
		if a.JobComplete {
			for _, r := range a.Rows {
				row := make([]string, len(r.F))
				for i, f := range r.F {
					if f.V != nil {
						row[i] = *f.V
					}
				}
				if err := each(row); err != nil {
					return first, err
				}
			}
			if a.PageToken == "" || body.DryRun {
				return first, nil
			}
		}
		if first.JobReference.JobID == "" {
			return first, errNotBigQuery
		}
		token := ""
		if a.JobComplete {
			token = a.PageToken
		}
		if a, err = cl.getResults(ctx, first.JobReference.JobID, first.JobReference.Location, token); err != nil {
			return first, err
		}
	}
}

var errNotBigQuery = domain.Errorf(domain.KindUpstream, "Report this problem.", "The answer is not an answer of the BigQuery API.")

// send sends a request and decodes the JSON body of a 2xx answer into v. A status that is not 2xx gives a
// *statusError, except 401 and 5xx, which have the same text for each request.
func (cl *client) send(ctx context.Context, req *http.Request, v any) error {
	res, err := cl.http.Do(req)
	if err != nil {
		return cl.failure(ctx, err)
	}
	defer res.Body.Close()
	// The retry transport already read the whole body.
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return cl.failure(ctx, err)
	}
	code := res.StatusCode
	switch {
	case code >= 200 && code < 300:
		if json.Unmarshal(body, v) != nil {
			return errNotBigQuery
		}
		return nil
	case code == http.StatusUnauthorized:
		return cl.refused()
	case code >= 500 || code == http.StatusTooManyRequests:
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "BigQuery had an error (%d).", code))
	}
	var e struct {
		Error struct {
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	s := &statusError{code: code}
	if json.Unmarshal(body, &e) == nil && len(e.Error.Errors) > 0 {
		s.reason = e.Error.Errors[0].Reason
	}
	return s
}

func (cl *client) refused() error {
	return domain.Errorf(domain.KindUpstream, renewFix(cl.auth), "Google refused the sign-in.")
}

// failure changes a transport error into a text of section 5.9.3. The text never has the URL or the error text of a
// request, because they can have the query string or the body of an answer.
func (cl *client) failure(ctx context.Context, err error) error {
	var re *oauth2.RetrieveError
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError(name)
	case errors.As(err, &re):
		if re.Response != nil && (re.Response.StatusCode >= 500 || re.Response.StatusCode == http.StatusTooManyRequests) {
			return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "Google had an error (%d).", re.Response.StatusCode))
		}
		return cl.refused()
	}
	host := requestHost(err)
	switch {
	case errors.Is(err, retry.ErrRedirect):
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "%s sent a redirect to another address.", host)
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "%s sent more than 100 MB in one answer.", host)
	case retry.CertificateError(err):
		return domain.Errorf(domain.KindUpstream, "Check the network of this computer. A proxy or a firewall can change the certificate.", "The certificate of %s is not trusted.", host)
	case errors.Is(err, retry.ErrTimeout):
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "%s did not answer in 30 seconds.", host))
	}
	return connectors.Transient(domain.Errorf(domain.KindUpstream, "Check the network of this computer. Then test again.", "Nothing answers at %s.", host))
}

// requestHost is the host of the innermost request of err: the token host when the token request failed.
func requestHost(err error) string {
	host := bigQueryHost
	var u *url.Error
	for errors.As(err, &u) {
		if p, perr := url.Parse(u.URL); perr == nil && (p.Host == tokenHost || p.Host == bigQueryHost) {
			host = p.Host
		}
		err = u.Err
	}
	return host
}

// newRequestID is a random UUID. Thus a retry of jobs.query runs no second query.
func newRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error.
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
