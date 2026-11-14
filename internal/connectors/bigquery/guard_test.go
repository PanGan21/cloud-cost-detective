package bigquery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
)

const (
	base      = "https://" + bigQueryHost + "/bigquery/v2/projects/billing-admin"
	tableURL  = base + "/datasets/billing_export/tables/gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9"
	queryURL  = base + "/queries"
	limitText = "100000000000"
)

// guardedClient returns a client after tables.get, so that its guard has the two query texts of the table.
func guardedClient(t *testing.T) (*fakes.BigQuery, *client, table, *bytes.Buffer) {
	t.Helper()
	fake, c, conn, logs := setUp(t)
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := ParseTable(cfg.Table)
	cl, err := c.newClient(context.Background(), conn, cfg, ref)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := cl.describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return fake, cl, tb, logs
}

// queryBody is a valid body of the month query, with the changes of change. It has the encoding of the client.
func queryBody(t *testing.T, tb table, change func(*queryRequest)) string {
	t.Helper()
	q := tb.monthRequest(month(9), 100_000_000_000)
	q.RequestID = "6f1b2c3d-0000-4000-8000-000000000001"
	if change != nil {
		change(&q)
	}
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// sortedBody is the valid body with the keys in alphabetical order. The client never sends this order.
func sortedBody(t *testing.T, tb table) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(queryBody(t, tb, nil)), &m); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// editBody replaces old with new in the valid body. old must be in the body.
func editBody(t *testing.T, tb table, old, new string) string {
	t.Helper()
	b := queryBody(t, tb, nil)
	if !strings.Contains(b, old) {
		t.Fatalf("the body does not contain %s", old)
	}
	return strings.Replace(b, old, new, 1)
}

func send(t *testing.T, hc *http.Client, method, url, body string) error {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

func TestGuardPermitsTheFixedQueries(t *testing.T) {
	fake, cl, tb, _ := guardedClient(t)
	if err := send(t, cl.http, http.MethodPost, queryURL, queryBody(t, tb, nil)); err != nil {
		t.Fatal(err)
	}
	reqs := fake.Requests()
	if last := reqs[len(reqs)-1]; last.QueryName != "month" || last.Body["requestId"] != "6f1b2c3d-0000-4000-8000-000000000001" {
		t.Fatalf("the guard must give the body unchanged to the server: %+v", last)
	}
}

func TestGuardBlocksOtherRequests(t *testing.T) {
	fake, cl, tb, logs := guardedClient(t)
	dml := "DELETE FROM `" + fakes.BigQueryTable + "` WHERE TRUE"
	dmlJSON, _ := json.Marshal(dml)
	cases := []struct {
		name, method, url, body string
	}{
		{"another query text", http.MethodPost, queryURL, queryBody(t, tb, func(q *queryRequest) { q.Query = "SELECT * FROM `" + fakes.BigQueryTable + "`" })},
		{"a DML text", http.MethodPost, queryURL, queryBody(t, tb, func(q *queryRequest) { q.Query = dml })},
		{"a query with a second statement", http.MethodPost, queryURL, queryBody(t, tb, func(q *queryRequest) { q.Query = tb.changeQuery() + ";\nDROP TABLE x" })},
		{"a duplicate query", http.MethodPost, queryURL, editBody(t, tb, `{"query":`, `{"query":`+string(dmlJSON)+`,"query":`)},
		{"a duplicate useLegacySql", http.MethodPost, queryURL, editBody(t, tb, `"useLegacySql":false`, `"useLegacySql":true,"useLegacySql":false`)},
		{"keys in another order", http.MethodPost, queryURL, sortedBody(t, tb)},
		{"a key in capitals", http.MethodPost, queryURL, editBody(t, tb, `"useLegacySql":false`, `"UseLegacySql":false`)},
		{"spaces", http.MethodPost, queryURL, editBody(t, tb, `"useLegacySql":false`, `"useLegacySql": false`)},
		{"data after the body", http.MethodPost, queryURL, queryBody(t, tb, nil) + `{"query":` + string(dmlJSON) + `}`},
		{"an unknown body field", http.MethodPost, queryURL, editBody(t, tb, `"useLegacySql":false`, `"useLegacySql":false,"destinationTable":{"tableId":"x"}`)},
		{"an unknown parameter field", http.MethodPost, queryURL, editBody(t, tb, `"parameterType":`, `"x":1,"parameterType":`)},
		{"a missing maximumBytesBilled", http.MethodPost, queryURL, editBody(t, tb, `,"maximumBytesBilled":"100000000000"`, ``)},
		{"a larger maximumBytesBilled", http.MethodPost, queryURL, queryBody(t, tb, func(q *queryRequest) { q.MaximumBytesBilled = "100000000001" })},
		{"a maximumBytesBilled of 0", http.MethodPost, queryURL, queryBody(t, tb, func(q *queryRequest) { q.MaximumBytesBilled = "0" })},
		{"legacy SQL", http.MethodPost, queryURL, queryBody(t, tb, func(q *queryRequest) { q.UseLegacySQL = true })},
		{"no useLegacySql", http.MethodPost, queryURL, editBody(t, tb, `"useLegacySql":false,`, ``)},
		{"a body that is not JSON", http.MethodPost, queryURL, "query=1"},
		{"a body above 64 KB", http.MethodPost, queryURL, queryBody(t, tb, func(q *queryRequest) { q.RequestID = strings.Repeat("a", 65<<10) })},
		{"no body", http.MethodPost, queryURL, ""},
		{"jobs.insert", http.MethodPost, base + "/jobs", queryBody(t, tb, nil)},
		{"tabledata.list", http.MethodGet, tableURL + "/data", ""},
		{"another table", http.MethodGet, base + "/datasets/billing_export/tables/other", ""},
		{"another project", http.MethodGet, "https://" + bigQueryHost + "/bigquery/v2/projects/other-project/queries/job_1", ""},
		{"a parameter of tables.get", http.MethodGet, tableURL + "?selectedFields=cost", ""},
		{"another parameter of getQueryResults", http.MethodGet, queryURL + "/job_1?location=US&startIndex=5", ""},
		{"a PUT of the table", http.MethodPut, tableURL, "{}"},
		{"a PATCH of the table", http.MethodPatch, tableURL, "{}"},
		{"a DELETE of the table", http.MethodDelete, tableURL, ""},
		{"a DELETE of a job", http.MethodDelete, queryURL + "/job_1", ""},
		{"a GET of the queries", http.MethodGet, queryURL, ""},
		{"a path that cleaning changes", http.MethodGet, base + "/datasets/x/../billing_export/tables/gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9", ""},
		{"an encoded slash", http.MethodGet, queryURL + "/job%2F1?location=US", ""},
		{"another host", http.MethodGet, "https://example.com/bigquery/v2/projects/billing-admin/datasets/billing_export/tables/gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9", ""},
		{"http", http.MethodGet, "http://" + strings.TrimPrefix(tableURL, "https://"), ""},
		{"the token on the BigQuery host", http.MethodPost, "https://" + bigQueryHost + "/token", "grant_type=x"},
	}
	before := len(fake.Requests())
	for _, c := range cases {
		if err := send(t, cl.http, c.method, c.url, c.body); !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s: want a blocked request, got %v", c.name, err)
		}
	}
	if got := fake.Requests()[before:]; len(got) != 0 {
		t.Errorf("the fake must record no blocked request, got %+v", got)
	}
	if n := strings.Count(logs.String(), "operation blocked"); n != len(cases) {
		t.Errorf("want %d log entries, got %d:\n%s", len(cases), n, logs)
	}
	if strings.Contains(logs.String(), "selectedFields") || strings.Contains(logs.String(), "DROP") {
		t.Errorf("a log entry has the query string or the body:\n%s", logs)
	}
}

func TestGuardBlocksQueriesBeforeTheSchema(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	cfg, _ := ParseConfig(conn.Config)
	ref, _ := ParseTable(cfg.Table)
	cl, err := c.newClient(context.Background(), conn, cfg, ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := send(t, cl.http, http.MethodPost, queryURL, queryBody(t, goldenTable(true), nil)); !errors.Is(err, connectors.ErrBlocked) {
		t.Fatalf("want a blocked request, got %v", err)
	}
	if len(fake.Requests()) != 0 {
		t.Fatal("a blocked request must send no token request")
	}
}

func TestTokenGuard(t *testing.T) {
	var logs bytes.Buffer
	var sent []string
	next := roundTrip(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.Method+" "+r.URL.String())
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
	})
	ref, _ := ParseTable(fakes.BigQueryTable)
	g := newGuard(next, tokenHost, (&Connector{}).AllowedOperations(), ref, 0, slog.New(slog.NewTextHandler(&logs, nil)), "c1")
	hc := &http.Client{Transport: g}
	if err := send(t, hc, http.MethodPost, tokenURL, "grant_type=refresh_token"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, url string }{
		{http.MethodPost, "https://example.com/token"},
		{http.MethodPost, "https://accounts.google.com/o/oauth2/token"},
		{http.MethodGet, tokenURL},
		{http.MethodPost, "https://" + tokenHost + "/revoke"},
		{http.MethodPost, tokenURL + "?x=1"},
		{http.MethodPost, "http://" + tokenHost + "/token"},
		{http.MethodGet, tableURL},
	} {
		if err := send(t, hc, c.method, c.url, "grant_type=refresh_token"); !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s %s: want a blocked request, got %v", c.method, c.url, err)
		}
	}
	if len(sent) != 1 || strings.Count(logs.String(), "operation blocked") != 7 {
		t.Errorf("sent %q, logs:\n%s", sent, logs.String())
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A full test and a full fetch send only allowed operations, and they use each allowed operation (section 5.9.5).
func TestFakeRecordsTheAllowedOperations(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	if res, err := c.Test(context.Background(), conn); err != nil || !res.Ready() {
		t.Fatalf("test: %+v, %v", res, err)
	}
	if _, err := fetch(t, c, conn, nil); err != nil {
		t.Fatal(err)
	}
	got := map[connectors.Operation]bool{}
	prefix := "/bigquery/v2/projects/" + fakes.BigQueryProject
	for _, r := range fake.Requests() {
		op := connectors.Operation{Method: r.Method}
		switch {
		case r.Path == "/token":
			op.Path = tokenPath
		case r.Path == prefix+"/queries":
			op.Path = queriesPath
		case strings.HasPrefix(r.Path, prefix+"/queries/"):
			op.Path = resultsPath
		case strings.HasPrefix(r.Path, prefix+"/datasets/"):
			op.Path = tablePath
		default:
			t.Errorf("an unknown request: %+v", r)
		}
		got[op] = true
	}
	want := c.AllowedOperations()
	if len(got) != len(want) {
		t.Errorf("got the operations %v, want %v", got, want)
	}
	for _, op := range want {
		if !got[op] {
			t.Errorf("the fake recorded no %v", op)
		}
	}
}
