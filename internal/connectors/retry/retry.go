// Package retry is an http.RoundTripper with the limits and the retries of
// section 5.9.3. The Kubernetes and Docker connectors use it under the
// operation guard, because their clients send the requests through a transport.
package retry

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Limits of section 5.9.3.
const (
	RequestTimeout = 30 * time.Second
	ConnectTimeout = 10 * time.Second
	MaxBody        = 100 << 20
	maxRetryAfter  = 60 * time.Second
)

var (
	// ErrTimeout is the error of a try that passed RequestTimeout.
	ErrTimeout = errors.New("the server did not answer in time")
	// ErrTooLarge is the error of an answer with a body above MaxBody.
	ErrTooLarge = errors.New("the answer is larger than 100 MB")
	// ErrRedirect is the error of an answer with a 3xx status. The client follows no redirect.
	ErrRedirect = errors.New("the server sent a redirect")
)

// Transport sends a request up to three times and reads the whole body of the answer.
type Transport struct {
	Next http.RoundTripper
	// Timeout and Waits are fields only so that tests can make them short.
	Timeout time.Duration
	Waits   []time.Duration // the waits before the second and the third try
}

// New returns a Transport with the limits of section 5.9.3.
func New(next http.RoundTripper) *Transport {
	return &Transport{Next: next, Timeout: RequestTimeout, Waits: []time.Duration{time.Second, 4 * time.Second}}
}

// RoundTrip sends the request again after a network error or the status 429, 502, 503, or 504.
// The answer of the last try has no Retry-After header, so that the caller does not try again.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	for try := 0; ; try++ {
		res, err := t.try(req)
		wait, again := t.retryWait(req.Context(), res, err)
		if !again || try >= len(t.Waits) {
			if res != nil {
				res.Header.Del("Retry-After")
			}
			return res, err
		}
		if wait == 0 {
			wait = t.Waits[try]
		}
		if err := sleep(req.Context(), wait); err != nil {
			return nil, err
		}
	}
}

func (t *Transport) try(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), t.Timeout)
	defer cancel()
	res, err := t.Next.RoundTrip(req.Clone(ctx))
	if err != nil {
		return nil, t.failure(req.Context(), ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return nil, ErrRedirect
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxBody+1))
	if err != nil {
		return nil, t.failure(req.Context(), ctx, err)
	}
	if len(body) > MaxBody {
		return nil, ErrTooLarge
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	res.ContentLength = int64(len(body))
	return res, nil
}

func (t *Transport) failure(parent, try context.Context, err error) error {
	if parent.Err() == nil && try.Err() != nil {
		return ErrTimeout
	}
	return err
}

// retryWait says if a new try is permitted. A wait above 0 comes from Retry-After.
func (t *Transport) retryWait(ctx context.Context, res *http.Response, err error) (time.Duration, bool) {
	if err != nil {
		again := ctx.Err() == nil && !errors.Is(err, ErrTimeout) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrRedirect) && !CertificateError(err)
		return 0, again
	}
	switch res.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return retryAfter(res.Header.Get("Retry-After")), true
	}
	return 0, false
}

// CertificateError reports whether err comes from a certificate that the client does not trust.
func CertificateError(err error) bool {
	var verify *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	return errors.As(err, &verify) || errors.As(err, &authority) || errors.As(err, &hostname) || errors.As(err, &invalid)
}

// retryAfter reads a Retry-After header. It returns 0 when the header is absent, not valid, or above 60 seconds.
func retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	var d time.Duration
	if s, err := strconv.Atoi(v); err == nil {
		d = time.Duration(s) * time.Second
	} else if at, err := http.ParseTime(v); err == nil {
		d = time.Until(at)
	}
	if d <= 0 || d > maxRetryAfter {
		return 0
	}
	return d
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
