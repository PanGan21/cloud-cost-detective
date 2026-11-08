package opencost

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
	day6 = fakes.OpenCostDay
	day5 = day6.Add(-24 * time.Hour)
	day7 = day6.Add(24 * time.Hour)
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
	return connectors.Connection{ID: "c1", Connector: ID, Name: "OpenCost", Config: b}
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

func TestFetchWritesTheGoldenFiles(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7.Add(3 * time.Hour))
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day6)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 2 || !res.FetchedTo.Equal(day7) || len(res.Notes) != 0 {
		t.Fatalf("want 2 files, fetched_to %v, and no notes, got %+v, %v, and %q", day7, res.Files, res.FetchedTo, res.Notes)
	}
	metrics, billing := res.Files[0], res.Files[1]
	// Hours 00 and 02 have 2 workloads, and hour 01 has 1. __unallocated__ and __unmounted__ get no metric rows.
	// The usage of checkout in hour 02 is null, so it gives no row.
	if metrics.Kind != domain.KindMetrics || metrics.Rows != 19 || filepath.Base(metrics.Path) != "opencost-20261107T0300Z.metrics.csv.gz" {
		t.Errorf("metrics file: %+v", metrics)
	}
	// checkout: cpu, memory, load_balancer. trainer: all 6 parts. __unallocated__: cpu and memory. __unmounted__: storage.
	if billing.Kind != domain.KindBilling || billing.Rows != 12 || filepath.Base(billing.Path) != "opencost-20261107T0300Z.billing.csv.gz" {
		t.Errorf("billing file: %+v", billing)
	}
	golden(t, "fetch.metrics.csv", readGzip(t, metrics.Path))
	golden(t, "fetch.billing.csv", readGzip(t, billing.Path))

	requests := fake.Requests()
	if len(requests) != 24 {
		t.Fatalf("want 24 requests, got %d", len(requests))
	}
	for h, r := range requests {
		q := r.Query
		if q.Get("window") != fakes.HourWindow(day6.Add(time.Duration(h)*time.Hour)) || q.Get("aggregate") != "cluster,namespace,controllerKind,controller" ||
			q.Get("step") != "1h" || q.Get("includeIdle") != "false" {
			t.Errorf("request %d: %v", h, q)
		}
	}
}

func TestFetchGivesTheSameFilesTwoTimes(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7.Add(3 * time.Hour))
	conn := connection(t, fake.Server.URL, nil)
	first, err := fetch(t, c, conn, day6)
	if err != nil {
		t.Fatal(err)
	}
	second, err := fetch(t, c, conn, day6)
	if err != nil {
		t.Fatal(err)
	}
	for i := range first.Files {
		if readGzip(t, first.Files[i].Path) != readGzip(t, second.Files[i].Path) {
			t.Errorf("two fetches of the same period give different %s files", first.Files[i].Kind)
		}
	}
}

func TestFetchUsesTheCurrencyAndTheLabelKeys(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7.Add(3 * time.Hour))
	res, err := fetch(t, c, connection(t, fake.Server.URL, map[string]any{"currency": "EUR", "label_keys": []string{"team"}}), day6)
	if err != nil {
		t.Fatal(err)
	}
	got := readGzip(t, res.Files[1].Path)
	if !strings.Contains(got, `,EUR,`) || strings.Contains(got, `,USD,`) {
		t.Errorf("the billing file does not use EUR:\n%s", got)
	}
	if !strings.Contains(got, `"{""team"":""payments""}"`) || strings.Contains(got, "checkout\"\"") {
		t.Errorf("the tags are not only the team label:\n%s", got)
	}
}

func TestFetchReadsOnlyTheLast60Days(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7.Add(3 * time.Hour))
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day7.Add(-70*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := "The fetch reads only the last 60 days. Data from Aug 29 to Sep 7 is not in the workspace."
	if len(res.Notes) != 1 || res.Notes[0] != want || len(fake.Requests()) != 60*24 {
		t.Errorf("want the note %q and %d requests, got %q and %d", want, 60*24, res.Notes, len(fake.Requests()))
	}
}

func TestFetchFailsAbove10000Workloads(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	var b strings.Builder
	b.WriteString(`{"code":200,"data":[{`)
	for i := range 10001 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"w%d":{"name":"w%d","properties":{"cluster":"prod-eks","namespace":"ns","controllerKind":"deployment","controller":"w%d"}}`, i, i, i)
	}
	b.WriteString(`}]}`)
	fake.SetAnswer(fakes.HourWindow(day6.Add(5*time.Hour)), b.String())
	c, _ := newConnector(day7.Add(3 * time.Hour))
	_, err := fetch(t, c, connection(t, fake.Server.URL, nil), day6)
	wantError(t, err, "OpenCost gives more than 10,000 workloads in one hour.",
		"The tool supports at most 10,000 workloads in one cluster. Report this problem if you need more.")
}

func TestFetchStopsAtTheRowLimit(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7.Add(3 * time.Hour))
	c.maxRows = 10 // day 5 has no rows, and day 6 has 31
	res, err := fetch(t, c, connection(t, fake.Server.URL, nil), day5)
	if err != nil {
		t.Fatal(err)
	}
	if !res.FetchedTo.Equal(day6) || len(res.Files) != 0 || !slices.Equal(res.Notes, []string{"The fetch continues at the next run."}) {
		t.Errorf("want fetched_to %v, no files, and the note, got %v, %+v, and %q", day6, res.FetchedTo, res.Files, res.Notes)
	}

	_, err = fetch(t, c, connection(t, fake.Server.URL, nil), day6)
	wantError(t, err, "One day of data has more than 5,000,000 rows.", "Fetch again when OpenCost is less busy.")
}

func TestFetchCancelDeletesTheFiles(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	fake.SetDelay(20 * time.Millisecond)
	c, _ := newConnector(day7.Add(3 * time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	dir := t.TempDir()
	_, err := c.Fetch(ctx, connection(t, fake.Server.URL, nil), connectors.FetchRequest{From: day6, Dir: dir})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want the error of the context, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("a canceled fetch left %d files", len(entries))
	}
}

func TestTest(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7)
	res, err := c.Test(context.Background(), connection(t, fake.Server.URL, nil))
	if err != nil {
		t.Fatal(err)
	}
	target := strings.TrimPrefix(fake.Server.URL, "http://")
	want := []connectors.TestLine{{State: connectors.TestPassed, Text: "Connected to OpenCost at " + target + ". It has data for the cluster prod-eks."}}
	if !slices.Equal(res.Lines, want) {
		t.Errorf("want %+v, got %+v", want, res.Lines)
	}
	q := fake.Requests()[0].Query
	if q.Get("window") != "1d" || q.Get("aggregate") != "cluster" || q.Get("step") != "1d" {
		t.Errorf("test request: %v", q)
	}

	fake.SetAnswer("1d", "")
	res, err = c.Test(context.Background(), connection(t, fake.Server.URL, nil))
	if err != nil {
		t.Fatal(err)
	}
	want = []connectors.TestLine{{State: connectors.TestWarning, Text: "OpenCost has no allocation data yet. It needs about 1 hour of data after its start."}}
	if !slices.Equal(res.Lines, want) || !res.Ready() {
		t.Errorf("want %+v, got %+v", want, res.Lines)
	}
}

func TestTestFailures(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7)
	conn := connection(t, fake.Server.URL, nil)

	fake.SetStatus(http.StatusUnauthorized)
	res, err := c.Test(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	want := connectors.TestLine{State: connectors.TestFailed, Text: "The server refused the credentials (401).", Fix: "Add the password or the token."}
	if res.Lines[0] != want {
		t.Errorf("want %+v, got %+v", want, res.Lines)
	}

	fake.SetStatus(0)
	fake.SetAnswer("1d", "<html>not OpenCost</html>")
	res, err = c.Test(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ready() || res.Lines[0].Text != "The answer is not an answer of the OpenCost allocation API." {
		t.Errorf("got %+v", res.Lines)
	}
}

func TestTestWithBearerAndNoSecretAsksForTheToken(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, _ := newConnector(day7)
	res, err := c.Test(context.Background(), connection(t, fake.Server.URL, map[string]any{"auth": "bearer"}))
	if err != nil {
		t.Fatal(err)
	}
	want := connectors.TestLine{State: connectors.TestFailed, Text: "Add the token for this address.", Fix: "Store the token, then test again."}
	if res.Ready() || res.Lines[0] != want || len(fake.Requests()) != 0 {
		t.Errorf("got %+v and %d requests", res.Lines, len(fake.Requests()))
	}
}

func TestGuard(t *testing.T) {
	fake := fakes.NewOpenCost(t)
	c, logs := newConnector(day7)
	conn := connection(t, fake.Server.URL+"/opencost", nil)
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
		{http.MethodPost, "/opencost/allocation"},
		{http.MethodPut, "/opencost/allocation"},
		{http.MethodPatch, "/opencost/allocation"},
		{http.MethodDelete, "/opencost/allocation"},
		{http.MethodGet, "/opencost/assets"},
		{http.MethodGet, "/opencost/allocation/compute"},
		{http.MethodGet, "/allocation"},
		{http.MethodGet, "/opencost/allocation/"},
		{http.MethodGet, "/opencost/x/../allocation"},
		{http.MethodGet, "/opencost//allocation"},
		{http.MethodGet, "/opencost%2Fallocation"},
	}
	for _, b := range blocked {
		req, err := http.NewRequest(b.method, fake.Server.URL+b.path+"?window=secret_marker", nil)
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
	fake := fakes.NewOpenCost(t)
	c, logs := newConnector(day7.Add(3 * time.Hour))
	conn := connection(t, fake.Server.URL, nil)
	if _, err := c.Test(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(t, c, conn, day6); err != nil {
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
	bad.Currency = "usd"
	bad.LabelKeys = make([]string, 21)
	b, err := json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range c.Check(b) {
		texts = append(texts, e.Text)
	}
	want := []string{
		"The currency must be a code of 3 capital letters, for example USD.",
		"The list must have at most 20 label keys.",
		"Each label key must be a Prometheus label name of 1 to 128 characters, for example app.",
	}
	if !slices.Equal(texts, want) {
		t.Errorf("want %q, got %q", want, texts)
	}
	for _, keys := range [][]string{{"bad key"}, {"app;team"}, {"1app"}, {"app.kubernetes.io/name"}} {
		bad := DefaultConfig()
		bad.LabelKeys = keys
		b, _ := json.Marshal(bad)
		if errs := c.Check(b); len(errs) != 1 || errs[0].Field != "label_keys" || errs[0].Fix == "" {
			t.Errorf("%q: got %+v", keys, errs)
		}
	}
	if got := c.Target(valid); got != "127.0.0.1:9003" {
		t.Errorf("target: %s", got)
	}
}
