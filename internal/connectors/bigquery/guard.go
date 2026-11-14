package bigquery

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// Hosts and paths of section 5.12.7. The paths hold the placeholders <p>, <d>, <t>, and <job ID>.
const (
	bigQueryHost = "bigquery.googleapis.com"
	tokenHost    = "oauth2.googleapis.com"
	tokenURL     = "https://" + tokenHost + "/token"

	tablePath   = "/bigquery/v2/projects/<p>/datasets/<d>/tables/<t>"
	queriesPath = "/bigquery/v2/projects/<p>/queries"
	resultsPath = "/bigquery/v2/projects/<p>/queries/<job ID>"
	tokenPath   = "/token"
)

const maxQueryBody = 64 << 10

// jobID is the rule of a BigQuery job ID: letters, digits, _, and -.
const jobID = `[A-Za-z0-9_-]+`

// resultsParams are the only parameters of getQueryResults.
var resultsParams = []string{"location", "pageToken", "maxResults", "timeoutMs"}

// guard is the operation guard of section 5.12.8. One guard serves one host: bigquery.googleapis.com, or
// oauth2.googleapis.com for the token. It compares the method, the path, the parameters, and the body of a query.
type guard struct {
	next         http.RoundTripper
	host         string
	ops          []allowedOp
	maxBytes     int64 // the query limit in bytes
	log          *slog.Logger
	connectionID string

	mu      sync.Mutex
	queries []string // the two query texts of the table, empty before tables.get
}

type allowedOp struct {
	method string
	path   *regexp.Regexp
	kind   string // the path constant of the operation
}

// newGuard returns the guard of host. ops are the allowed operations of the connector. Only the operations on host
// apply: the token path on the token host, the other paths on the BigQuery host.
func newGuard(next http.RoundTripper, host string, ops []connectors.Operation, ref TableRef, maxBytes int64, log *slog.Logger, connectionID string) *guard {
	g := &guard{next: next, host: host, maxBytes: maxBytes, log: log, connectionID: connectionID}
	for _, op := range ops {
		if (op.Path == tokenPath) != (host == tokenHost) {
			continue
		}
		g.ops = append(g.ops, allowedOp{method: op.Method, path: compile(op.Path, ref), kind: op.Path})
	}
	return g
}

func compile(p string, ref TableRef) *regexp.Regexp {
	pattern := regexp.QuoteMeta(p)
	for name, value := range map[string]string{
		"<p>": regexp.QuoteMeta(ref.Project), "<d>": regexp.QuoteMeta(ref.Dataset), "<t>": regexp.QuoteMeta(ref.Table),
		"<job ID>": jobID,
	} {
		pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta(name), value)
	}
	return regexp.MustCompile("^" + pattern + "$")
}

// allow sets the two query texts of the table. Before this call, the guard blocks each query.
func (g *guard) allow(texts ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.queries = texts
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	op, ok := g.operation(req)
	if ok && op.kind == queriesPath {
		ok = g.permitsQuery(req)
	}
	if !ok {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		g.log.Warn("operation blocked", "connector", ID, "connection", g.connectionID, "method", req.Method, "path", req.URL.Path)
		return nil, connectors.ErrBlocked
	}
	return g.next.RoundTrip(req)
}

// operation finds the allowed operation of a request (section 5.9.5, rules 1 and 3).
func (g *guard) operation(req *http.Request) (allowedOp, bool) {
	u := req.URL
	if u.Scheme != "https" || u.Host != g.host || u.User != nil || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") || path.Clean(u.Path) != u.Path {
		return allowedOp{}, false
	}
	for _, op := range g.ops {
		if req.Method == op.method && op.path.MatchString(u.Path) && g.permitsParams(op, u.Query()) {
			return op, true
		}
	}
	return allowedOp{}, false
}

// permitsParams permits only the parameters of getQueryResults, and no parameter on the other paths.
func (g *guard) permitsParams(op allowedOp, q map[string][]string) bool {
	for name := range q {
		if op.kind != resultsPath || !slices.Contains(resultsParams, name) {
			return false
		}
	}
	return true
}

// permitsQuery examines the body of jobs.query (section 5.12.8, rules 2 to 5). It gives the body unchanged to the
// next transport.
func (g *guard) permitsQuery(req *http.Request) bool {
	if req.Body == nil {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxQueryBody+1))
	_ = req.Body.Close()
	if err != nil || len(body) > maxQueryBody {
		return false
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.ContentLength = int64(len(body))

	// The body must be the encoding of the request type of the connector, byte for byte. Thus an unknown field, a
	// duplicate key, or another order of the keys blocks the request.
	var q queryRequest
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		return false
	}
	again, err := json.Marshal(q)
	if err != nil || !bytes.Equal(again, body) {
		return false
	}
	n, err := strconv.ParseInt(q.MaximumBytesBilled, 10, 64)
	if q.UseLegacySQL || err != nil || n < 1 || n > g.maxBytes {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Contains(g.queries, q.Query)
}
