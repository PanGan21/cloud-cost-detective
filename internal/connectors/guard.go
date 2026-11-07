package connectors

import (
	"errors"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Operation is one allowed request. Path can hold the placeholders <base>, <version>, and <id> (section 5.9.5).
type Operation struct {
	Method string
	Path   string
}

// ErrBlocked is the error of a request that the guard rejected. The request never leaves the computer.
var ErrBlocked = errors.New("The tool blocked a request that this connection does not need")

// BlockedError is the error for the user of a request that the guard rejected. name is the type of the connection, for example "Prometheus".
func BlockedError(name string) *domain.Error {
	return domain.Errorf(domain.KindUpstream, "Report this problem. The tool has an error in the "+name+" connection.",
		"The tool blocked a request that this connection does not need.")
}

var placeholders = map[string]string{
	"<version>": `1\.[0-9]+`,
	"<id>":      `[0-9a-f]{64}`,
}

// Guard returns a transport that sends only the allowed operations to host (section 5.9.5).
// base is the path of the connection address with no slash at the end, or empty.
func Guard(next http.RoundTripper, ops []Operation, host, base string, log *slog.Logger, connector, connectionID string) http.RoundTripper {
	g := &guard{next: next, host: host, log: log, connector: connector, connectionID: connectionID}
	for _, op := range ops {
		g.allowed = append(g.allowed, allowed{method: op.Method, path: compile(op.Path, base)})
	}
	return g
}

type allowed struct {
	method string
	path   *regexp.Regexp
}

type guard struct {
	next                    http.RoundTripper
	allowed                 []allowed
	host                    string
	log                     *slog.Logger
	connector, connectionID string
}

func compile(p, base string) *regexp.Regexp {
	pattern := regexp.QuoteMeta(strings.ReplaceAll(p, "<base>", base))
	for name, re := range placeholders {
		pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta(name), re)
	}
	return regexp.MustCompile("^" + pattern + "$")
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if !g.permits(req) {
		g.log.Warn("operation blocked", "connector", g.connector, "connection", g.connectionID, "method", req.Method, "path", req.URL.Path)
		return nil, ErrBlocked
	}
	return g.next.RoundTrip(req)
}

func (g *guard) permits(req *http.Request) bool {
	u := req.URL
	if u.Host != g.host || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") || u.Query().Has("watch") {
		return false
	}
	if path.Clean(u.Path) != u.Path {
		return false
	}
	for _, a := range g.allowed {
		if req.Method == a.method && a.path.MatchString(u.Path) {
			return true
		}
	}
	return false
}
