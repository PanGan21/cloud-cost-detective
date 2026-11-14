package fakes

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Billing scopes of the fake Cost Management.
const (
	AzureEAScope  = "/providers/Microsoft.Billing/billingAccounts/1234567"
	AzureMCAScope = "/providers/Microsoft.Billing/billingAccounts/1a2b3c4d-0000-0000-0000-000000000000:3c4d5e6f-0000-0000-0000-000000000000_2019-05-31/billingProfiles/AB12-CD34-EF5-GH6"
	// AzureQueryVersion is the api-version that the fake requires.
	AzureQueryVersion = "2026-06-01"
)

// CostQuery is one query that the fake Cost Management received.
type CostQuery struct {
	Path, SkipToken string
	Type            string
	From, To        string
	Column          string
}

// CostManagement is a fake of the Cost Management Query API (section 10.4, item 14). It answers
// POST <scope>/providers/Microsoft.CostManagement/query for AzureEAScope with PreTaxCost and for AzureMCAScope with
// Cost, from the golden answers in testdata/azure/query. It gives the rows of the time period of the body, in pages
// with nextLink. It examines the bearer token AzureToken, the api-version, and the body shape. A script can give
// 429 with the retry headers.
type CostManagement struct {
	Server *httptest.Server

	mu       sync.Mutex
	answers  map[string]costAnswer // "<ea|mca>-<type>" → answer
	queries  []CostQuery
	pageSize int
	status   int
	throttle []http.Header // the headers of the next 429 answers
	// failMonth and failCode make each query of one month fail, for example "2026-10" and 403.
	failMonth string
	failCode  int
}

type costAnswer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Properties struct {
		NextLink *string `json:"nextLink"`
		Columns  []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"columns"`
		Rows [][]json.RawMessage `json:"rows"`
	} `json:"properties"`
}

// NewCostManagement starts the fake. The test stops it at its end.
func NewCostManagement(t testing.TB) *CostManagement {
	c := &CostManagement{answers: map[string]costAnswer{}, pageSize: 4}
	for _, n := range []string{"ea-ActualCost", "ea-AmortizedCost", "mca-ActualCost", "mca-AmortizedCost"} {
		b, err := azureData.ReadFile("testdata/azure/query/" + n + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var a costAnswer
		if err := json.Unmarshal(b, &a); err != nil {
			t.Fatal(err)
		}
		c.answers[n] = a
	}
	c.Server = httptest.NewServer(http.HandlerFunc(c.serve))
	t.Cleanup(c.Server.Close)
	return c
}

// URL is the scheme and the host of the fake, for the endpoint of the connector.
func (c *CostManagement) URL() url.URL {
	u, _ := url.Parse(c.Server.URL)
	return url.URL{Scheme: u.Scheme, Host: u.Host}
}

// Throttle makes the next answers 429 with these headers, for example
// {"x-ms-ratelimit-microsoft.costmanagement-qpu-retry-after": {"5"}}.
func (c *CostManagement) Throttle(headers ...http.Header) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.throttle = headers
}

// SetStatus makes each answer have the status, for example 403. 0 gives the normal answers again.
func (c *CostManagement) SetStatus(code int) { c.mu.Lock(); c.status = code; c.mu.Unlock() }

// FailMonth makes each query whose period starts in month answer with the status, for example "2026-10" and 403.
func (c *CostManagement) FailMonth(month string, code int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failMonth, c.failCode = month, code
}

// SetPageSize sets the number of rows of a page.
func (c *CostManagement) SetPageSize(n int) { c.mu.Lock(); c.pageSize = n; c.mu.Unlock() }

// Queries returns the recorded queries.
func (c *CostManagement) Queries() []CostQuery {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]CostQuery(nil), c.queries...)
}

type costBody struct {
	Type       string `json:"type"`
	Timeframe  string `json:"timeframe"`
	TimePeriod struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"timePeriod"`
	Dataset struct {
		Granularity string `json:"granularity"`
		Aggregation map[string]struct {
			Name     string `json:"name"`
			Function string `json:"function"`
		} `json:"aggregation"`
		Grouping []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"grouping"`
	} `json:"dataset"`
}

func (c *CostManagement) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var b costBody
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	bodyErr := d.Decode(&b)
	q := CostQuery{Path: r.URL.Path, SkipToken: r.URL.Query().Get("$skiptoken"), Type: b.Type, From: b.TimePeriod.From, To: b.TimePeriod.To,
		Column: b.Dataset.Aggregation["totalCost"].Name}
	c.mu.Lock()
	c.queries = append(c.queries, q)
	status := c.status
	if c.failMonth != "" && strings.HasPrefix(b.TimePeriod.From, c.failMonth) {
		status = c.failCode
	}
	var throttle http.Header
	if len(c.throttle) > 0 {
		throttle, c.throttle = c.throttle[0], c.throttle[1:]
	}
	pageSize := c.pageSize
	c.mu.Unlock()
	switch {
	case throttle != nil:
		for k, v := range throttle {
			w.Header()[k] = v
		}
		costError(w, http.StatusTooManyRequests, "429", "Too many requests.")
		return
	case status != 0:
		costError(w, status, "RBACAccessDenied", "scripted error")
		return
	case r.Header.Get("Authorization") != "Bearer "+AzureToken:
		costError(w, http.StatusUnauthorized, "AuthenticationFailed", "The token is not valid.")
		return
	case r.Method != http.MethodPost || r.URL.Query().Get("api-version") != AzureQueryVersion:
		costError(w, http.StatusBadRequest, "BadRequest", "Wrong method or api-version.")
		return
	}
	scope, ok := strings.CutSuffix(r.URL.Path, "/providers/Microsoft.CostManagement/query")
	kind, column := "", ""
	switch {
	case ok && scope == AzureEAScope:
		kind, column = "ea", "PreTaxCost"
	case ok && scope == AzureMCAScope:
		kind, column = "mca", "Cost"
	default:
		costError(w, http.StatusNotFound, "NotFound", "No such scope.")
		return
	}
	a, known := c.answers[kind+"-"+b.Type]
	if bodyErr != nil || !known || q.Column != column || b.Timeframe != "Custom" || b.Dataset.Granularity != "Daily" {
		costError(w, http.StatusBadRequest, "BadRequest", "The body is not valid.")
		return
	}
	c.page(w, a, b, q.SkipToken, pageSize)
}

// page writes the rows of the period from the offset in skiptoken.
func (c *CostManagement) page(w http.ResponseWriter, a costAnswer, b costBody, skiptoken string, pageSize int) {
	from, err1 := time.Parse(time.RFC3339, b.TimePeriod.From)
	to, err2 := time.Parse(time.RFC3339, b.TimePeriod.To)
	if err1 != nil || err2 != nil {
		costError(w, http.StatusBadRequest, "BadRequest", "The time period is not valid.")
		return
	}
	dateCol := 0
	for i, col := range a.Properties.Columns {
		if col.Name == "UsageDate" {
			dateCol = i
		}
	}
	var rows [][]json.RawMessage
	for _, row := range a.Properties.Rows {
		day, err := time.Parse("20060102", string(row[dateCol]))
		if err == nil && !day.Before(from.Truncate(24*time.Hour)) && !day.After(to) {
			rows = append(rows, row)
		}
	}
	offset, _ := strconv.Atoi(skiptoken)
	end := min(offset+pageSize, len(rows))
	if offset > len(rows) {
		offset = len(rows)
	}
	a.Properties.Rows = rows[offset:end]
	a.Properties.NextLink = nil
	if end < len(rows) {
		// The connector must take only $skiptoken from this link.
		next := "https://other.example.com/next?api-version=2019-11-01&$skiptoken=" + strconv.Itoa(end) + "&extra=1"
		a.Properties.NextLink = &next
	}
	if a.Properties.Rows == nil {
		a.Properties.Rows = [][]json.RawMessage{}
	}
	writeJSON(w, a)
}

func costError(w http.ResponseWriter, code int, errCode, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": errCode, "message": message}})
}
