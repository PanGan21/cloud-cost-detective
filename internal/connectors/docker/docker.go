// Package docker is the Docker connector (section 5.9.9). It reads the
// containers of one Docker host through its Unix socket and writes the CPU and
// memory use of the host by its containers as generic metrics.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ID is the connector ID.
const ID = "docker"

// host is the fixed host of each request. The transport sends all requests to the socket.
const host = "docker"

// minAPI is the minor number of the oldest API version: 1.41 (Docker 20.10).
const minAPI = 41

var operations = []connectors.Operation{
	{Method: http.MethodGet, Path: "/version"},
	{Method: http.MethodGet, Path: "/v<version>/info"},
	{Method: http.MethodGet, Path: "/v<version>/containers/json"},
	{Method: http.MethodGet, Path: "/v<version>/containers/<id>/stats"},
}

// DefaultSockets are the socket paths that an empty socket field uses, in this order.
var DefaultSockets = []string{"/var/run/docker.sock", "~/.docker/run/docker.sock"}

var apiVersion = regexp.MustCompile(`^1\.([0-9]+)$`)

// Connector is the Docker connector.
type Connector struct {
	log   *slog.Logger
	now   func() time.Time
	waits []time.Duration // the waits of the retries, short in tests
}

// New returns the Docker connector.
func New(log *slog.Logger) connectors.Connector { return newConnector(log) }

func newConnector(log *slog.Logger) *Connector {
	return &Connector{log: log, now: time.Now, waits: retry.New(nil).Waits}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{
		"The version of Docker, through GET only",
		"The host name, the CPU count, and the memory of the host, through GET only",
		"The list of running containers, through GET only",
		"The CPU and memory use of each running container, through GET only",
	}
}

func (*Connector) AllowedOperations() []connectors.Operation { return operations }

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindMetrics} }

// Config holds the fields of a Docker connection (section 5.9.9).
type Config struct {
	Socket string `json:"socket"` // empty: the first of DefaultSockets that exists
}

// ParseConfig reads the stored fields. A missing key gets its default, and an unknown key is an error.
func ParseConfig(raw json.RawMessage) (Config, error) {
	var c Config
	if len(raw) == 0 {
		return c, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return Config{}, domain.Errorf(domain.KindInvalid, "Save the connection again.", "The configuration has an unknown key or a value of the wrong type.")
	}
	return c, nil
}

// SocketPath is the socket of the connection: the field, else the first default path that exists, else the first default path.
func SocketPath(c Config) (string, error) {
	if c.Socket != "" {
		return httpclient.ExpandHome(c.Socket)
	}
	for _, p := range DefaultSockets {
		p, err := httpclient.ExpandHome(p)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			return p, nil
		}
	}
	return DefaultSockets[0], nil
}

// client sends the requests of one fetch or test to the socket through the guard.
type client struct {
	http    *http.Client
	socket  string
	api     string // for example "1.41"
	version string // for example "20.10.24"
}

// open applies the checks 1, 2, and 4 of section 5.9.9 and reads the API version with GET /version.
func (k *Connector) open(ctx context.Context, c connectors.Connection) (*client, error) {
	cfg, err := ParseConfig(c.Config)
	if err != nil {
		return nil, err
	}
	socket, err := SocketPath(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(socket); errors.Is(err, fs.ErrNotExist) {
		return nil, domain.Errorf(domain.KindUpstream, "Start Docker, or enter the path of its socket.", "No Docker socket at %s.", httpclient.Display(socket))
	}
	dialer := &net.Dialer{Timeout: retry.ConnectTimeout}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, dialProblem(ctx, err, socket)
	}
	if err := conn.Close(); err != nil {
		return nil, dialProblem(ctx, err, socket)
	}
	t := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
	}
	r := retry.New(t)
	r.Waits = k.waits
	cl := &client{http: &http.Client{Transport: connectors.Guard(r, operations, host, "", k.log, ID, c.ID)}, socket: socket}

	var v struct{ Version, APIVersion string }
	if err := cl.get(ctx, "/version", nil, &v); err != nil {
		return nil, err
	}
	m := apiVersion.FindStringSubmatch(v.APIVersion)
	if m == nil {
		return nil, domain.Errorf(domain.KindUpstream, "Report this problem.", "Docker sent an API version that the tool does not know.")
	}
	if minor, err := strconv.Atoi(m[1]); err != nil || minor < minAPI {
		return nil, domain.Errorf(domain.KindUpstream, "Use Docker 20.10 or later.", "Docker %s is too old.", v.Version)
	}
	cl.api, cl.version = v.APIVersion, v.Version
	return cl, nil
}

// get sends GET <path> and reads the JSON answer into v. Each error is a *domain.Error, or the error of ctx.
func (c *client) get(ctx context.Context, path string, query url.Values, v any) error {
	u := url.URL{Scheme: "http", Host: host, Path: path, RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return requestProblem(ctx, err, c.socket)
	}
	defer res.Body.Close()
	if err := statusProblem(res.StatusCode); err != nil {
		return err
	}
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "Docker sent an answer that is not valid.")
	}
	return nil
}

// versioned is the path of an API request, for example /v1.41/info.
func (c *client) versioned(path string) string { return "/v" + c.api + path }

// statusError is the error of an answer with a status that is not 2xx.
type statusError struct {
	code int
	err  *domain.Error
}

func (e *statusError) Error() string { return e.err.Error() }
func (e *statusError) Unwrap() error { return e.err }

func statusProblem(code int) error {
	switch {
	case code >= 200 && code < 300:
		return nil
	case code >= 500 || code == http.StatusTooManyRequests:
		return &statusError{code, domain.Errorf(domain.KindUpstream, "Try again later.", "Docker had an error (%d).", code)}
	}
	return &statusError{code, domain.Errorf(domain.KindUpstream, "Report this problem.", "Docker rejected the request (%d).", code)}
}

func dialProblem(ctx context.Context, err error, socket string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, syscall.EACCES) || errors.Is(err, fs.ErrPermission) {
		return domain.Errorf(domain.KindUpstream, "Add the user to the docker group, or use a user with access to the socket.", "This user cannot open %s.", httpclient.Display(socket))
	}
	return domain.Errorf(domain.KindUpstream, "Start Docker, or enter the path of its socket.", "Docker does not answer at %s.", httpclient.Display(socket))
}

func requestProblem(ctx context.Context, err error, socket string) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError("Docker")
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, "Report this problem. Docker sent more than 100 MB in one answer.", "The server sent more than 100 MB in one answer.")
	case errors.Is(err, retry.ErrTimeout):
		return domain.Errorf(domain.KindUpstream, "Try again later.", "Docker did not answer in 30 seconds.")
	case errors.Is(err, retry.ErrRedirect):
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "Docker sent a redirect.")
	}
	return dialProblem(ctx, err, socket)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Describe gives the fields of a Docker connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := connectors.Description{
		Name:                 "Docker",
		Description:          "CPU and memory use of containers on a host",
		DefaultIntervalHours: 1,
		MaxIntervalHours:     2,
		LocalOnly:            true,
		Fields: []connectors.Field{
			{Name: "socket", Label: "Socket", Type: connectors.FieldPath, Default: "", LocalPath: true, Help: "Empty: /var/run/docker.sock, else ~/.docker/run/docker.sock."},
		},
	}
	// Docker on Windows uses a named pipe, not a Unix socket.
	if runtime.GOOS == "windows" {
		d.Unavailable = "Not available on Windows."
	}
	return d
}

// Check applies the rules of the connector. The socket has no rules before the test.
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	if _, err := ParseConfig(config); err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	return nil
}

// Target is the path of the socket, for example "/var/run/docker.sock".
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil {
		return ""
	}
	p, err := SocketPath(cfg)
	if err != nil {
		return ""
	}
	return httpclient.Display(p)
}
