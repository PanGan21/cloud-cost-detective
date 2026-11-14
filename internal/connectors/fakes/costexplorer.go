package fakes

import (
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/costexplorer
var costExplorerData embed.FS

// CostExplorerGroup is one group of the golden answers: a service and a linked account with their daily amounts.
// Days limits the group to these days of each month. Empty means each day.
type CostExplorerGroup struct {
	Service   string `json:"service"`
	Account   string `json:"account"`
	Unblended string `json:"unblended"`
	Amortized string `json:"amortized"`
	Days      []int  `json:"days"`
}

// CostExplorerRequest is one request that the fake Cost Explorer received, with the fields of its JSON body.
type CostExplorerRequest struct {
	Method, Path, Target, Authorization string
	Start, End, Granularity, PageToken  string
	Metrics                             []string
	GroupBy                             []string // Type:Key
	HasFilter                           bool
}

// CostExplorer is a fake AWS Cost Explorer (section 10.4, item 14). It answers GetCostAndUsage in the JSON 1.1
// protocol, with pages, from the golden groups in testdata/costexplorer/groups.json. Each day of the period has
// each group. It examines the header X-Amz-Target and records each request. A script can give an error answer,
// for example 400 LimitExceededException or 403 AccessDeniedException.
type CostExplorer struct {
	Server *httptest.Server

	mu        sync.Mutex
	groups    []CostExplorerGroup
	requests  []CostExplorerRequest
	failures  []CostExplorerFailure
	always    *CostExplorerFailure
	pageDays  int
	estimated time.Time // the days from this day are estimated
}

// CostExplorerFailure is a scripted error answer.
type CostExplorerFailure struct {
	Status int
	Type   string // for example LimitExceededException
}

// NewCostExplorer starts the fake server. The test stops it at its end.
func NewCostExplorer(t testing.TB) *CostExplorer {
	b, err := costExplorerData.ReadFile("testdata/costexplorer/groups.json")
	if err != nil {
		t.Fatal(err)
	}
	c := &CostExplorer{pageDays: 16}
	if err := json.Unmarshal(b, &c.groups); err != nil {
		t.Fatal(err)
	}
	c.Server = httptest.NewServer(http.HandlerFunc(c.serve))
	t.Cleanup(c.Server.Close)
	return c
}

// SetPageDays sets the number of days of one page.
func (c *CostExplorer) SetPageDays(n int) { c.mu.Lock(); c.pageDays = n; c.mu.Unlock() }

// SetGroups replaces the golden groups.
func (c *CostExplorer) SetGroups(g []CostExplorerGroup) { c.mu.Lock(); c.groups = g; c.mu.Unlock() }

// SetEstimated makes the days from day on estimated.
func (c *CostExplorer) SetEstimated(day time.Time) { c.mu.Lock(); c.estimated = day; c.mu.Unlock() }

// FailNext gives these answers to the next requests.
func (c *CostExplorer) FailNext(f ...CostExplorerFailure) { c.mu.Lock(); c.failures = f; c.mu.Unlock() }

// FailAll gives this answer to each request. nil gives the normal answers again.
func (c *CostExplorer) FailAll(f *CostExplorerFailure) { c.mu.Lock(); c.always = f; c.mu.Unlock() }

// Requests returns the recorded requests.
func (c *CostExplorer) Requests() []CostExplorerRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.requests)
}

// Operations returns the set of the operations of the recorded requests, for example "POST GetCostAndUsage".
func (c *CostExplorer) Operations() map[string]bool {
	out := map[string]bool{}
	for _, r := range c.Requests() {
		op := r.Target
		if r.Target == costExplorerTarget {
			op = "GetCostAndUsage"
		}
		out[r.Method+" "+op] = true
	}
	return out
}

// ClearRequests forgets the recorded requests.
func (c *CostExplorer) ClearRequests() { c.mu.Lock(); c.requests = nil; c.mu.Unlock() }

const costExplorerTarget = "AWSInsightsIndexService.GetCostAndUsage"

type ceRequest struct {
	TimePeriod    struct{ Start, End string }
	Granularity   string
	Metrics       []string
	GroupBy       []struct{ Type, Key string }
	Filter        json.RawMessage
	NextPageToken string
}

func (c *CostExplorer) serve(w http.ResponseWriter, r *http.Request) {
	var in ceRequest
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err == nil {
		err = json.Unmarshal(body, &in)
	}
	rec := CostExplorerRequest{
		Method: r.Method, Path: r.URL.Path, Target: r.Header.Get("X-Amz-Target"), Authorization: r.Header.Get("Authorization"),
		Start: in.TimePeriod.Start, End: in.TimePeriod.End, Granularity: in.Granularity, PageToken: in.NextPageToken,
		Metrics: in.Metrics, HasFilter: len(in.Filter) > 0 && string(in.Filter) != "null",
	}
	for _, g := range in.GroupBy {
		rec.GroupBy = append(rec.GroupBy, g.Type+":"+g.Key)
	}
	c.mu.Lock()
	c.requests = append(c.requests, rec)
	failure := c.always
	if len(c.failures) > 0 {
		failure = &c.failures[0]
		c.failures = c.failures[1:]
	}
	groups, pageDays, estimated := slices.Clone(c.groups), c.pageDays, c.estimated
	c.mu.Unlock()
	if failure == nil && (err != nil || rec.Target != costExplorerTarget || r.URL.Path != "/") {
		failure = &CostExplorerFailure{Status: http.StatusBadRequest, Type: "UnknownOperationException"}
	}
	if failure != nil {
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.Header().Set("X-Amzn-ErrorType", failure.Type)
		w.WriteHeader(failure.Status)
		_ = json.NewEncoder(w).Encode(map[string]string{"__type": failure.Type, "message": "scripted error"})
		return
	}
	start, err1 := time.Parse(time.DateOnly, in.TimePeriod.Start)
	end, err2 := time.Parse(time.DateOnly, in.TimePeriod.End)
	if err1 != nil || err2 != nil || !start.Before(end) {
		w.Header().Set("X-Amzn-ErrorType", "ValidationException")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"__type": "ValidationException", "message": "bad period"})
		return
	}
	// The page token is the number of the first day of the page.
	skip, _ := strconv.Atoi(in.NextPageToken)
	from := start.AddDate(0, 0, skip)
	to := from.AddDate(0, 0, pageDays)
	out := map[string]any{"GroupDefinitions": in.GroupBy, "DimensionValueAttributes": []any{}}
	if to.Before(end) {
		out["NextPageToken"] = strconv.Itoa(skip + pageDays)
	} else {
		to = end
	}
	var results []any
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		var gs []any
		for _, g := range groups {
			if len(g.Days) > 0 && !slices.Contains(g.Days, d.Day()) {
				continue
			}
			gs = append(gs, map[string]any{
				"Keys": []string{g.Service, g.Account},
				"Metrics": map[string]any{
					"UnblendedCost": map[string]string{"Amount": g.Unblended, "Unit": "USD"},
					"AmortizedCost": map[string]string{"Amount": g.Amortized, "Unit": "USD"},
				},
			})
		}
		results = append(results, map[string]any{
			"TimePeriod": map[string]string{"Start": d.Format(time.DateOnly), "End": d.AddDate(0, 0, 1).Format(time.DateOnly)},
			"Total":      map[string]any{}, "Groups": gs,
			"Estimated": !estimated.IsZero() && !d.Before(estimated),
		})
	}
	out["ResultsByTime"] = results
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	_ = json.NewEncoder(w).Encode(out)
}
