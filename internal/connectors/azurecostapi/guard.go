package azurecostapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// guard is the operation guard of section 5.12.11: POST of the fixed query body to the Query API of the scope.
type guard struct {
	next  http.RoundTripper
	host  string
	scope billingScope
	// from and to are the days that a query can read: [from, to).
	from, to     time.Time
	log          *slog.Logger
	connectionID string
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	b, ok := g.permits(req)
	if !ok {
		g.log.Warn("operation blocked", "connector", ID, "connection", g.connectionID, "method", req.Method, "path", req.URL.Path)
		return nil, connectors.ErrBlocked
	}
	req = req.Clone(req.Context())
	req.Body = io.NopCloser(bytes.NewReader(b))
	req.ContentLength = int64(len(b))
	return g.next.RoundTrip(req)
}

// permits checks the request and returns its body.
func (g *guard) permits(req *http.Request) ([]byte, bool) {
	u := req.URL
	if req.Method != http.MethodPost || u.Host != g.host || u.User != nil || u.Fragment != "" ||
		strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") || path.Clean(u.Path) != u.Path ||
		u.Path != g.scope.path+queryPath {
		return nil, false
	}
	q := u.Query()
	for k, v := range q {
		if len(v) != 1 || (k != "api-version" && k != "$skiptoken") {
			return nil, false
		}
	}
	if q.Get("api-version") != apiVersion || req.Body == nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(req.Body, maxBody+1))
	req.Body.Close()
	if err != nil || len(b) > maxBody {
		return nil, false
	}
	return b, g.fixedBody(b)
}

// fixedBody reports whether the JSON body has the fixed shape, the aggregated column of the scope, and a time period
// inside the watched days.
func (g *guard) fixedBody(b []byte) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var q body
	if d.Decode(&q) != nil || d.More() {
		return false
	}
	agg, ok := q.Dataset.Aggregation["totalCost"]
	if (q.Type != actualCost && q.Type != amortizedCost) || q.Timeframe != "Custom" || q.Dataset.Granularity != "Daily" ||
		len(q.Dataset.Aggregation) != 1 || !ok || agg != (aggregation{Name: g.scope.costColumn(), Function: "Sum"}) ||
		!slices.Equal(q.Dataset.Grouping, fixedGrouping) {
		return false
	}
	// The body must be the exact bytes of the fixed shape, so that other key cases and repeated keys cannot pass.
	if same, err := json.Marshal(q); err != nil || !bytes.Equal(same, b) {
		return false
	}
	from, err1 := time.Parse(time.RFC3339, q.TimePeriod.From)
	to, err2 := time.Parse(time.RFC3339, q.TimePeriod.To)
	return err1 == nil && err2 == nil && !from.Before(g.from) && to.Before(g.to) && !to.Before(from)
}
