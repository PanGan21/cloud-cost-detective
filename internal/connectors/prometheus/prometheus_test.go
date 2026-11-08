package prometheus

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var update = flag.Bool("update", false, "write the golden files")

var (
	day5 = time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	day6 = day5.Add(24 * time.Hour)
	day7 = day6.Add(24 * time.Hour)
	cpu  = DefaultConfig().Queries[0].Expression
	gpu  = DefaultConfig().Queries[2].Expression
)

// newConnector returns a connector with a fixed clock and short waits, and its log.
func newConnector(now time.Time) (*Connector, *bytes.Buffer) {
	var logs bytes.Buffer
	c := New(slog.New(slog.NewTextHandler(&logs, nil)))
	c.now = func() time.Time { return now }
	c.tune = func(cl *httpclient.Client) { cl.Retry.Waits = []time.Duration{time.Millisecond, time.Millisecond} }
	return c, &logs
}

func connection(t *testing.T, address string, fields map[string]any) connectors.Connection {
	t.Helper()
	config := map[string]any{"url": address}
	for k, v := range fields {
		config[k] = v
	}
	b, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "Prometheus", Config: b}
}

func fetch(t *testing.T, c *Connector, conn connectors.Connection, from time.Time) (connectors.FetchResult, error) {
	t.Helper()
	return c.Fetch(context.Background(), conn, connectors.FetchRequest{From: from, Dir: t.TempDir()})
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

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs from the golden file:\n%s", name, got)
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

func TestFetchWritesTheGoldenFile(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day7.Add(12 * time.Minute))
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day5)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || res.Files[0].Kind != domain.KindMetrics || res.Files[0].Rows != 40 {
		t.Fatalf("want one metrics file with 40 rows, got %+v", res.Files)
	}
	if got := filepath.Base(res.Files[0].Path); got != "prometheus-20261107T0012Z.metrics.csv.gz" {
		t.Errorf("file name: %s", got)
	}
	if !res.FetchedTo.Equal(day7) || len(res.Notes) != 0 {
		t.Errorf("want fetched_to %v and no notes, got %v and %q", day7, res.FetchedTo, res.Notes)
	}
	golden(t, "fetch.metrics.csv", readGzip(t, res.Files[0].Path))

	// One request for each query and each day. end is the last step before the end of the day.
	var ranges []string
	for _, r := range fake.Requests() {
		if r.Path == "/api/v1/query_range" {
			ranges = append(ranges, r.Query.Get("start")+"-"+r.Query.Get("end")+"-"+r.Query.Get("step"))
		}
	}
	d5, d6 := day5.Unix(), day6.Unix()
	want := []string{}
	for _, d := range []int64{d5, d6} {
		for range 3 {
			want = append(want, fmt.Sprintf("%d-%d-300", d, d+86400-300))
		}
	}
	if !slices.Equal(ranges, want) {
		t.Errorf("want ranges %v, got %v", want, ranges)
	}
}

func TestFetchGivesTheSameFileTwoTimes(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day7.Add(12 * time.Minute))
	conn := connection(t, fake.Server.URL, nil)
	first, err := fetch(t, c, conn, day5)
	if err != nil {
		t.Fatal(err)
	}
	second, err := fetch(t, c, conn, day5)
	if err != nil {
		t.Fatal(err)
	}
	if readGzip(t, first.Files[0].Path) != readGzip(t, second.Files[0].Path) {
		t.Error("two fetches of the same period give different files")
	}
}

func TestFetchEndsTenMinutesBeforeNowOnAStep(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day6.Add(12*time.Hour + 17*time.Minute))
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day6)
	if err != nil {
		t.Fatal(err)
	}
	to := day6.Add(12*time.Hour + 5*time.Minute)
	if !res.FetchedTo.Equal(to) {
		t.Errorf("want fetched_to %v, got %v", to, res.FetchedTo)
	}
	r := fake.Requests()[0]
	if r.Query.Get("end") != strconv.FormatInt(day6.Add(12*time.Hour).Unix(), 10) {
		t.Errorf("end: %s", r.Query.Get("end"))
	}
	// The points at 00:00, 06:00, and 12:00 of 5 series.
	if res.Files[0].Rows != 15 {
		t.Errorf("want 15 rows, got %d", res.Files[0].Rows)
	}
}

func TestFetchReadsOnlyTheLast60Days(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day7.Add(12 * time.Minute))
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day7.Add(-70*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := "The fetch reads only the last 60 days. Data from Aug 29 to Sep 7 is not in the workspace."
	if len(res.Notes) != 1 || res.Notes[0] != want {
		t.Errorf("want the note %q, got %q", want, res.Notes)
	}
	if first := fake.Requests()[0].Query.Get("start"); first != strconv.FormatInt(day7.Add(-60*24*time.Hour).Unix(), 10) {
		t.Errorf("start: %s", first)
	}
}

func TestFetchSkipsValuesThatAreNotNumbers(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	fake.SetSeries(gpu, []fakes.PrometheusSeries{{
		Metric: map[string]string{"Hostname": "gpu-node-1"},
		Values: [][2]any{{float64(day6.Unix()), "NaN"}, {float64(day6.Unix() + 300), "+Inf"}, {float64(day6.Unix() + 600), "50"}},
	}})
	c, _ := newConnector(day7.Add(12 * time.Minute))
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day6)
	if err != nil {
		t.Fatal(err)
	}
	want := "2 points were not numbers. The fetch skipped them."
	if len(res.Notes) != 1 || res.Notes[0] != want {
		t.Errorf("want the note %q, got %q", want, res.Notes)
	}
	if got := readGzip(t, res.Files[0].Path); strings.Contains(got, "Inf") || strings.Contains(got, "NaN") {
		t.Errorf("the file has a value that is not a number:\n%s", got)
	}
}

func TestFetchProblems(t *testing.T) {
	many := make([]fakes.PrometheusSeries, 2001)
	for i := range many {
		many[i] = fakes.PrometheusSeries{Metric: map[string]string{"instance": fmt.Sprint(i)}, Values: [][2]any{{float64(day6.Unix()), "1"}}}
	}
	point := [][2]any{{float64(day6.Unix()), "1"}}
	tests := []struct {
		name      string
		series    []fakes.PrometheusSeries
		status    int
		text, fix string
	}{
		{"no alias label", []fakes.PrometheusSeries{{Metric: map[string]string{"job": "node"}, Values: point}}, 0,
			"Query 1 gives series with no alias label.", "Group the query by its alias label, for example avg by (instance) (...)."},
		{"two series for one alias", []fakes.PrometheusSeries{
			{Metric: map[string]string{"instance": "a", "cpu": "0"}, Values: point},
			{Metric: map[string]string{"instance": "a", "cpu": "1"}, Values: point},
		}, 0, "Query 1 gives 2 series for one alias.", "Group the query by its alias label only."},
		{"more than 2,000 series", many, 0, "Query 1 gives more than 2,000 series.", `Add a filter to the query, for example {job="node"}.`},
		{"status 400", nil, http.StatusBadRequest, "Prometheus rejected query 1 (400).", "Run the query in the Prometheus UI to see the error."},
		{"status 422", nil, http.StatusUnprocessableEntity, "Prometheus rejected query 1 (422).", "Run the query in the Prometheus UI to see the error."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakes.NewPrometheus(t)
			if tt.series != nil {
				fake.SetSeries(cpu, tt.series)
			}
			fake.SetStatus(tt.status)
			c, _ := newConnector(day7.Add(12 * time.Minute))
			dir := t.TempDir()
			_, err := c.Fetch(context.Background(), connection(t, fake.Server.URL, nil), connectors.FetchRequest{From: day6, Dir: dir})
			wantError(t, err, tt.text, tt.fix)
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("a failed fetch left %d files", len(entries))
			}
		})
	}
}

func TestFetchStopsAtTheRowLimit(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day7.Add(12 * time.Minute))
	c.maxRows = 30 // one golden day has 20 rows
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day5)
	if err != nil {
		t.Fatal(err)
	}
	if !res.FetchedTo.Equal(day6) || res.Files[0].Rows != 20 || !slices.Equal(res.Notes, []string{"The fetch continues at the next run."}) {
		t.Errorf("want fetched_to %v, 20 rows, and the note, got %v, %d rows, and %q", day6, res.FetchedTo, res.Files[0].Rows, res.Notes)
	}

	c.maxRows = 10
	_, err = fetch(t, c, connection(t, fake.Server.URL, nil), day5)
	wantError(t, err, "One day of data has more than 5,000,000 rows.", dayLimitFix)
}

func TestFetchStopsAtTheTimeLimit(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	fake.SetDelay(100 * time.Millisecond) // a day has 3 requests
	c, _ := newConnector(day7.Add(12 * time.Minute))
	res, err := fetchWithin(t, c, connection(t, fake.Server.URL, nil), day5, 450*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if !res.FetchedTo.Equal(day6) || res.Files[0].Rows != 20 || !slices.Equal(res.Notes, []string{"The fetch continues at the next run."}) {
		t.Errorf("want fetched_to %v, 20 rows, and the note, got %v, %d rows, and %q", day6, res.FetchedTo, res.Files[0].Rows, res.Notes)
	}

	_, err = fetchWithin(t, c, connection(t, fake.Server.URL, nil), day5, 150*time.Millisecond)
	wantError(t, err, "One day of data took more than 15 minutes.", dayLimitFix)
}

func fetchWithin(t *testing.T, c *Connector, conn connectors.Connection, from time.Time, limit time.Duration) (connectors.FetchResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return c.Fetch(ctx, conn, connectors.FetchRequest{From: from, Dir: t.TempDir()})
}

func TestFetchCancelDeletesTheFiles(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	fake.SetDelay(200 * time.Millisecond)
	c, _ := newConnector(day7.Add(12 * time.Minute))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	dir := t.TempDir()
	_, err := c.Fetch(ctx, connection(t, fake.Server.URL, nil), connectors.FetchRequest{From: day5, Dir: dir})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want the error of the context, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("a canceled fetch left %d files", len(entries))
	}
}

func TestTest(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day7)
	res, err := c.Test(context.Background(), connection(t, fake.Server.URL, nil))
	if err != nil {
		t.Fatal(err)
	}
	target := strings.TrimPrefix(fake.Server.URL, "http://")
	want := []connectors.TestLine{
		{State: connectors.TestPassed, Text: "Connected to Prometheus at " + target + "."},
		{State: connectors.TestPassed, Text: "Query 1 (CPU): 2 series."},
		{State: connectors.TestPassed, Text: "Query 2 (Memory): 2 series."},
		{State: connectors.TestPassed, Text: "Query 3 (GPU): 1 series."},
	}
	if !slices.Equal(res.Lines, want) {
		t.Errorf("want %+v, got %+v", want, res.Lines)
	}
}

func TestTestWarnsForAQueryWithNoSeries(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	fake.SetSeries(cpu, nil)
	fake.SetSeries(gpu, nil)
	c, _ := newConnector(day7)
	res, err := c.Test(context.Background(), connection(t, fake.Server.URL, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ready() {
		t.Error("a warning must not stop the connection")
	}
	cpuLine := connectors.TestLine{State: connectors.TestWarning, Text: "Query 1 (CPU): no series.", Fix: "Install the node exporter, or change the query."}
	gpuLine := connectors.TestLine{State: connectors.TestWarning, Text: "Query 3 (GPU): no series. Without GPU nodes, this is normal."}
	if res.Lines[1] != cpuLine || res.Lines[3] != gpuLine {
		t.Errorf("got %+v", res.Lines)
	}
}

func TestTestAppliesTheProblemChecks(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	fake.SetSeries(gpu, []fakes.PrometheusSeries{{Metric: map[string]string{"instance": "x"}, Values: [][2]any{{float64(day6.Unix()), "1"}}}})
	c, _ := newConnector(day7)
	res, err := c.Test(context.Background(), connection(t, fake.Server.URL, nil))
	if err != nil {
		t.Fatal(err)
	}
	want := connectors.TestLine{State: connectors.TestFailed, Text: "Query 3 gives series with no alias label.", Fix: "Group the query by its alias label, for example avg by (instance) (...)."}
	if res.Ready() || res.Lines[3] != want {
		t.Errorf("want %+v, got %+v", want, res.Lines)
	}
}

func TestTestNeedsTheSecretOfTheSignIn(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day7)
	for auth, word := range map[string]string{"bearer": "token", "basic": "password"} {
		res, err := c.Test(context.Background(), connection(t, fake.Server.URL, map[string]any{"auth": auth, "username": "u"}))
		if err != nil {
			t.Fatal(err)
		}
		want := connectors.TestLine{State: connectors.TestFailed, Text: "Add the " + word + " for this address.", Fix: "Store the " + word + ", then test again."}
		if res.Ready() || res.Lines[0] != want || len(fake.Requests()) != 0 {
			t.Errorf("%s: got %+v and %d requests", auth, res.Lines, len(fake.Requests()))
		}
	}
}

func TestSignIn(t *testing.T) {
	tests := []struct {
		fields map[string]any
		want   string
	}{
		{map[string]any{"auth": "none"}, ""},
		{map[string]any{"auth": "basic", "username": "ccd"}, "Basic Y2NkOnMzY3JldA=="},
		{map[string]any{"auth": "bearer"}, "Bearer s3cret"},
	}
	for _, tt := range tests {
		fake := fakes.NewPrometheus(t)
		c, _ := newConnector(day7)
		conn := connection(t, fake.Server.URL, tt.fields)
		conn.Secret = "s3cret"
		if _, err := c.Test(context.Background(), conn); err != nil {
			t.Fatal(err)
		}
		for _, r := range fake.Requests() {
			if r.Authorization != tt.want {
				t.Errorf("%v: want the header %q, got %q", tt.fields["auth"], tt.want, r.Authorization)
			}
		}
	}
}

func TestErrorsOfTheServer(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, _ := newConnector(day7)
	conn := connection(t, fake.Server.URL, nil)

	fake.SetStatus(http.StatusUnauthorized)
	_, err := fetch(t, c, conn, day6)
	wantError(t, err, "The server refused the credentials (401).", "Add the password or the token.")

	conn.Secret = "s3cret"
	conn.Config = connection(t, fake.Server.URL, map[string]any{"auth": "bearer"}).Config
	fake.SetStatus(http.StatusForbidden)
	_, err = fetch(t, c, conn, day6)
	wantError(t, err, "The server refused the credentials (403).", "Check the user name and the password, or the token.")

	fake.SetStatus(http.StatusServiceUnavailable)
	_, err = fetch(t, c, conn, day6)
	wantError(t, err, "The server had an error (503).", "Try again later.")

	fake.SetStatus(0)
	fake.FailNext(http.StatusServiceUnavailable, http.StatusBadGateway)
	if _, err := fetch(t, c, conn, day6); err != nil {
		t.Errorf("two errors before a 200 must give a result, got %v", err)
	}
}

func TestErrorsNeverShowTheQuery(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	fake.SetDelay(time.Second)
	c, _ := newConnector(day7)
	c.tune = func(cl *httpclient.Client) { cl.Retry.Timeout = 50 * time.Millisecond }
	_, err := fetch(t, c, connection(t, fake.Server.URL, nil), day6)
	target := strings.TrimPrefix(fake.Server.URL, "http://")
	wantError(t, err, target+" did not answer in 30 seconds.", "Try again later.")
	if strings.Contains(err.Error(), "node_cpu") || strings.Contains(err.Error(), "query") {
		t.Errorf("the error shows the query: %v", err)
	}
}

func TestGuard(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, logs := newConnector(day7.Add(12 * time.Minute))
	conn := connection(t, fake.Server.URL+"/prom", nil)
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := c.client(conn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: cl.Transport()}
	blocked := []struct{ method, path string }{
		{http.MethodPost, "/prom/api/v1/query"},
		{http.MethodPut, "/prom/api/v1/query"},
		{http.MethodPatch, "/prom/api/v1/query_range"},
		{http.MethodDelete, "/prom/api/v1/query_range"},
		{http.MethodGet, "/prom/api/v1/status/config"},
		{http.MethodGet, "/prom/api/v1/admin/tsdb/delete_series"},
		{http.MethodGet, "/api/v1/query"},
		{http.MethodGet, "/prom/api/v1/query/"},
		{http.MethodGet, "/prom/api/v1/../v1/query"},
		{http.MethodGet, "/prom//api/v1/query"},
		{http.MethodGet, "/prom/api%2Fv1/query"},
	}
	for _, b := range blocked {
		req, err := http.NewRequest(b.method, fake.Server.URL+b.path+"?query=secret_marker", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Do(req); !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s %s: want blocked, got %v", b.method, b.path, err)
		}
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("the fake server received %d blocked requests", n)
	}
	if n := strings.Count(logs.String(), "operation blocked"); n != len(blocked) {
		t.Errorf("want %d log entries, got %d", len(blocked), n)
	}
	if strings.Contains(logs.String(), "secret_marker") {
		t.Error("a log entry has the query string")
	}
}

func TestFullTestAndFetchUseOnlyTheAllowedOperations(t *testing.T) {
	fake := fakes.NewPrometheus(t)
	c, logs := newConnector(day7.Add(12 * time.Minute))
	conn := connection(t, fake.Server.URL+"/", nil)
	if _, err := c.Test(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(t, c, conn, day5); err != nil {
		t.Fatal(err)
	}
	got := map[connectors.Operation]bool{}
	for _, r := range fake.Requests() {
		got[connectors.Operation{Method: r.Method, Path: r.Path}] = true
	}
	want := map[connectors.Operation]bool{}
	for _, op := range c.AllowedOperations() {
		want[connectors.Operation{Method: op.Method, Path: strings.ReplaceAll(op.Path, "<base>", "")}] = true
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("want the operations %v, got %v", want, got)
	}
	if strings.Contains(logs.String(), "operation blocked") {
		t.Errorf("the connector sent a blocked request: %s", logs.String())
	}
}

func TestCheck(t *testing.T) {
	c, _ := newConnector(day7)
	valid, err := json.Marshal(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if errs := c.Check(valid); len(errs) != 0 {
		t.Errorf("the default config has problems: %+v", errs)
	}
	bad := DefaultConfig()
	bad.Auth, bad.Username = "basic", ""
	bad.Queries[0].Metric = "cpu"
	bad.Queries[1].Expression = strings.Repeat("x", 4001)
	bad.Queries[2].AliasLabel = "host name"
	b, err := json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range c.Check(b) {
		texts = append(texts, e.Text)
	}
	want := []string{
		"A sign-in with a password needs a user name.",
		"Query 1: the metric must be a metric name of the tool, for example cpu_utilization_pct.",
		"Query 2: the query must have 1 to 4,000 characters.",
		"Query 3: the alias label must be a Prometheus label name, for example instance.",
	}
	if !slices.Equal(texts, want) {
		t.Errorf("want %q, got %q", want, texts)
	}
	none := DefaultConfig()
	none.Queries = nil
	b, _ = json.Marshal(none)
	if errs := c.Check(b); len(errs) != 1 || errs[0].Text != "The list must have 1 to 20 queries." {
		t.Errorf("got %+v", errs)
	}
	if got := c.Target(valid); got != "127.0.0.1:9090" {
		t.Errorf("target: %s", got)
	}
}
