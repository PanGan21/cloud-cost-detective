package bigquery

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

var update = flag.Bool("update", false, "write the golden files")

// fetchStart is the start of the fetches of the tests. Until day 15, the watched months with the default history
// are August to November 2026.
var fetchStart = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

func month(m time.Month) time.Time { return time.Date(2026, m, 1, 0, 0, 0, 0, time.UTC) }

// sandbox makes the tests read no real Google credentials (section 10.4, item 14). HOME is an empty folder, and
// GOOGLE_APPLICATION_CREDENTIALS names a golden key, which the connector must ignore.
func sandbox(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	key := filepath.Join(t.TempDir(), "key.json")
	writeFile(t, key, fakes.BigQueryFile(t, "service-account.json"))
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", key)
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); strings.HasPrefix(name, "CLOUDSDK_") {
			t.Setenv(name, "")
		}
	}
	return home
}

// signInWithGcloud writes the application default credentials of gcloud into the sandbox home.
func signInWithGcloud(t *testing.T, home string, data []byte) {
	t.Helper()
	p, err := adcPath()
	if err != nil || !strings.HasPrefix(p, home) {
		t.Fatalf("the credentials file %s is not in the sandbox: %v", p, err)
	}
	writeFile(t, p, data)
}

func writeFile(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// redirect sends each request that passed the guards to the fake server. Only tests use it.
type redirect struct {
	to   *url.URL
	next http.RoundTripper
}

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host, req.Host = r.to.Scheme, r.to.Host, ""
	return r.next.RoundTrip(req)
}

// newTestConnector returns a connector that sends its requests to fake, with a fixed clock and short waits.
func newTestConnector(t *testing.T, fake *fakes.BigQuery) (*Connector, *bytes.Buffer) {
	t.Helper()
	to, err := url.Parse(fake.Server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	c := newConnector(slog.New(slog.NewTextHandler(&logs, nil)))
	c.now = func() time.Time { return fetchStart }
	c.transport = func() http.RoundTripper { return redirect{to: to, next: &http.Transport{}} }
	c.tune = func(r *retry.Transport) { r.Waits = []time.Duration{time.Millisecond, time.Millisecond} }
	return c, &logs
}

func connection(t *testing.T, fields map[string]any, secret string) connectors.Connection {
	t.Helper()
	config := map[string]any{"table": fakes.BigQueryTable}
	for k, v := range fields {
		config[k] = v
	}
	b, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "Google Cloud billing", Config: b, Secret: secret}
}

// setUp returns a fake, a connector, and a connection that signs in with the gcloud credentials of the sandbox.
func setUp(t *testing.T) (*fakes.BigQuery, *Connector, connectors.Connection, *bytes.Buffer) {
	t.Helper()
	home := sandbox(t)
	signInWithGcloud(t, home, fakes.BigQueryFile(t, "authorized-user.json"))
	fake := fakes.NewBigQuery(t)
	c, logs := newTestConnector(t, fake)
	return fake, c, connection(t, nil, ""), logs
}

func fetch(t *testing.T, c *Connector, conn connectors.Connection, state json.RawMessage) (connectors.FetchResult, error) {
	t.Helper()
	return c.Fetch(context.Background(), conn, connectors.FetchRequest{To: fetchStart, State: state, Dir: t.TempDir()})
}

func readGzip(t *testing.T, p string) string {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// golden compares got with a golden file. With -update, it writes the file first.
func golden(t *testing.T, p, got string) {
	t.Helper()
	if *update {
		writeFile(t, p, []byte(got))
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs from the golden file:\n%s", p, got)
	}
}

func wantError(t *testing.T, err error, text, fix string) {
	t.Helper()
	e, ok := domain.AsError(err)
	if !ok {
		t.Fatalf("want the error %q, got %v", text, err)
	}
	if e.Detail != text || e.Fix != fix {
		t.Errorf("want %q with the fix %q, got %q with the fix %q", text, fix, e.Detail, e.Fix)
	}
}

// goldenTable is the table of the golden export after tables.get.
func goldenTable(detailed bool) table {
	ref, _ := ParseTable(fakes.BigQueryTable)
	return table{ref: ref, location: "US", partition: "_PARTITIONTIME", partitionType: "TIMESTAMP", detailed: detailed}
}

// The fake compares each query text with these golden texts. Thus a change of a text needs a review of the files.
func TestQueryTextsMatchTheGoldenTexts(t *testing.T) {
	dir := filepath.Join("..", "fakes", "testdata", "bigquery")
	golden(t, filepath.Join(dir, "change.sql"), goldenTable(true).changeQuery())
	golden(t, filepath.Join(dir, "month.sql"), goldenTable(true).monthQuery())
	golden(t, filepath.Join(dir, "month-standard.sql"), goldenTable(false).monthQuery())
}

func TestQueryParameters(t *testing.T) {
	tb := goldenTable(true)
	b, err := json.Marshal(tb.monthRequest(month(time.September), 100_000_000_000))
	if err != nil {
		t.Fatal(err)
	}
	want := `"queryParameters":[{"name":"month","parameterType":{"type":"STRING"},"parameterValue":{"value":"202609"}},` +
		`{"name":"month_start","parameterType":{"type":"DATE"},"parameterValue":{"value":"2026-09-01"}}]`
	if !strings.Contains(string(b), want) || !strings.Contains(string(b), `"maximumBytesBilled":"100000000000"`) ||
		!strings.Contains(string(b), `"useLegacySql":false`) {
		t.Fatalf("got %s", b)
	}
	if !strings.Contains(tb.changeQuery(), "WHERE _PARTITIONTIME >= TIMESTAMP(DATE_SUB(@month_start, INTERVAL 1 MONTH))") {
		t.Fatalf("a TIMESTAMP column needs a TIMESTAMP value: %s", tb.changeQuery())
	}
	if strings.Contains(tb.changeQuery(), "INTERVAL 2 MONTH") {
		t.Fatalf("the change query reads all partitions from the oldest month: %s", tb.changeQuery())
	}
	tb.partition, tb.partitionType = "usage_date", "DATE"
	if !strings.Contains(tb.changeQuery(), "WHERE usage_date >= DATE_SUB(@month_start, INTERVAL 1 MONTH)") {
		t.Fatalf("the filter must use the partition column: %s", tb.changeQuery())
	}
	if !strings.Contains(tb.monthQuery(), "usage_date >= DATE_SUB(@month_start, INTERVAL 1 MONTH) AND usage_date < DATE_ADD(@month_start, INTERVAL 2 MONTH)") {
		t.Fatalf("the month query must stop at the second month after the month: %s", tb.monthQuery())
	}
}

// TestTestDryRunsTheOldestMonth shows that the test measures the oldest watched month. With the upper partition
// bound, it reads the most partitions of all month queries.
func TestTestDryRunsTheOldestMonth(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	if _, err := c.Test(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
	var months []string
	for _, r := range fake.Requests() {
		if r.Body["dryRun"] != true {
			continue
		}
		params, _ := r.Body["queryParameters"].([]any)
		for _, p := range params {
			if m, _ := p.(map[string]any); m["name"] == "month" {
				months = append(months, m["parameterValue"].(map[string]any)["value"].(string))
			}
		}
	}
	oldest := billing.WatchedMonths(fetchStart, billing.DefaultHistoryMonths)[0].Format("200601")
	if len(months) != 1 || months[0] != oldest {
		t.Fatalf("dry runs of the months %v, want %s", months, oldest)
	}
}

func TestFetchWritesTheGoldenFiles(t *testing.T) {
	_, c, conn, _ := setUp(t)
	res, err := fetch(t, c, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	// August has no rows, and July is not a watched month.
	want := []time.Time{month(time.September), month(time.October), month(time.November)}
	if len(res.Files) != len(want) {
		t.Fatalf("want 3 files, got %+v", res.Files)
	}
	for i, f := range res.Files {
		if !f.Month.Equal(want[i]) || f.Kind != domain.KindBilling || f.Profile != mappings.IDGeneric || f.TimeZone != "America/Los_Angeles" {
			t.Errorf("file %d: %+v", i, f)
		}
		if f.Path != filepath.Join(filepath.Dir(filepath.Dir(f.Path)), billing.MonthKey(f.Month), "bigquery-20261114T1000Z.billing.csv.gz") {
			t.Errorf("file %d has the path %s", i, f.Path)
		}
	}
	if res.Files[0].Rows != 4 || res.Files[1].Rows != 2 || res.Files[2].Rows != 1 {
		t.Errorf("rows: %d, %d, %d", res.Files[0].Rows, res.Files[1].Rows, res.Files[2].Rows)
	}
	sep := readGzip(t, res.Files[0].Path)
	golden(t, filepath.Join("testdata", "september.csv"), sep)
	// The usage of August 31 with the invoice month September counts in September (section 10.4, item 14).
	if !strings.Contains(sep, "2026-08-31T07:00:00.000000Z,2026-08-31T08:00:00.000000Z,1.5,USD,Compute Engine,Google Cloud,01A2B3-C4D5E6-F7A8B9,shop-prod,") ||
		!strings.Contains(sep, ",usage,2026-09-01,") {
		t.Error("the September file must hold the August usage with the billing period September")
	}
	if !res.From.Equal(month(time.August)) || !res.FetchedTo.IsZero() {
		t.Errorf("from %v, fetched to %v", res.From, res.FetchedTo)
	}
	if len(res.Notes) != 1 || res.Notes[0] != "The export has no data before September 2026. Import older months as files." {
		t.Errorf("notes: %q", res.Notes)
	}
	wantState := `{"months":[{"month":"2026-09","check":{"last_export":"1790841600000000","rows":"3"}},` +
		`{"month":"2026-10","check":{"last_export":"1793520000000000","rows":"2"}},` +
		`{"month":"2026-11","check":{"last_export":"1794700800000000","rows":"1"}}]}`
	if string(res.State) != wantState {
		t.Errorf("state:\n%s\nwant\n%s", res.State, wantState)
	}
}

func TestFetchReadsOnlyChangedMonths(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	first, err := fetch(t, c, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := len(fake.Requests())
	res, err := fetch(t, c, conn, first.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 || len(res.Notes) != 0 || string(res.State) != string(first.State) {
		t.Fatalf("a fetch with no change: %+v", res)
	}
	for _, r := range fake.Requests()[before:] {
		if r.QueryName != "" && r.QueryName != "change" {
			t.Errorf("a fetch with no change sent the query %s", r.QueryName)
		}
	}

	oct := fake.Month("202610")
	oct.ExportTime = "1793606400000000"
	oct.TableRows, oct.Rows = 1, oct.Rows[:1]
	fake.SetMonth("202610", oct)
	res, err = fetch(t, c, conn, first.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || !res.Files[0].Month.Equal(month(time.October)) || res.Files[0].Rows != 1 {
		t.Fatalf("want the file of October only, got %+v", res.Files)
	}
	state, err := billing.DecodeState(res.State)
	if err != nil {
		t.Fatal(err)
	}
	if it, _ := state.Get(month(time.October)); it.Check["rows"] != "1" || it.Check["last_export"] != "1793606400000000" {
		t.Errorf("October state: %+v", it)
	}
}

func TestStandardExportHasNoResourceIDs(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	fake.SetStandard(true)
	res, err := fetch(t, c, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readGzip(t, res.Files[0].Path); strings.Contains(got, "projects/shop-prod") {
		t.Errorf("the standard export has no resource names:\n%s", got)
	}
	for _, r := range fake.Requests() {
		if r.QueryName == "month" {
			t.Error("the standard export needs the month query with no resource column")
		}
	}
}

func TestRowLimitStopsAtAWholeMonth(t *testing.T) {
	// The table rows of September, October, and November are 3, 2, and 1. With the credit row, September has 4 rows.
	for _, c := range []struct {
		name    string
		max     int64
		months  int
		failure bool
	}{
		{"all months fit", 7, 3, false},
		{"the credit rows pass the limit in October", 5, 1, false},
		{"the change query count passes the limit in November", 5 + 1, 2, false},
		{"the credit rows pass the limit in the first month", 3, 0, true},
		{"the change query count passes the limit in the first month", 2, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, conn2, conn, _ := setUp(t)
			conn2.maxRows = c.max
			res, err := fetch(t, conn2, conn, nil)
			if c.failure {
				wantError(t, err, "One month has more than 20,000,000 rows.", "Report this problem. The tool reads at most 20,000,000 rows in one fetch.")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Files) != c.months {
				t.Fatalf("want %d months, got %+v", c.months, res.Files)
			}
			state, _ := billing.DecodeState(res.State)
			if len(state.Months) != c.months {
				t.Errorf("the state must have only the months that the fetch read: %s", res.State)
			}
			continues := len(res.Notes) > 0 && res.Notes[len(res.Notes)-1] == billing.NoteContinues
			if continues != (c.months < 3) {
				t.Errorf("notes: %q", res.Notes)
			}
		})
	}
}

func TestQueryErrors(t *testing.T) {
	for _, c := range []struct {
		name, query, reason string
		code                int
		text, fix           string
	}{
		{"month above the query limit", "month", "bytesBilledLimitExceeded", 400,
			"The query of September 2026 reads more than 100 GB.", "Increase the query limit in Settings."},
		{"month query refused", "month", "invalidQuery", 400,
			"BigQuery refused the query of September 2026 (400).", "Report this problem."},
		{"month query with no reason", "month", "", 400,
			"BigQuery refused the query of September 2026 (400).", "Report this problem."},
		{"change query above the query limit", "change", "bytesBilledLimitExceeded", 400,
			"The query of the watched months reads more than 100 GB.", "Increase the query limit in Settings."},
		{"no job permission", "", "accessDenied", 403,
			"This account cannot run queries in the project billing-admin (403).", "Give this account the role BigQuery Job User on the project billing-admin."},
		{"server error", "", "backendError", 500, "BigQuery had an error (500).", "Try again later."},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake, conn2, conn, logs := setUp(t)
			fake.SetQueryError(c.query, c.code, c.reason)
			_, err := fetch(t, conn2, conn, nil)
			wantError(t, err, c.text, c.fix)
			if strings.Contains(err.Error(), "secret-row-value") || strings.Contains(err.Error(), "SELECT") || strings.Contains(logs.String(), "secret-row-value") {
				t.Errorf("the error shows the message or the SQL of BigQuery: %v", err)
			}
		})
	}
}

func TestRetryRunsNoSecondQuery(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	// The token request and tables.get pass. The change query gets 503 one time.
	fake.FailNext(0, 0, 503)
	if _, err := fetch(t, c, conn, nil); err != nil {
		t.Fatal(err)
	}
	var ids []any
	for _, r := range fake.Requests() {
		if r.Body != nil && r.Body["query"] != nil && strings.HasPrefix(r.Body["query"].(string), "SELECT invoice.month") {
			ids = append(ids, r.Body["requestId"])
		}
	}
	if len(ids) != 2 || ids[0] != ids[1] || ids[0] == "" {
		t.Fatalf("a retry must send the same body with the same requestId: %v", ids)
	}
}

func TestTest(t *testing.T) {
	connected := connectors.TestLine{State: connectors.TestPassed, Text: "Connected to the table billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9 in the location US."}
	for _, c := range []struct {
		name   string
		script func(f *fakes.BigQuery)
		fields map[string]any
		want   []connectors.TestLine
	}{
		{"passes", nil, nil, []connectors.TestLine{connected, {State: connectors.TestPassed, Text: "One month reads about 2.4 GB."}}},
		{"standard export", func(f *fakes.BigQuery) { f.SetStandard(true) }, nil, []connectors.TestLine{connected,
			{State: connectors.TestWarning, Text: "This is the standard export. It has no resource IDs, so resource rules cannot run.", Fix: "Use the detailed export."},
			{State: connectors.TestPassed, Text: "One month reads about 2.4 GB."}}},
		{"above the query limit", func(f *fakes.BigQuery) { f.DryRunBytes = 140_000_000_000 }, nil, []connectors.TestLine{connected,
			{State: connectors.TestFailed, Text: "One month reads about 140 GB. The query limit is 100 GB.", Fix: "Increase the query limit, or use the standard export."}}},
		{"higher query limit", func(f *fakes.BigQuery) { f.DryRunBytes = 140_000_000_000 }, map[string]any{"query_limit_gb": 200}, []connectors.TestLine{connected,
			{State: connectors.TestPassed, Text: "One month reads about 140 GB."}}},
		{"no job permission", func(f *fakes.BigQuery) { f.SetQueryError("month", 403, "accessDenied") }, nil, []connectors.TestLine{connected,
			{State: connectors.TestFailed, Text: "This account cannot run queries in the project billing-admin (403).", Fix: "Give this account the role BigQuery Job User on the project billing-admin."}}},
		{"no table", func(f *fakes.BigQuery) { f.SetTableStatus(404) }, nil, []connectors.TestLine{
			{State: connectors.TestFailed, Text: "The table does not exist, or this account cannot see it.", Fix: "Give this account the role BigQuery Data Viewer on the dataset."}}},
		{"table refused", func(f *fakes.BigQuery) { f.SetTableStatus(403) }, nil, []connectors.TestLine{
			{State: connectors.TestFailed, Text: "Google refused access to the table (403).", Fix: "Give this account the role BigQuery Data Viewer on the dataset."}}},
		{"empty table", nil, map[string]any{"table": ""}, []connectors.TestLine{
			{State: connectors.TestFailed, Text: "Add the table of the billing export.", Fix: "Type the full ID of the table: project.dataset.table.", Field: "table"}}},
		{"invalid table and no key", nil, map[string]any{"table": "billing_export.costs", "auth": AuthKey}, []connectors.TestLine{
			{State: connectors.TestFailed, Text: "The table must have the form project.dataset.table.", Fix: tableFormError().Fix, Field: "table"},
			{State: connectors.TestFailed, Text: "Add the service account key.", Fix: "Store the service account key, then test again.", Field: "secret"}}},
		{"no key", nil, map[string]any{"auth": AuthKey}, []connectors.TestLine{
			{State: connectors.TestFailed, Text: "Add the service account key.", Fix: "Store the service account key, then test again.", Field: "secret"}}},
		{"refused sign-in", func(f *fakes.BigQuery) { f.SetTokenStatus(400) }, nil, []connectors.TestLine{
			{State: connectors.TestFailed, Text: "Google refused the sign-in.", Fix: "Run gcloud auth application-default login again."}}},
		{"token server error", func(f *fakes.BigQuery) { f.SetTokenStatus(500) }, nil, []connectors.TestLine{
			{State: connectors.TestFailed, Text: "Google had an error (500).", Fix: "Try again later.", Transient: true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake, conn2, _, _ := setUp(t)
			if c.script != nil {
				c.script(fake)
			}
			res, err := conn2.Test(context.Background(), connection(t, c.fields, ""))
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Lines) != len(c.want) {
				t.Fatalf("got %+v", res.Lines)
			}
			for i := range c.want {
				if res.Lines[i] != c.want[i] {
					t.Errorf("line %d: got %+v, want %+v", i, res.Lines[i], c.want[i])
				}
			}
		})
	}
}

func TestSchema(t *testing.T) {
	ref, _ := ParseTable(fakes.BigQueryTable)
	var detailed tableAnswer
	if err := json.Unmarshal(fakes.BigQueryFile(t, "table-detailed.json"), &detailed); err != nil {
		t.Fatal(err)
	}
	tb, err := newTable(ref, detailed)
	if err != nil || tb != goldenTable(true) {
		t.Fatalf("got %+v, %v", tb, err)
	}
	withField := detailed
	withField.TimePartitioning = &struct {
		Field string `json:"field"`
	}{Field: "export_time"}
	if tb, err := newTable(ref, withField); err != nil || tb.partition != "export_time" || tb.partitionType != "TIMESTAMP" {
		t.Fatalf("the partition column comes from timePartitioning.field: %+v, %v", tb, err)
	}
	for name, change := range map[string]func(a *tableAnswer){
		"a missing column":          func(a *tableAnswer) { a.Schema.Fields = a.Schema.Fields[1:] },
		"no partitions":             func(a *tableAnswer) { a.TimePartitioning = nil },
		"a partition column of SQL": func(a *tableAnswer) { a.TimePartitioning.Field = "cost) OR (1=1" },
		"a partition column of another type": func(a *tableAnswer) {
			a.TimePartitioning.Field = "cost"
		},
	} {
		a := detailed
		a.Schema.Fields = append(a.Schema.Fields[:0:0], detailed.Schema.Fields...)
		a.TimePartitioning = &struct {
			Field string `json:"field"`
		}{}
		change(&a)
		if _, err := newTable(ref, a); err != errNotBillingExport {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestFailedFetchDeletesTheEarlierMonths(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	short := "x"
	m := fake.Month("202610")
	m.Rows = [][]*string{{&short}}
	fake.SetMonth("202610", m)
	dir := t.TempDir()
	_, err := c.Fetch(context.Background(), conn, connectors.FetchRequest{To: fetchStart, Dir: dir})
	if err == nil {
		t.Fatal("want an error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files stay: %v", entries)
	}
}
