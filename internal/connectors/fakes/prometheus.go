package fakes

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/prometheus testdata/opencost
var httpData embed.FS

// HTTPRequest is one request that a fake HTTP API server received.
type HTTPRequest struct {
	Method, Path  string
	Query         url.Values
	Authorization string
}

// PrometheusSeries is one series of the fake: its labels and its points [unix time, "value"].
type PrometheusSeries struct {
	Metric map[string]string `json:"metric"`
	Values [][2]any          `json:"values"`
}

// Prometheus is a fake Prometheus server (section 10.4, item 13). It answers GET /api/v1/query and
// GET /api/v1/query_range from the golden series in testdata/prometheus/series.json and records each request.
// The query "1" gives a scalar. An expression with no golden series gives no series.
type Prometheus struct {
	Server *httptest.Server

	mu       sync.Mutex
	requests []HTTPRequest
	series   map[string][]PrometheusSeries
	script   script
}

// script changes the answers of a fake HTTP server.
type script struct {
	status   int           // when not 0, each answer has this status
	failures []int         // the statuses of the next answers, before the normal answers
	delay    time.Duration // the wait before each answer
}

// NewPrometheus starts the fake server. The test stops it at its end.
func NewPrometheus(t testing.TB) *Prometheus {
	b, err := httpData.ReadFile("testdata/prometheus/series.json")
	if err != nil {
		t.Fatal(err)
	}
	p := &Prometheus{}
	if err := json.Unmarshal(b, &p.series); err != nil {
		t.Fatal(err)
	}
	p.Server = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.Server.Close)
	return p
}

// SetSeries replaces the series of an expression, for example to give more than 2,000 series,
// two series for one alias, or NaN values.
func (p *Prometheus) SetSeries(expression string, series []PrometheusSeries) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.series[expression] = series
}

// SetStatus makes each answer have the status, for example 401 or 400. 0 gives the normal answers again.
func (p *Prometheus) SetStatus(code int) { p.mu.Lock(); p.script.status = code; p.mu.Unlock() }

// FailNext makes the next answers have these statuses, for example 503 before a 200.
func (p *Prometheus) FailNext(codes ...int) { p.mu.Lock(); p.script.failures = codes; p.mu.Unlock() }

// SetDelay makes each answer wait, to give a slow answer.
func (p *Prometheus) SetDelay(d time.Duration) { p.mu.Lock(); p.script.delay = d; p.mu.Unlock() }

// Requests returns the recorded requests.
func (p *Prometheus) Requests() []HTTPRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]HTTPRequest(nil), p.requests...)
}

func (p *Prometheus) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.requests = append(p.requests, record(r))
	code, delay := p.script.next()
	series := p.series[r.URL.Query().Get("query")]
	p.mu.Unlock()
	if !wait(r, delay) || fail(w, code) {
		return
	}
	q := r.URL.Query()
	switch r.URL.Path {
	case "/api/v1/query":
		if q.Get("query") == "1" {
			writeJSON(w, prometheusAnswer("scalar", []any{float64(time.Now().Unix()), "1"}))
			return
		}
		writeJSON(w, prometheusAnswer("vector", lastPoints(series)))
	case "/api/v1/query_range":
		start, errStart := strconv.ParseFloat(q.Get("start"), 64)
		end, errEnd := strconv.ParseFloat(q.Get("end"), 64)
		if errStart != nil || errEnd != nil || q.Get("step") == "" {
			http.Error(w, `{"status":"error","errorType":"bad_data"}`, http.StatusBadRequest)
			return
		}
		writeJSON(w, prometheusAnswer("matrix", pointsIn(series, start, end)))
	default:
		http.NotFound(w, r)
	}
}

func prometheusAnswer(resultType string, result any) map[string]any {
	return map[string]any{"status": "success", "data": map[string]any{"resultType": resultType, "result": result}}
}

// lastPoints is the vector of an instant query: the last point of each series.
func lastPoints(series []PrometheusSeries) []map[string]any {
	out := []map[string]any{}
	for _, s := range series {
		if len(s.Values) > 0 {
			out = append(out, map[string]any{"metric": s.Metric, "value": s.Values[len(s.Values)-1]})
		}
	}
	return out
}

// pointsIn is the matrix of a range query: the points in [start, end]. A series with no points is not in it.
func pointsIn(series []PrometheusSeries, start, end float64) []PrometheusSeries {
	out := []PrometheusSeries{}
	for _, s := range series {
		var values [][2]any
		for _, v := range s.Values {
			if t, ok := v[0].(float64); ok && t >= start && t <= end {
				values = append(values, v)
			}
		}
		if len(values) > 0 {
			out = append(out, PrometheusSeries{Metric: s.Metric, Values: values})
		}
	}
	return out
}

func (s *script) next() (int, time.Duration) {
	if len(s.failures) > 0 {
		code := s.failures[0]
		s.failures = s.failures[1:]
		return code, s.delay
	}
	return s.status, s.delay
}

func record(r *http.Request) HTTPRequest {
	return HTTPRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Authorization: r.Header.Get("Authorization")}
}

// wait waits for the delay. It returns false when the client ends the request first.
func wait(r *http.Request, d time.Duration) bool {
	if d == 0 {
		return true
	}
	select {
	case <-time.After(d):
		return true
	case <-r.Context().Done():
		return false
	}
}

// fail writes an error answer when code is not 0 or 200.
func fail(w http.ResponseWriter, code int) bool {
	if code == 0 || code == http.StatusOK {
		return false
	}
	http.Error(w, `{"status":"error","error":"scripted error"}`, code)
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
