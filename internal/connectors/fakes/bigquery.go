package fakes

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/bigquery
var bigQueryData embed.FS

// Values of the golden BigQuery export.
const (
	BigQueryTable    = "billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9"
	BigQueryProject  = "billing-admin"
	BigQueryToken    = "fake-bigquery-access-token"
	bigQueryLocation = "US"
	bigQueryScope    = "https://www.googleapis.com/auth/bigquery.readonly"
	bigQueryPrefix   = "/bigquery/v2/projects/" + BigQueryProject
	bigQueryTables   = bigQueryPrefix + "/datasets/billing_export/tables/gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9"
)

// BigQueryRequest is one request that the fake BigQuery server received.
type BigQueryRequest struct {
	Method, Path  string
	Query         url.Values
	Authorization string
	// Body is the JSON body of jobs.query. QueryName is the name of the golden query text: "change", "month", or
	// "month-standard", or "" for another text.
	Body      map[string]any
	QueryName string
	// Grant and Scope are the grant type and the scope of a token request.
	Grant, Scope string
}

// BigQueryMonth is one invoice month of the fake table: the newest export_time in microseconds, the number of table
// rows, and the rows of the month query, with null as nil.
type BigQueryMonth struct {
	ExportTime string      `json:"export_time"`
	TableRows  int         `json:"table_rows"`
	Rows       [][]*string `json:"rows"`
}

// BigQuery is a fake of BigQuery and of the Google token server (section 10.4, item 14). It answers tables.get,
// jobs.query, getQueryResults, and POST /token. It compares each query text with the golden texts in
// testdata/bigquery and answers from the golden rows of months.json, with pages. The first answer of each query has
// jobComplete: false. The change query gives each month from one month before @month_start. Each request needs the
// token of the token server.
type BigQuery struct {
	Server *httptest.Server
	// PageRows is the number of rows of each page.
	PageRows int
	// DryRunBytes gives totalBytesProcessed of a dry run.
	DryRunBytes int64

	mu       sync.Mutex
	requests []BigQueryRequest
	months   map[string]BigQueryMonth
	queries  map[string]string // golden text → name
	jobs     map[string][][]*string
	standard bool
	script   script
	table    int    // status of tables.get, 0 for the table
	query    int    // status of jobs.query, 0 for the answer
	reason   string // the reason of a query error
	queryFor string // the name of the query that gets the error, or "" for each query
	token    int    // status of POST /token, 0 for a token
}

// NewBigQuery starts the fake server. The test stops it at its end.
func NewBigQuery(t testing.TB) *BigQuery {
	b := &BigQuery{PageRows: 2, DryRunBytes: 2_400_000_000, queries: map[string]string{}, jobs: map[string][][]*string{}}
	if err := json.Unmarshal(BigQueryFile(t, "months.json"), &b.months); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"change", "month", "month-standard"} {
		b.queries[string(BigQueryFile(t, name+".sql"))] = name
	}
	b.Server = httptest.NewServer(http.HandlerFunc(b.serve))
	t.Cleanup(b.Server.Close)
	return b
}

// BigQueryFile returns a golden file of testdata/bigquery, for example service-account.json.
func BigQueryFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := bigQueryData.ReadFile("testdata/bigquery/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// SetStandard makes tables.get give the schema of the standard export, with no column resource.
func (b *BigQuery) SetStandard(on bool) { b.mu.Lock(); b.standard = on; b.mu.Unlock() }

// SetTableStatus makes tables.get answer with the status, for example 404. 0 gives the table again.
func (b *BigQuery) SetTableStatus(code int) { b.mu.Lock(); b.table = code; b.mu.Unlock() }

// SetQueryError makes jobs.query of the golden query name answer with the status and the reason, for example 403
// and accessDenied, or 400 and bytesBilledLimitExceeded. The name "" applies to each query. 0 gives the answers again.
func (b *BigQuery) SetQueryError(name string, code int, reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.queryFor, b.query, b.reason = name, code, reason
}

// SetTokenStatus makes POST /token answer with the status, for example 400. 0 gives a token again.
func (b *BigQuery) SetTokenStatus(code int) { b.mu.Lock(); b.token = code; b.mu.Unlock() }

// FailNext makes the next answers have these statuses, for example 503 before a 200.
func (b *BigQuery) FailNext(codes ...int) { b.mu.Lock(); b.script.failures = codes; b.mu.Unlock() }

// SetDelay makes each answer wait, to give a slow answer.
func (b *BigQuery) SetDelay(d time.Duration) { b.mu.Lock(); b.script.delay = d; b.mu.Unlock() }

// SetMonth replaces an invoice month of the table, for example "202609". A month with no rows removes it.
func (b *BigQuery) SetMonth(month string, m BigQueryMonth) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(m.Rows) == 0 {
		delete(b.months, month)
		return
	}
	b.months[month] = m
}

// Month returns an invoice month of the table.
func (b *BigQuery) Month(month string) BigQueryMonth {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.months[month]
}

// Requests returns the recorded requests.
func (b *BigQuery) Requests() []BigQueryRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]BigQueryRequest(nil), b.requests...)
}

func (b *BigQuery) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	rec := BigQueryRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Authorization: r.Header.Get("Authorization")}
	code, delay := b.script.next()
	b.mu.Unlock()
	if !wait(r, delay) {
		return
	}
	// The fakes send only GET in the scan of section 10.1, so the fake tells a POST from a GET by the path.
	isGet := r.Method == http.MethodGet
	var status int
	var answer any
	switch {
	case r.URL.Path == "/token" && !isGet:
		status, answer = b.serveToken(&rec, body)
	case rec.Authorization != "Bearer "+BigQueryToken:
		status, answer = http.StatusUnauthorized, bigQueryError(http.StatusUnauthorized, "authError")
	case r.URL.Path == bigQueryTables && isGet:
		status, answer = b.serveTable()
	case r.URL.Path == bigQueryPrefix+"/queries" && !isGet:
		status, answer = b.serveQuery(&rec, body)
	case strings.HasPrefix(r.URL.Path, bigQueryPrefix+"/queries/") && isGet:
		status, answer = b.serveResults(strings.TrimPrefix(r.URL.Path, bigQueryPrefix+"/queries/"), r.URL.Query())
	default:
		status, answer = http.StatusNotFound, bigQueryError(http.StatusNotFound, "notFound")
	}
	b.mu.Lock()
	b.requests = append(b.requests, rec)
	b.mu.Unlock()
	if fail(w, code) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// A write error means that the client went away, and the test sees that on its side.
	_ = json.NewEncoder(w).Encode(answer)
}

// serveToken answers POST /token with a token. A JWT grant must ask for the scope bigquery.readonly.
func (b *BigQuery) serveToken(rec *BigQueryRequest, body []byte) (int, any) {
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return http.StatusBadRequest, map[string]string{"error": "invalid_request"}
	}
	rec.Grant = form.Get("grant_type")
	if a := strings.Split(form.Get("assertion"), "."); len(a) == 3 {
		var claims struct {
			Scope string `json:"scope"`
		}
		if p, err := base64.RawURLEncoding.DecodeString(a[1]); err == nil && json.Unmarshal(p, &claims) == nil {
			rec.Scope = claims.Scope
		}
	}
	b.mu.Lock()
	code := b.token
	b.mu.Unlock()
	switch {
	case code != 0:
		return code, map[string]string{"error": "invalid_grant"}
	case rec.Grant == "refresh_token" && form.Get("refresh_token") != "":
	case rec.Grant == "urn:ietf:params:oauth:grant-type:jwt-bearer" && rec.Scope == bigQueryScope:
	default:
		return http.StatusBadRequest, map[string]string{"error": "invalid_grant"}
	}
	return http.StatusOK, map[string]any{"access_token": BigQueryToken, "token_type": "Bearer", "expires_in": 3600}
}

func (b *BigQuery) serveTable() (int, any) {
	b.mu.Lock()
	code, standard := b.table, b.standard
	b.mu.Unlock()
	if code != 0 {
		return code, bigQueryError(code, "notFound")
	}
	name := "table-detailed.json"
	if standard {
		name = "table-standard.json"
	}
	data, _ := bigQueryData.ReadFile("testdata/bigquery/" + name)
	return http.StatusOK, json.RawMessage(data)
}

func (b *BigQuery) serveQuery(rec *BigQueryRequest, body []byte) (int, any) {
	var req struct {
		Query           string `json:"query"`
		DryRun          bool   `json:"dryRun"`
		Location        string `json:"location"`
		QueryParameters []struct {
			Name           string `json:"name"`
			ParameterValue struct {
				Value string `json:"value"`
			} `json:"parameterValue"`
		} `json:"queryParameters"`
	}
	if json.Unmarshal(body, &rec.Body) != nil || json.Unmarshal(body, &req) != nil {
		return http.StatusBadRequest, bigQueryError(http.StatusBadRequest, "invalid")
	}
	params := map[string]string{}
	for _, p := range req.QueryParameters {
		params[p.Name] = p.ParameterValue.Value
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	rec.QueryName = b.queries[req.Query]
	switch {
	case b.query != 0 && (b.queryFor == "" || b.queryFor == rec.QueryName):
		return b.query, bigQueryError(b.query, b.reason)
	case rec.QueryName == "" || req.Location != bigQueryLocation || len(params["month_start"]) < 10:
		return http.StatusBadRequest, bigQueryError(http.StatusBadRequest, "invalidQuery")
	case req.DryRun:
		return http.StatusOK, map[string]any{
			"jobReference": map[string]string{"projectId": BigQueryProject, "location": bigQueryLocation},
			"jobComplete":  true, "totalBytesProcessed": strconv.FormatInt(b.DryRunBytes, 10),
		}
	}
	var rows [][]*string
	if rec.QueryName == "change" {
		rows = b.changeRows(params["month_start"][:10])
	} else {
		rows = b.monthRows(params["month"], rec.QueryName == "month-standard")
	}
	job := fmt.Sprintf("job_%d", len(b.jobs)+1)
	b.jobs[job] = rows
	return http.StatusOK, map[string]any{
		"jobReference": map[string]string{"projectId": BigQueryProject, "jobId": job, "location": bigQueryLocation},
		"jobComplete":  false,
	}
}

// changeRows gives each month whose rows can be in the partitions from one month before monthStart.
func (b *BigQuery) changeRows(monthStart string) [][]*string {
	start, err := time.Parse("2006-01-02", monthStart)
	if err != nil {
		return nil
	}
	from := start.AddDate(0, -1, 0).Format("200601")
	var out [][]*string
	for month, m := range b.months {
		if month >= from {
			count := strconv.Itoa(m.TableRows)
			out = append(out, []*string{bigQueryValue(month), &count, bigQueryValue(m.ExportTime)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return *out[i][0] < *out[j][0] })
	return out
}

// monthRows gives the golden rows of a month. The standard export has no resource name.
func (b *BigQuery) monthRows(month string, standard bool) [][]*string {
	var out [][]*string
	for _, r := range b.months[month].Rows {
		r = append([]*string(nil), r...)
		if standard {
			r[8] = nil
		}
		out = append(out, r)
	}
	return out
}

// serveResults answers getQueryResults with one page of a job. The page token is the index of the first row.
func (b *BigQuery) serveResults(job string, q url.Values) (int, any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows, ok := b.jobs[job]
	if !ok || q.Get("location") != bigQueryLocation {
		return http.StatusNotFound, bigQueryError(http.StatusNotFound, "notFound")
	}
	first := 0
	if t := q.Get("pageToken"); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 || n > len(rows) {
			return http.StatusBadRequest, bigQueryError(http.StatusBadRequest, "invalid")
		}
		first = n
	}
	last := min(first+b.PageRows, len(rows))
	page := make([]map[string]any, 0, last-first)
	for _, r := range rows[first:last] {
		cells := make([]map[string]any, len(r))
		for i, v := range r {
			cells[i] = map[string]any{"v": v}
		}
		page = append(page, map[string]any{"f": cells})
	}
	answer := map[string]any{
		"jobReference": map[string]string{"projectId": BigQueryProject, "jobId": job, "location": bigQueryLocation},
		"jobComplete":  true, "totalRows": strconv.Itoa(len(rows)), "rows": page,
	}
	if last < len(rows) {
		answer["pageToken"] = strconv.Itoa(last)
	}
	return http.StatusOK, answer
}

func bigQueryError(code int, reason string) map[string]any {
	return map[string]any{"error": map[string]any{
		"code": code, "message": "fake error with table data: secret-row-value",
		"errors": []map[string]string{{"reason": reason, "message": "fake error with table data: secret-row-value"}},
	}}
}

func bigQueryValue(s string) *string { return &s }
