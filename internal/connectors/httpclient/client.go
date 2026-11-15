// Package httpclient is the HTTP client of the connectors that read an HTTP API,
// for example Prometheus and OpenCost. It applies the limits, the retries, the
// error texts, and the address rules of sections 5.9.3 and 10.1, item 11.
package httpclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Values of the auth field.
const (
	AuthNone   = "none"
	AuthBasic  = "basic"
	AuthBearer = "bearer"
)

// The fixes for a missing secret. The CLI changes them into its commands.
const (
	FixAddSecret     = "Add the password or the token."
	FixStorePassword = "Store the password, then test again."
	FixStoreToken    = "Store the token, then test again."
)

// Options configure one client.
type Options struct {
	Address      *url.URL // from ParseAddress
	Auth         string   // AuthNone, AuthBasic, or AuthBearer
	Username     string
	Secret       string
	CAFile       string // empty for the system CAs only
	Name         string // the type of the connection in words, for example "Prometheus"
	Connector    string // the connector ID for the log, for example "prometheus"
	ConnectionID string
	Operations   []connectors.Operation
	// BodyTooLargeFix is the fix of the connector for a body above MaxBody (section 5.9.3).
	BodyTooLargeFix string
	Log             *slog.Logger
}

// Client sends GET requests to one server through the operation guard.
type Client struct {
	http      *http.Client
	transport http.RoundTripper
	opts      Options
	base      string
	// Retry has the time limit and the waits, so that tests can make them short.
	Retry *retry.Transport
}

// New returns the client of a connection.
func New(o Options) (*Client, error) {
	tlsConfig, err := tlsConfig(o.CAFile)
	if err != nil {
		return nil, err
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: retry.ConnectTimeout}).DialContext
	t.TLSHandshakeTimeout = retry.ConnectTimeout
	t.TLSClientConfig = tlsConfig
	// The tool ignores the proxy environment variables (section 10.1, item 11).
	t.Proxy = nil
	base := strings.TrimSuffix(o.Address.Path, "/")
	// The guard is outside the retries, so that a blocked request gives one log entry and no new try.
	r := retry.New(t)
	guarded := connectors.Guard(r, o.Operations, o.Address.Host, base, o.Log, o.Connector, o.ConnectionID)
	return &Client{
		http: &http.Client{
			Transport: guarded,
			// The client follows no redirect (section 10.1, item 11). The retry transport changes a 3xx answer into an error.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		transport: guarded,
		opts:      o,
		base:      base,
		Retry:     r,
	}, nil
}

// Transport is the guarded transport of the client.
func (c *Client) Transport() http.RoundTripper { return c.transport }

// Target is the host and the port of the address, for the texts of the user.
func (c *Client) Target() string { return c.opts.Address.Host }

// Get sends GET <base><path> and returns the body of a 2xx answer.
// Each error is a *domain.Error with a text of section 5.9.3, or the error of ctx.
func (c *Client) Get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	u := url.URL{Scheme: c.opts.Address.Scheme, Host: c.opts.Address.Host, Path: c.base + path, RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		// The error of the request has the URL with the query, so the text does not show it.
		return nil, domain.Errorf(domain.KindInvalid, "Change the address of the connection.", "The address of the connection is not valid.")
	}
	switch c.opts.Auth {
	case AuthBasic:
		req.SetBasicAuth(c.opts.Username, c.opts.Secret)
	case AuthBearer:
		req.Header.Set("Authorization", "Bearer "+c.opts.Secret)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, c.failure(ctx, err)
	}
	defer res.Body.Close()
	if err := c.status(res); err != nil {
		return nil, err
	}
	// The retry transport already read the whole body.
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, c.failure(ctx, err)
	}
	return body, nil
}

// StatusError is the error of an answer with a status that is not 2xx.
type StatusError struct {
	Code int
	err  *domain.Error
}

func (e *StatusError) Error() string { return e.err.Error() }
func (e *StatusError) Unwrap() error { return e.err }

// Transient reports a 5xx or 429 answer, which can pass at the next try.
func (e *StatusError) Transient() bool {
	return e.Code >= 500 || e.Code == http.StatusTooManyRequests
}

// Status returns the status of the answer that caused err, or 0.
func Status(err error) int {
	var s *StatusError
	if errors.As(err, &s) {
		return s.Code
	}
	return 0
}

func (c *Client) status(res *http.Response) error {
	code := res.StatusCode
	var e *domain.Error
	switch {
	case code >= 200 && code < 300:
		return nil
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		fix := "Check the user name and the password, or the token."
		if c.opts.Auth == AuthNone || c.opts.Secret == "" {
			fix = FixAddSecret
		}
		e = domain.Errorf(domain.KindUpstream, fix, "The server refused the credentials (%d).", code)
	case code >= 500 || code == http.StatusTooManyRequests:
		e = domain.Errorf(domain.KindUpstream, "Try again later.", "The server had an error (%d).", code)
	default:
		e = domain.Errorf(domain.KindUpstream, "Check the address of the server.", "The server rejected the request (%d).", code)
	}
	return &StatusError{Code: code, err: e}
}

// failure changes a transport error into a text of section 5.9.3. The text never has the URL, because it has the query.
func (c *Client) failure(ctx context.Context, err error) error {
	host := c.opts.Address.Host
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError(c.opts.Name)
	case errors.Is(err, retry.ErrRedirect):
		return domain.Errorf(domain.KindUpstream, "Use the final address of the server.", "The server sent a redirect to another address.")
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, c.opts.BodyTooLargeFix, "The server sent more than 100 MB in one answer.")
	case retry.CertificateError(err):
		return domain.Errorf(domain.KindUpstream, "Add the CA file of the server.", "The certificate of %s is not trusted.", c.opts.Address.Hostname())
	case errors.Is(err, retry.ErrTimeout):
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "%s did not answer in 30 seconds.", host))
	}
	return domain.Errorf(domain.KindUpstream, "Start the server, or start kubectl port-forward to it. Then test again.", "Nothing answers at %s.", host)
}

// tlsConfig trusts the system CAs and the CAs of the optional CA file. The tool has no option to skip the check.
func tlsConfig(caFile string) (*tls.Config, error) {
	if caFile == "" {
		return &tls.Config{MinVersion: tls.VersionTLS12}, nil
	}
	p, err := ExpandHome(caFile)
	if err != nil {
		return nil, err
	}
	pem, err := os.ReadFile(p)
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Check the path of the CA file.", "The tool cannot read the CA file.")
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Remove the CA file, or check the CA certificates of the computer.", "The tool cannot read the CA certificates of the computer.")
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, domain.Errorf(domain.KindInvalid, "Use a PEM file with one or more CA certificates.", "The CA file has no PEM certificate.")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}, nil
}

// ExpandHome changes a leading "~" into the home folder (section 10.1, item 11).
func ExpandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", domain.Errorf(domain.KindInvalid, "Give the full path, for example /home/me/ca.pem.", "The tool cannot find the home folder.")
	}
	return filepath.Join(home, p[1:]), nil
}

// Display writes a path in the home folder with "~", for example ~/.kube/config.
func Display(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if rel, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rel)
	}
	return p
}
