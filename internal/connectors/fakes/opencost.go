package fakes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// OpenCostDay is the day of the golden hourly answers of the fake OpenCost server.
var OpenCostDay = time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)

// openCostEmpty is the answer of OpenCost for a window with no allocation.
const openCostEmpty = `{"code":200,"data":[{}]}`

// OpenCost is a fake OpenCost server (section 10.4, item 13). It answers GET /allocation from golden JSON
// files in the shape of OpenCost 1.113, the minimum version (section 5.9.12), and records each request.
// An hourly window of OpenCostDay with a file in testdata/opencost gets that file. Hour 01 has no trainer
// workload, and each hour has an __unallocated__ workload. Other hours have no allocation. The window 1d
// gets cluster-1d.json.
type OpenCost struct {
	Server *httptest.Server

	mu       sync.Mutex
	requests []HTTPRequest
	answers  map[string]string // window → answer
	script   script
}

// NewOpenCost starts the fake server. The test stops it at its end.
func NewOpenCost(t testing.TB) *OpenCost {
	o := &OpenCost{answers: map[string]string{}}
	for h := range 3 {
		start := OpenCostDay.Add(time.Duration(h) * time.Hour)
		b, err := httpData.ReadFile("testdata/opencost/" + start.Format("2006-01-02T15") + ".json")
		if err != nil {
			t.Fatal(err)
		}
		o.answers[HourWindow(start)] = string(b)
	}
	b, err := httpData.ReadFile("testdata/opencost/cluster-1d.json")
	if err != nil {
		t.Fatal(err)
	}
	o.answers["1d"] = string(b)
	o.Server = httptest.NewServer(http.HandlerFunc(o.serve))
	t.Cleanup(o.Server.Close)
	return o
}

// HourWindow is the window parameter of the hour that starts at start.
func HourWindow(start time.Time) string {
	return start.UTC().Format(time.RFC3339) + "," + start.UTC().Add(time.Hour).Format(time.RFC3339)
}

// SetAnswer replaces the answer of a window, for example HourWindow(t) or "1d".
// An empty answer gives an answer with no allocation.
func (o *OpenCost) SetAnswer(window, answer string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.answers[window] = answer
}

// Answer returns the answer of a window.
func (o *OpenCost) Answer(window string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.answers[window]
}

// SetStatus makes each answer have the status, for example 401. 0 gives the normal answers again.
func (o *OpenCost) SetStatus(code int) { o.mu.Lock(); o.script.status = code; o.mu.Unlock() }

// FailNext makes the next answers have these statuses, for example 503 before a 200.
func (o *OpenCost) FailNext(codes ...int) { o.mu.Lock(); o.script.failures = codes; o.mu.Unlock() }

// SetDelay makes each answer wait, to give a slow answer.
func (o *OpenCost) SetDelay(d time.Duration) { o.mu.Lock(); o.script.delay = d; o.mu.Unlock() }

// Requests returns the recorded requests.
func (o *OpenCost) Requests() []HTTPRequest {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]HTTPRequest(nil), o.requests...)
}

func (o *OpenCost) serve(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	o.requests = append(o.requests, record(r))
	code, delay := o.script.next()
	answer := o.answers[r.URL.Query().Get("window")]
	o.mu.Unlock()
	if !wait(r, delay) || fail(w, code) {
		return
	}
	if r.URL.Path != "/allocation" {
		http.NotFound(w, r)
		return
	}
	if strings.TrimSpace(answer) == "" {
		answer = openCostEmpty
	}
	w.Header().Set("Content-Type", "application/json")
	// A write error means that the client went away, and the test sees that on its side.
	_, _ = w.Write([]byte(answer))
}
