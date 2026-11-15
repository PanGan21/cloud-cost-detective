package azurecostapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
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
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

var update = flag.Bool("update", false, "write the golden files")

// now is the clock of the tests: the watched months are August to November 2026.
var now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

func month(m time.Month) time.Time { return time.Date(2026, m, 1, 0, 0, 0, 0, time.UTC) }

// newConnector returns a connector for the fake, with the fixed clock, and records the waits.
func newConnector(t *testing.T, fake *fakes.CostManagement) (*Connector, *[]time.Duration, *bytes.Buffer) {
	t.Helper()
	fakes.AzureCLI(t, false, now.Add(time.Hour))
	var logs bytes.Buffer
	c := New(slog.New(slog.NewTextHandler(&logs, nil)))
	c.now = func() time.Time { return now }
	c.endpoint = fake.URL()
	waits := &[]time.Duration{}
	c.sleep = func(_ context.Context, d time.Duration) error { *waits = append(*waits, d); return nil }
	return c, waits, &logs
}

func connection(t *testing.T, scope string, history int) connectors.Connection {
	t.Helper()
	b, err := json.Marshal(map[string]any{"scope": scope, "history_months": history})
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "Azure cost totals", Config: b}
}

func fetch(t *testing.T, c *Connector, conn connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	t.Helper()
	if req.To.IsZero() {
		req.To = now
	}
	req.Dir = t.TempDir()
	return c.Fetch(context.Background(), conn, req)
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
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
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

func TestFetchGivesTheGoldenFiles(t *testing.T) {
	// The golden answers have no rows in August, and no rows in September for the EA. Such a month gives a note.
	for _, tc := range []struct {
		name, scope string
		notes       []string
	}{
		{"mca", fakes.AzureMCAScope, []string{"Cost Management has no totals for August 2026."}},
		{"ea", fakes.AzureEAScope, []string{"Cost Management has no totals for August 2026.", "Cost Management has no totals for September 2026."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fakes.NewCostManagement(t)
			c, _, logs := newConnector(t, fake)
			res, err := fetch(t, c, connection(t, tc.scope, 3), connectors.FetchRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if !res.From.Equal(month(8)) || !slices.Equal(res.Notes, tc.notes) {
				t.Errorf("from %v, notes %q", res.From, res.Notes)
			}
			var months []string
			for _, f := range res.Files {
				months = append(months, billing.MonthKey(f.Month))
				if f.Kind != domain.KindBilling || f.Profile != mappings.IDGeneric || f.TimeZone != "UTC" || f.Rows <= 0 ||
					filepath.Base(f.Path) != "azure_cost_api-20261114T1000Z.billing.csv.gz" {
					t.Errorf("file %+v", f)
				}
				golden(t, tc.name+"-"+billing.MonthKey(f.Month)+".csv", readGzip(t, f.Path))
			}
			want := map[string][]string{"mca": {"2026-09", "2026-10", "2026-11"}, "ea": {"2026-10", "2026-11"}}[tc.name]
			if !slices.Equal(months, want) {
				t.Errorf("months %v, want %v", months, want)
			}
			state, err := billing.DecodeState(res.State)
			if err != nil || len(state.Months) != 4 {
				t.Errorf("state %s, %v", res.State, err)
			}
			if strings.Contains(logs.String(), "blocked") {
				t.Errorf("blocked requests:\n%s", logs)
			}
		})
	}
}

func TestFetchSendsTheFixedQueries(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	if _, err := fetch(t, c, connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{}); err != nil {
		t.Fatal(err)
	}
	queries := fake.Queries()
	// August: 2 queries. September: 5 rows of each type, 2 pages each. October and November: 1 page each.
	if len(queries) != 10 {
		t.Fatalf("want 10 requests, got %d: %+v", len(queries), queries)
	}
	want := []fakes.CostQuery{
		{Type: actualCost, From: "2026-08-01T00:00:00Z", To: "2026-08-31T23:59:59Z"},
		{Type: amortizedCost, From: "2026-08-01T00:00:00Z", To: "2026-08-31T23:59:59Z"},
		{Type: actualCost, From: "2026-09-01T00:00:00Z", To: "2026-09-30T23:59:59Z"},
		{Type: actualCost, From: "2026-09-01T00:00:00Z", To: "2026-09-30T23:59:59Z", SkipToken: "4"},
	}
	for i, w := range want {
		q := queries[i]
		w.Path, w.Column = fakes.AzureMCAScope+queryPath, "Cost"
		if q != w {
			t.Errorf("query %d: got %+v, want %+v", i, q, w)
		}
	}
	// The current month ends with the last full UTC day.
	if last := queries[len(queries)-1]; last.From != "2026-11-01T00:00:00Z" || last.To != "2026-11-13T23:59:59Z" {
		t.Errorf("last query %+v", last)
	}
}

func TestFetchGivesTheSameBytesForTheSameTotals(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	conn := connection(t, fakes.AzureEAScope, 3)
	a, err := fetch(t, c, conn, connectors.FetchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := fetch(t, c, conn, connectors.FetchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range a.Files {
		x, _ := os.ReadFile(a.Files[i].Path)
		y, _ := os.ReadFile(b.Files[i].Path)
		if !bytes.Equal(x, y) {
			t.Errorf("%s: the files differ", billing.MonthName(a.Files[i].Month))
		}
	}
}

func TestLaterFetchReadsTheCurrentAndThePreviousMonth(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	var state billing.State
	for _, m := range billing.WatchedMonths(now, 3) {
		state.SetCheck(m, map[string]string{})
	}
	raw, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	res, err := fetch(t, c, connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{From: now.Add(-24 * time.Hour), State: raw})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 2 || !res.Files[0].Month.Equal(month(10)) || !res.From.Equal(month(10)) {
		t.Fatalf("got %+v", res.Files)
	}
}

// A request limit can stop a fetch before an older month. The next fetch reads that month too.
func TestLaterFetchReadsTheWatchedMonthsThatNoFetchRead(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	var state billing.State
	state.SetCheck(month(9), map[string]string{})
	raw, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	res, err := fetch(t, c, connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{From: now.Add(-24 * time.Hour), State: raw})
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	for _, q := range fake.Queries() {
		if !slices.Contains(from, q.From) {
			from = append(from, q.From)
		}
	}
	if want := []string{"2026-08-01T00:00:00Z", "2026-10-01T00:00:00Z", "2026-11-01T00:00:00Z"}; !slices.Equal(from, want) {
		t.Fatalf("got the queries from %q, want %q", from, want)
	}
	if !res.From.Equal(month(8)) {
		t.Errorf("from %v", res.From)
	}
}

func TestFetchOnTheFirstUTCDaySkipsTheCurrentMonth(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	dec1 := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return dec1 }
	res, err := fetch(t, c, connection(t, fakes.AzureMCAScope, 0), connectors.FetchRequest{To: dec1, From: dec1.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || !res.Files[0].Month.Equal(month(11)) {
		t.Fatalf("got %+v", res.Files)
	}
	for _, q := range fake.Queries() {
		if q.From != "2026-11-01T00:00:00Z" || q.To != "2026-11-30T23:59:59Z" {
			t.Errorf("query %+v", q)
		}
	}
}

func TestFetchSkipsHeldMonths(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	var asked []string
	holder := func(_ context.Context, provider, account string, m time.Time) (string, error) {
		asked = append(asked, provider+" "+account+" "+billing.MonthKey(m))
		if m.Equal(month(9)) {
			return "the connection Azure billing", nil
		}
		return "", nil
	}
	res, err := fetch(t, c, connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{Holder: holder})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 2 || !slices.Equal(res.Notes, []string{"The quick start skips September 2026, because the connection Azure billing has it.", "Cost Management has no totals for August 2026."}) {
		t.Fatalf("got %+v and %q", res.Files, res.Notes)
	}
	if asked[0] != "Microsoft AB12-CD34-EF5-GH6 2026-08" {
		t.Errorf("holder calls %q", asked)
	}
	for _, q := range fake.Queries() {
		if strings.HasPrefix(q.From, "2026-09") {
			t.Errorf("a request for the held month: %+v", q)
		}
	}
}

func TestFetchWithAllMonthsHeldSendsNoRequest(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	holder := func(context.Context, string, string, time.Time) (string, error) {
		return "the connection Azure billing", nil
	}
	res, err := fetch(t, c, connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{Holder: holder})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 || !slices.Equal(res.Notes, []string{billing.AllHeldNote}) || len(fake.Queries()) != 0 {
		t.Fatalf("got %+v, %q, and %d requests", res.Files, res.Notes, len(fake.Queries()))
	}
}

func TestFetchStopsAtTheRequestLimit(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	// August needs 2 requests and September 4. October does not fit.
	c.maxRequests = 6
	res, err := fetch(t, c, connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || !res.Files[0].Month.Equal(month(9)) || !slices.Equal(res.Notes, []string{"Cost Management has no totals for August 2026.", billing.NoteContinues}) {
		t.Fatalf("got %+v and %q", res.Files, res.Notes)
	}
	state, _ := billing.DecodeState(res.State)
	if len(state.Months) != 2 {
		t.Errorf("the state must have August and September: %s", res.State)
	}

	c.maxRequests = 1
	_, err = fetch(t, c, connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{})
	wantError(t, err, "One month needs more than 20 requests.", "Report this problem.")
}

func TestFetchWaitsAfterA429(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, waits, _ := newConnector(t, fake)
	fake.Throttle(
		http.Header{"X-Ms-Ratelimit-Microsoft.costmanagement-Qpu-Retry-After": {"5"}, "Retry-After": {"2"},
			"X-Ms-Ratelimit-Microsoft.costmanagement-Entity-Retry-After": {"7"}},
		http.Header{"X-Ms-Ratelimit-Microsoft.costmanagement-Tenant-Retry-After": {"300"}},
	)
	if _, err := fetch(t, c, connection(t, fakes.AzureEAScope, 0), connectors.FetchRequest{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*waits, []time.Duration{7 * time.Second, 60 * time.Second}) {
		t.Errorf("waits %v", *waits)
	}

	*waits = nil
	fake.Throttle(http.Header{}, http.Header{}, http.Header{})
	_, err := fetch(t, c, connection(t, fakes.AzureEAScope, 0), connectors.FetchRequest{})
	wantError(t, err, "Azure limits the cost queries of this scope.", "Fetch again in one hour.")
	if len(*waits) != 2 {
		t.Errorf("want 3 tries, got the waits %v", *waits)
	}
}

func TestFetchErrors(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	conn := connection(t, fakes.AzureEAScope, 0)
	fake.SetStatus(http.StatusForbidden)
	_, err := fetch(t, c, conn, connectors.FetchRequest{})
	wantError(t, err, "Azure refused the cost query (403).", "Give your account a reader role on this billing scope. Select Show the policy, then give the role of your agreement.")
	fake.SetStatus(http.StatusServiceUnavailable)
	_, err = fetch(t, c, conn, connectors.FetchRequest{})
	wantError(t, err, "Azure had an error (503).", "Try again later.")
	fake.SetStatus(0)
	_, err = fetch(t, c, connection(t, "", 0), connectors.FetchRequest{})
	wantError(t, err, "Add the billing scope.", fixScope)
}

func TestTest(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, waits, _ := newConnector(t, fake)
	cases := []struct {
		name, scope string
		status      int
		throttle    bool
		want        connectors.TestLine
	}{
		{"EA", fakes.AzureEAScope, 0, false, connectors.TestLine{State: connectors.TestPassed, Text: "Connected to Cost Management for the billing account 1234567."}},
		{"MCA", fakes.AzureMCAScope, 0, false, connectors.TestLine{State: connectors.TestPassed, Text: "Connected to Cost Management for the billing profile AB12-CD34-EF5-GH6."}},
		{"403", fakes.AzureEAScope, http.StatusForbidden, false, connectors.TestLine{State: connectors.TestFailed,
			Text: "Azure refused the cost query (403).", Fix: "Give your account a reader role on this billing scope. Select Show the policy, then give the role of your agreement."}},
		{"401", fakes.AzureEAScope, http.StatusUnauthorized, false, connectors.TestLine{State: connectors.TestFailed,
			Text: "Azure refused the cost query (401).", Fix: "Give your account a reader role on this billing scope. Select Show the policy, then give the role of your agreement."}},
		{"429", fakes.AzureEAScope, 0, true, connectors.TestLine{State: connectors.TestWarning,
			Text: "Azure limits the cost queries of this scope now.", Fix: "Test again in one hour."}},
		{"no scope", "", 0, false, connectors.TestLine{State: connectors.TestFailed, Text: "Add the billing scope.", Fix: fixScope, Field: "scope"}},
		{"MCA account", "/providers/Microsoft.Billing/billingAccounts/1a2b:3c4d_2019-05-31", 0, false, connectors.TestLine{State: connectors.TestFailed,
			Text: "For a Microsoft Customer Agreement, use the scope of a billing profile.", Fix: "Add /billingProfiles/<ID> to the scope. az billing profile list gives the ID.", Field: "scope"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(fake.Queries())
			fake.SetStatus(tc.status)
			if tc.throttle {
				fake.Throttle(http.Header{"Retry-After": {"1"}})
			}
			res, err := c.Test(context.Background(), connection(t, tc.scope, 3))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(res.Lines, []connectors.TestLine{tc.want}) {
				t.Fatalf("got %+v", res.Lines)
			}
			queries := fake.Queries()[before:]
			if tc.scope != "" && !strings.Contains(tc.name, "account") {
				if len(queries) != 1 || queries[0].Type != actualCost || queries[0].From != "2026-11-13T00:00:00Z" || queries[0].To != "2026-11-13T23:59:59Z" {
					t.Errorf("want one query of the last full day, got %+v", queries)
				}
			}
		})
	}
	if len(*waits) != 0 {
		t.Errorf("the test must not wait: %v", *waits)
	}
}

func TestTestOfTheAzureCLI(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, logs := newConnector(t, fake)
	fakes.NoAzureCLI(t)
	res, _ := c.Test(context.Background(), connection(t, fakes.AzureEAScope, 3))
	if !slices.Equal(res.Lines, []connectors.TestLine{{State: connectors.TestFailed, Text: "The tool cannot find the az command in PATH.", Fix: "Add the folder of az to PATH in the cron job. Then test again."}}) {
		t.Errorf("got %+v", res.Lines)
	}
	fakes.AzureCLI(t, true, time.Time{})
	res, _ = c.Test(context.Background(), connection(t, fakes.AzureEAScope, 3))
	if !slices.Equal(res.Lines, []connectors.TestLine{{State: connectors.TestFailed, Text: "The Azure CLI did not give a token.", Fix: "Run az login. Then test again."}}) {
		t.Errorf("got %+v", res.Lines)
	}
	if len(fake.Queries()) != 0 || strings.Contains(logs.String(), "secret-refresh-value") {
		t.Error("no token must send no request and log no output of az")
	}
}

func TestCheck(t *testing.T) {
	c := New(slog.Default())
	for _, s := range []string{"", fakes.AzureEAScope, fakes.AzureMCAScope} {
		if errs := c.Check(json.RawMessage(`{"scope":"` + s + `","history_months":12}`)); len(errs) != 0 {
			t.Errorf("%s: %+v", s, errs)
		}
	}
	other := "The scope must be a billing account or a billing profile, for example /providers/Microsoft.Billing/billingAccounts/1234567."
	for cfg, text := range map[string]string{
		`{"scope":"/subscriptions/00000000-0000-0000-0000-000000000001"}`:                other,
		`{"scope":"/providers/Microsoft.Billing/billingAccounts/1234567/"}`:              other,
		`{"scope":"/providers/Microsoft.Billing/billingAccounts/1234567/departments/9"}`: other,
		`{"scope":"/providers/Microsoft.Billing/billingAccounts/a b"}`:                   other,
		`{"scope":"/providers/Microsoft.Billing/billingAccounts/1a2b:3c4d_2019-05-31"}`:  "For a Microsoft Customer Agreement, use the scope of a billing profile.",
		`{"history_months":13}`: "The history must be a whole number from 0 to 12.",
		`{"auth":"sas"}`:        "The sign-in must be azure_cli.",
	} {
		errs := c.Check(json.RawMessage(cfg))
		if len(errs) != 1 || errs[0].Text != text {
			t.Errorf("%s: want %q, got %+v", cfg, text, errs)
		}
	}
	d := c.Describe()
	if d.Group != connectors.GroupQuickStart || !slices.Equal(d.LocalAuth, []string{AuthAzureCLI}) {
		t.Errorf("description %+v", d)
	}
	for scope, want := range map[string]string{
		fakes.AzureEAScope:  "Cost Management, billing account 1234567",
		fakes.AzureMCAScope: "Cost Management, billing profile AB12-CD34-EF5-GH6",
		"":                  "Cost Management",
	} {
		if got := c.Target(json.RawMessage(`{"scope":"` + scope + `"}`)); got != want {
			t.Errorf("target of %q: got %q, want %q", scope, got, want)
		}
	}
}

func TestGuardBlocksOtherRequests(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, logs := newConnector(t, fake)
	s, _ := parseScope(fakes.AzureEAScope)
	cl := c.client(connection(t, fakes.AzureEAScope, 3), s, month(8), now.Truncate(24*time.Hour), 1)
	good := newBody(actualCost, "PreTaxCost", month(10), month(11))
	goodJSON, _ := json.Marshal(good)
	change := func(f func(m map[string]any)) string {
		var m map[string]any
		_ = json.Unmarshal(goodJSON, &m)
		f(m)
		b, _ := json.Marshal(m)
		return string(b)
	}
	base := fake.Server.URL + fakes.AzureEAScope + queryPath + "?api-version=" + apiVersion
	cases := []struct{ name, method, url, body string }{
		{"GET", http.MethodGet, base, string(goodJSON)},
		{"PUT", http.MethodPut, base, string(goodJSON)},
		{"export run", http.MethodPost, fake.Server.URL + fakes.AzureEAScope + "/providers/Microsoft.CostManagement/exports/focus-daily/run?api-version=" + apiVersion, string(goodJSON)},
		{"other scope", http.MethodPost, fake.Server.URL + fakes.AzureMCAScope + queryPath + "?api-version=" + apiVersion, string(goodJSON)},
		{"other api-version", http.MethodPost, fake.Server.URL + fakes.AzureEAScope + queryPath + "?api-version=2019-11-01", string(goodJSON)},
		{"extra parameter", http.MethodPost, base + "&$top=10", string(goodJSON)},
		{"another body field", http.MethodPost, base, change(func(m map[string]any) { m["dataset"].(map[string]any)["filter"] = map[string]any{} })},
		{"a filter", http.MethodPost, base, change(func(m map[string]any) { m["filter"] = "x" })},
		{"another type", http.MethodPost, base, change(func(m map[string]any) { m["type"] = "Usage" })},
		{"another column", http.MethodPost, base, change(func(m map[string]any) {
			m["dataset"].(map[string]any)["aggregation"] = map[string]any{"totalCost": map[string]any{"name": "Cost", "function": "Sum"}}
		})},
		{"another grouping", http.MethodPost, base, change(func(m map[string]any) {
			m["dataset"].(map[string]any)["grouping"] = []any{map[string]any{"type": "Dimension", "name": "ResourceId"}}
		})},
		{"a period outside the months", http.MethodPost, base, string(mustJSON(newBody(actualCost, "PreTaxCost", month(6), month(7))))},
		{"a period after today", http.MethodPost, base, string(mustJSON(newBody(actualCost, "PreTaxCost", month(11), month(12))))},
		{"another key case", http.MethodPost, base, strings.Replace(string(goodJSON), `"type"`, `"TYPE"`, 1)},
		{"a large body", http.MethodPost, base, string(goodJSON) + strings.Repeat(" ", maxBody)},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
		if _, err := cl.http.Do(req); !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s: want blocked, got %v", tc.name, err)
		}
	}
	if n := len(fake.Queries()); n != 0 {
		t.Fatalf("the fake recorded %d blocked requests", n)
	}
	if !strings.Contains(logs.String(), "operation blocked") {
		t.Error("no log entry")
	}
	req, _ := http.NewRequest(http.MethodPost, base, bytes.NewReader(goodJSON))
	req.Header.Set("Authorization", "Bearer "+fakes.AzureToken)
	res, err := cl.http.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("the fixed query: %v %v", err, res)
	}
	res.Body.Close()
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestOnlyAllowedOperations(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	conn := connection(t, fakes.AzureMCAScope, 3)
	if _, err := c.Test(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(t, c, conn, connectors.FetchRequest{}); err != nil {
		t.Fatal(err)
	}
	ops := c.AllowedOperations()
	for _, q := range fake.Queries() {
		if len(ops) != 1 || ops[0].Method != http.MethodPost || strings.Replace(ops[0].Path, "<scope>", fakes.AzureMCAScope, 1) != q.Path {
			t.Errorf("the request %s is not an allowed operation %v", q.Path, ops)
		}
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{"1.5E-7": "0.00000015", "12.50": "12.50", "-2.5e2": "-250", "0": "0"} {
		if got, err := plain(json.Number(in)); err != nil || got != want {
			t.Errorf("%s: got %q, %v", in, got, err)
		}
	}
}

func TestJoinRefusesARepeatedKey(t *testing.T) {
	r := row{day: month(9), service: "Storage", subscription: "a", money: "USD", amount: "1"}
	if _, err := join([]row{r, r}, nil); !errors.Is(err, errNotQuery) {
		t.Errorf("got %v", err)
	}
}

func TestSetup(t *testing.T) {
	got := New(slog.Default()).Setup(json.RawMessage(`{}`), now)
	want := []connectors.SetupStep{
		{Text: "Find the ID of your billing account with this command:", Copy: "az billing account list --output table"},
		{Text: "For a Microsoft Customer Agreement, also find the ID of the billing profile with this command:",
			Copy: "az billing profile list --account-name ACCOUNT --output table"},
		{Text: "Give your account a reader role on the billing scope. For a Microsoft Customer Agreement, use Billing profile reader on the billing profile. For an Enterprise Agreement, use Enterprise Administrator (read only)."},
		{Text: "Sign in on this computer with this command:", Copy: "az login"},
		{Text: "Test the connection."},
	}
	if !slices.Equal(got.Steps, want) || len(got.Files) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestTestFailsForAnExportOfAnotherBillingAccount(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	connected := connectors.TestLine{State: connectors.TestPassed, Text: "Connected to Cost Management for the billing profile AB12-CD34-EF5-GH6."}
	for _, tc := range []struct {
		name  string
		other connectors.Other
		want  []connectors.TestLine
	}{
		{"same account", connectors.Other{Connector: billing.AzureExport, Name: "Azure billing", Accounts: []string{"AB12-CD34-EF5-GH6"}}, []connectors.TestLine{connected}},
		{"export with no data", connectors.Other{Connector: billing.AzureExport, Name: "Azure billing"}, []connectors.TestLine{connected}},
		{"AWS export", connectors.Other{Connector: billing.AWSExport, Name: "AWS billing", Accounts: []string{"111122223333"}}, []connectors.TestLine{connected}},
		{"other account", connectors.Other{Connector: billing.AzureExport, Name: "Azure billing", Accounts: []string{"1234567"}}, []connectors.TestLine{connected, {
			State: connectors.TestFailed, Text: "The export Azure billing has the billing account 1234567, and this quick start has AB12-CD34-EF5-GH6.",
			Fix: "Use the scope of the export: the billing profile for an MCA, the enrollment for an EA.", Field: "scope",
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := connection(t, fakes.AzureMCAScope, 3)
			conn.Others = func(context.Context) ([]connectors.Other, error) { return []connectors.Other{tc.other}, nil }
			res, err := c.Test(context.Background(), conn)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(res.Lines, tc.want) {
				t.Fatalf("got %+v", res.Lines)
			}
		})
	}
}

func TestFailedFetchDeletesTheEarlierMonths(t *testing.T) {
	fake := fakes.NewCostManagement(t)
	c, _, _ := newConnector(t, fake)
	fake.FailMonth("2026-10", http.StatusForbidden)
	dir := t.TempDir()
	_, err := c.Fetch(context.Background(), connection(t, fakes.AzureMCAScope, 3), connectors.FetchRequest{To: now, Dir: dir})
	wantError(t, err, "Azure refused the cost query (403).", "Give your account a reader role on this billing scope. Select Show the policy, then give the role of your agreement.")
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files stay: %v", entries)
	}
}
