package awsauth

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/aws/ratelimit"
	awsretry "github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/smithy-go/middleware"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
)

// PauseLimit is the time limit for the first byte of an answer and for each pause in its body (sections 5.9.3 and 5.12.3).
const PauseLimit = 30 * time.Second

// ErrPause is the error of an answer that did not start or that paused for longer than the pause limit.
var ErrPause = errors.New("the answer paused for longer than the time limit")

// Waits are the waits before the second and the third try of a request (section 5.9.3).
var Waits = []time.Duration{time.Second, 4 * time.Second}

// HTTPClient returns the HTTP client of an AWS client. It ignores the proxy environment variables, follows no
// redirect, and applies the pause limit. guard is the last transport before the network.
func HTTPClient(guard func(next http.RoundTripper) http.RoundTripper, pause time.Duration) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: retry.ConnectTimeout}).DialContext
	t.TLSHandshakeTimeout = retry.ConnectTimeout
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	// The tool ignores the proxy environment variables (section 10.1, item 11).
	t.Proxy = nil
	return &http.Client{
		Transport: &pauseTransport{next: guard(t), limit: pause},
		// A 301 answer of S3 names the region of the bucket. The SDK reads it as an error.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Retryer tries a request again after each wait: with Waits, up to three times. It tries again after a network
// error, a 5xx answer, and a limit of the requests, for example LimitExceededException of Cost Explorer. With no
// waits, it sends the request one time.
func Retryer(waits []time.Duration) aws.Retryer {
	return awsretry.NewStandard(func(o *awsretry.StandardOptions) {
		o.MaxAttempts = len(waits) + 1
		o.Backoff = backoff(waits)
		o.RateLimiter = ratelimit.None
	})
}

type backoff []time.Duration

func (b backoff) BackoffDelay(attempt int, _ error) (time.Duration, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if attempt < 1 || attempt > len(b) {
		return b[len(b)-1], nil
	}
	return b[attempt-1], nil
}

// Permit decides if an operation of the SDK can run. params is the input of the operation, for example
// *s3.GetObjectInput.
type Permit func(operation string, params any) bool

// Guard is the middleware of section 5.12.8. It runs in the Initialize step, before the SDK signs or sends the
// request. It blocks each operation that permit does not allow, and each request with an empty operation name.
func Guard(permit Permit, log *slog.Logger, connector, connectionID string) func(*middleware.Stack) error {
	mw := middleware.InitializeMiddlewareFunc("OperationGuard", func(ctx context.Context, in middleware.InitializeInput, next middleware.InitializeHandler) (middleware.InitializeOutput, middleware.Metadata, error) {
		op := awsmiddleware.GetOperationName(ctx)
		if op == "" || !permit(op, in.Parameters) {
			log.Warn("operation blocked", "connector", connector, "connection", connectionID, "operation", op)
			return middleware.InitializeOutput{}, middleware.Metadata{}, connectors.ErrBlocked
		}
		return next.HandleInitialize(ctx, in)
	})
	return func(s *middleware.Stack) error { return s.Initialize.Add(mw, middleware.After) }
}

// LogBlocked writes the log entry of a request that a transport guard blocked. It never has the query or the headers.
func LogBlocked(log *slog.Logger, connector, connectionID string, req *http.Request) {
	log.Warn("operation blocked", "connector", connector, "connection", connectionID, "method", req.Method, "path", req.URL.Path)
}

// LimitBody makes a body fail with retry.ErrTooLarge after max bytes (section 5.12.3: lists and manifests).
func LimitBody(res *http.Response, max int64) {
	res.Body = &limitedBody{rc: res.Body, left: max}
}

type limitedBody struct {
	rc   io.ReadCloser
	left int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left < 0 {
		return 0, retry.ErrTooLarge
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.rc.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return 0, retry.ErrTooLarge
	}
	return n, err
}

func (b *limitedBody) Close() error { return b.rc.Close() }

// pauseTransport cancels a request when its answer does not start, or pauses, for longer than limit.
type pauseTransport struct {
	next  http.RoundTripper
	limit time.Duration
}

func (t *pauseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(t.limit, func() { cancel(ErrPause) })
	res, err := t.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		timer.Stop()
		if errors.Is(context.Cause(ctx), ErrPause) {
			err = ErrPause
		}
		cancel(nil)
		return nil, err
	}
	res.Body = &pauseBody{rc: res.Body, ctx: ctx, cancel: cancel, timer: timer, limit: t.limit}
	return res, nil
}

type pauseBody struct {
	rc     io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
	limit  time.Duration
	once   sync.Once
}

func (b *pauseBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 {
		b.timer.Reset(b.limit)
	}
	if err != nil && err != io.EOF && errors.Is(context.Cause(b.ctx), ErrPause) {
		return n, ErrPause
	}
	return n, err
}

func (b *pauseBody) Close() error {
	b.once.Do(func() {
		b.timer.Stop()
		b.cancel(nil)
	})
	return b.rc.Close()
}
