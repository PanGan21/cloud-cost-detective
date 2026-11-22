package reports

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/sample"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

type workspace struct {
	store    *storage.Store
	ingest   *ingest.Ingester
	engine   *analytics.Engine
	findings *findings.Service
	reports  *Service
}

func newWorkspace(t *testing.T) workspace {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	engine := analytics.New(store.DB())
	f := findings.New(store, engine, rules.All(), "test")
	return workspace{store: store, ingest: ingest.New(store), engine: engine, findings: f, reports: New(store, engine, f, nil)}
}

type noReporter struct{}

func (noReporter) Progress(int, string) {}
func (noReporter) SetImport(string)     {}

// sampleWorkspace imports the sample data and runs the analysis.
func sampleWorkspace(t *testing.T) workspace {
	t.Helper()
	w := newWorkspace(t)
	if err := sample.Import(context.Background(), w.ingest, w.store, noReporter{}); err != nil {
		t.Fatal(err)
	}
	w.analyze(t)
	return w
}

func (w workspace) analyze(t *testing.T) {
	t.Helper()
	if _, err := w.findings.Analyze(context.Background(), "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
}

// importCSV imports a CSV file with the proposed mapping and returns the import ID.
func (w workspace) importCSV(t *testing.T, name, text string) string {
	t.Helper()
	ctx := context.Background()
	got, err := w.ingest.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	m := *got.Import.Mapping
	m.SourceTimeZone = "UTC"
	if _, err := w.ingest.SetMapping(ctx, got.Import.ID, m, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := w.ingest.Validate(ctx, got.Import.ID, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if err := w.ingest.Commit(ctx, got.Import.ID, "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	return got.Import.ID
}

func (w workspace) download(t *testing.T, id string) File {
	t.Helper()
	f, err := w.reports.Download(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (w workspace) create(t *testing.T, o Options) storage.Report {
	t.Helper()
	r, err := w.reports.Create(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func snapshotOf(t *testing.T, r storage.Report) Snapshot {
	t.Helper()
	var s Snapshot
	if err := json.Unmarshal(r.Snapshot, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSnapshotOfTheSample(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	r := w.create(t, Options{})
	s := snapshotOf(t, r)

	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	august := domain.Period{From: domain.MustDate("2026-08-01"), To: domain.MustDate("2026-08-31")}
	if s.Period != september || s.ComparePeriod != august || s.ReferenceDate.String() != "2026-10-08" ||
		s.Measure != domain.MeasureEffective || !slices.Equal(s.Statuses, DefaultStatuses()) || s.Redacted {
		t.Fatalf("got header %+v", s)
	}
	if s.Title != "Cost report, September 2026" || FileName(r.Period, r.Format, false) != "report-2026-09.html" || FileName(r.Period, r.Format, true) != "report-2026-09-ids-hidden.html" || r.Format != domain.ReportHTML {
		t.Fatalf("got title %q and file %q", s.Title, FileName(r.Period, r.Format, false))
	}
	if len(s.Coverage.Accounts) != 3 || s.Coverage.Period.DayCount != 30 || s.Coverage.Period.DaysWithData != 30 {
		t.Fatalf("got coverage %+v", s.Coverage)
	}

	sum, err := w.engine.Summary(ctx, analytics.SummaryRequest{Period: september})
	if err != nil {
		t.Fatal(err)
	}
	// The main currency comes first, as on the Overview. The allocated cost of the Kubernetes sample has its own group.
	if len(s.Spend) != 3 || s.Spend[0].Currency != "USD" || s.Spend[len(s.Spend)-1].Currency != "EUR" {
		t.Fatalf("got spend %+v", s.Spend)
	}
	for _, g := range sum.Groups {
		i := slices.IndexFunc(s.Spend, func(sg SpendGroup) bool { return sg.CostGroup == g.CostGroup })
		if s.Spend[i].Net != g.Net || s.Spend[i].Compare.B != g.Net || s.Spend[i].Gross != g.Gross {
			t.Errorf("spend %s: got %+v, want net %s", g.Currency, s.Spend[i], g.Net)
		}
	}
	for _, g := range s.Daily {
		if len(g.Series) != 1 || len(g.Series[0].Points) != 30 {
			t.Errorf("daily %s: got %+v", g.Currency, g.Series)
		}
	}
	for _, g := range s.Changes {
		total := g.TotalA
		for _, c := range g.Contributors {
			if total, err = total.Add(c.Change); err != nil {
				t.Fatal(err)
			}
		}
		if g.Rest != nil {
			total, _ = total.Add(g.Rest.Change)
		}
		if total.Amount.CmpTo(g.TotalB.Amount) != 0 {
			t.Errorf("changes %s do not add up: %s, want %s", g.Currency, total, g.TotalB)
		}
	}
	vector := slices.IndexFunc(s.Changes[0].Contributors, func(c analytics.Contributor) bool { return c.Key.Value == "Vector DB" })
	if s.Changes[0].Currency != "USD" || vector < 0 || s.Changes[0].Contributors[vector].Status != analytics.ContributorNew {
		t.Fatalf("got USD changes %+v", s.Changes[0].Contributors)
	}

	list, err := w.findings.List(ctx, findings.Filter{Tab: domain.TabOpen})
	if err != nil {
		t.Fatal(err)
	}
	// The spike of Aug 26 is outside September, so the report omits it and keeps the order of the Findings screen.
	var want []storage.Finding
	for _, f := range list.Findings {
		if !strings.Contains(f.Title, "spiked on Aug 26") {
			want = append(want, f)
		}
	}
	if len(s.Findings) != len(want) || len(s.Findings) == 0 || s.FindingsOutside != 1 {
		t.Fatalf("got %d findings and %d outside, want %d of the Findings screen and 1 outside", len(s.Findings), s.FindingsOutside, len(want))
	}
	for i, f := range s.Findings {
		if f.Rank != i+1 || f.Key != want[i].Key || len(f.Evidence) == 0 || f.RuleName == "" || f.NextSteps.Investigate == nil {
			t.Errorf("finding %d: got %+v, want key %s", i, f, want[i].Key)
		}
	}
	if m := viewOf(s, false).Method; m[len(m)-1] != "The report does not include 1 finding with the selected statuses, because its days are outside the period." {
		t.Errorf("got method %q", m[len(m)-1])
	}
	if !slices.ContainsFunc(s.RulesNotRun, func(n RuleNote) bool {
		return n.RuleID == "anomaly.off_schedule" && n.Status == domain.RuleMissingData && n.Reason != ""
	}) {
		t.Errorf("got rules not run %+v", s.RulesNotRun)
	}
	if s.AnalysisRun == nil || len(s.Method) == 0 {
		t.Errorf("got run %+v and method %v", s.AnalysisRun, s.Method)
	}
	if r.FindingCount != len(s.Findings) {
		t.Errorf("got finding count %d, want %d", r.FindingCount, len(s.Findings))
	}
}

func TestReportsOfEachFormat(t *testing.T) {
	w := sampleWorkspace(t)
	want := map[domain.ReportFormat]string{
		domain.ReportHTML:     "<h2>Top changes by service</h2>",
		domain.ReportMarkdown: "## Top changes by service",
		domain.ReportCSV:      "rank,title,rule,status",
		domain.ReportJSON:     `"changes_by": "service"`,
	}
	for format, text := range want {
		r := w.create(t, Options{Format: format, Statuses: []domain.ReviewStatus{domain.ReviewOpen}})
		f := w.download(t, r.ID)
		if f.Name != "report-2026-09."+string(format) || !strings.Contains(string(f.Body), text) || !strings.Contains(string(f.Body), "Vector DB") {
			t.Errorf("%s: got %s with %d bytes", format, f.Name, len(f.Body))
		}
	}
	html := string(w.download(t, w.create(t, Options{}).ID).Body)
	for _, text := range []string{"Content-Security-Policy", "@media print", "You spent", "4,", "<svg", "class=\"mark\">E1<"} {
		if !strings.Contains(html, text) {
			t.Errorf("the HTML report has no %q", text)
		}
	}
	if strings.Contains(strings.ToLower(html), "<script") || strings.Contains(html, "href=") || strings.Contains(html, "src=") {
		t.Error("the HTML report has a script, a link, or a source")
	}
}

func TestDefaultPeriods(t *testing.T) {
	cases := []struct{ ref, period, compare string }{
		{"2026-10-08", "2026-09-01..2026-09-30", "2026-08-01..2026-08-31"},
		{"2026-09-30", "2026-09-01..2026-09-30", "2026-08-01..2026-08-31"},
		{"2026-03-01", "2026-02-01..2026-02-28", "2026-01-01..2026-01-31"},
	}
	for _, c := range cases {
		p := LastFullMonth(domain.MustDate(c.ref))
		got := p.From.String() + ".." + p.To.String()
		b := PeriodBefore(p)
		if got != c.period || b.From.String()+".."+b.To.String() != c.compare {
			t.Errorf("reference date %s: got %s and %s..%s", c.ref, got, b.From, b.To)
		}
	}
	q := PeriodBefore(domain.Period{From: domain.MustDate("2026-07-01"), To: domain.MustDate("2026-09-30")})
	if q.From.String() != "2026-04-01" || q.To.String() != "2026-06-30" {
		t.Errorf("a quarter: got %s..%s, want the quarter before", q.From, q.To)
	}
	y := PeriodBefore(domain.Period{From: domain.MustDate("2026-01-01"), To: domain.MustDate("2026-02-28")})
	if y.From.String() != "2025-11-01" || y.To.String() != "2025-12-31" {
		t.Errorf("two months across a year: got %s..%s", y.From, y.To)
	}
	b := PeriodBefore(domain.Period{From: domain.MustDate("2026-09-11"), To: domain.MustDate("2026-09-20")})
	if b.From.String() != "2026-09-01" || b.To.String() != "2026-09-10" {
		t.Errorf("got %s..%s, want the 10 days before", b.From, b.To)
	}
}

// realIDs returns the account IDs, resource IDs, and resource names of the workspace.
func realIDs(t *testing.T, w workspace) []string {
	t.Helper()
	ids, err := w.store.Identifiers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := append(append([]string{}, ids.Accounts...), ids.Resources...)
	for name := range ids.ResourceNames {
		out = append(out, name)
	}
	return out
}

func pseudonymCount(t *testing.T, w workspace) int {
	t.Helper()
	var n int
	if err := w.store.DB().QueryRow("SELECT count(*) FROM pseudonym").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRedactionLeavesNoRealIDs(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	ids := realIDs(t, w)
	if !slices.Contains(ids, "prod-main") || !slices.Contains(ids, "logs-archive") {
		t.Fatalf("got identifiers %v", ids)
	}
	all := []domain.ReviewStatus{domain.ReviewOpen, domain.ReviewAcknowledged, domain.ReviewDismissed, domain.ReviewResolved}

	if _, _, err := w.reports.Preview(ctx, Options{Redact: true, Statuses: all}); err != nil {
		t.Fatal(err)
	}
	if n := pseudonymCount(t, w); n != 0 {
		t.Fatalf("the preview stored %d pseudonyms", n)
	}

	var first string
	for _, format := range domain.ReportFormat("").Values() {
		r := w.create(t, Options{Format: format, Redact: true, Statuses: all})
		if !r.Redacted {
			t.Fatal("the report is not marked as redacted")
		}
		outputs := map[string]string{"stored snapshot": string(r.Snapshot), string(format): string(w.download(t, r.ID).Body)}
		for name, out := range outputs {
			for _, id := range ids {
				if strings.Contains(out, id) {
					t.Errorf("%s of the %s report has the real ID %q", name, format, id)
				}
			}
			if !strings.Contains(out, "account-1") && format != domain.ReportCSV {
				t.Errorf("%s of the %s report has no pseudonym", name, format)
			}
		}
		if format == domain.ReportJSON {
			first = string(w.download(t, r.ID).Body)
		}
	}
	n := pseudonymCount(t, w)
	if n == 0 {
		t.Fatal("no pseudonyms were stored")
	}
	_, preview, err := w.reports.Preview(ctx, Options{Redact: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if strings.Contains(string(preview), id) {
			t.Errorf("the preview has the real ID %q", id)
		}
	}
	again := w.create(t, Options{Format: domain.ReportJSON, Redact: true, Statuses: all})
	if pseudonymCount(t, w) != n {
		t.Error("a second report made new pseudonyms for the same IDs")
	}
	a, b := snapshotOf(t, again), Snapshot{}
	if err := json.Unmarshal([]byte(first), &b); err != nil {
		t.Fatal(err)
	}
	if a.Coverage.Accounts[0].BillingAccountID != b.Coverage.Accounts[0].BillingAccountID || a.Findings[0].Title != b.Findings[0].Title {
		t.Error("two reports give one ID different pseudonyms")
	}
	if a.Findings[0].Key != "" {
		t.Error("a redacted finding keeps its key, which is a hash of the real scope")
	}
}

func TestStoredSnapshotDoesNotChangeAfterImport(t *testing.T) {
	w := sampleWorkspace(t)
	r := w.create(t, Options{Format: domain.ReportJSON})
	before := w.download(t, r.ID).Body
	_ = w.importCSV(t, "more.csv", "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n"+
		"2026-09-10,5000,USD,Compute,Sample Cloud,prod-main\n")
	w.analyze(t)
	if after := w.download(t, r.ID).Body; !bytes.Equal(before, after) {
		t.Fatal("a later import changed the download of a stored report")
	}
	newer := snapshotOf(t, w.create(t, Options{Format: domain.ReportJSON}))
	if newer.Spend[0].Net == snapshotOf(t, r).Spend[0].Net {
		t.Fatal("a new report does not show the new import")
	}
}

func TestDeleteAndRestore(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	a, b := w.create(t, Options{}), w.create(t, Options{Format: domain.ReportCSV})
	if err := w.reports.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := w.reports.List(ctx); len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("got list %+v", list)
	}
	if _, err := w.reports.Download(ctx, a.ID); !isKind(err, domain.KindNotFound) {
		t.Fatalf("download of a deleted report: got %v", err)
	}
	if _, err := w.reports.Restore(ctx, b.ID); !isKind(err, domain.KindConflict) {
		t.Fatalf("restore of a report that is not deleted: got %v", err)
	}
	got, err := w.reports.Restore(ctx, a.ID)
	if err != nil || got.ID != a.ID || got.FindingCount != a.FindingCount {
		t.Fatalf("got %+v, %v", got, err)
	}
	// You can undo only the latest delete.
	if err := w.reports.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.reports.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.reports.Restore(ctx, a.ID); !isKind(err, domain.KindNotFound) {
		t.Fatalf("restore after a later delete: got %v", err)
	}
	if err := w.reports.Delete(ctx, "nothing"); !isKind(err, domain.KindNotFound) {
		t.Fatalf("delete of an unknown report: got %v", err)
	}
}

func isKind(err error, k domain.ErrorKind) bool {
	e, ok := domain.AsError(err)
	return ok && e.Kind == k
}

func TestOptionsAreChecked(t *testing.T) {
	w := newWorkspace(t)
	ctx := context.Background()
	if _, err := w.reports.Create(ctx, Options{}); !isKind(err, domain.KindConflict) {
		t.Fatalf("report on an empty workspace: got %v", err)
	}
	if _, err := w.reports.Create(ctx, Options{Statuses: []domain.ReviewStatus{}}); !isKind(err, domain.KindInvalid) {
		t.Fatalf("no statuses: got %v", err)
	}
	if _, err := w.reports.Create(ctx, Options{Format: "pdf"}); !isKind(err, domain.KindInvalid) {
		t.Fatalf("unknown format: got %v", err)
	}
}

func TestComparisonPeriodMustEndBeforeThePeriod(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	for _, tc := range []struct {
		compare domain.Period
		want    string
	}{
		{september, "The comparison period is the same as the report period."},
		{domain.Period{From: domain.MustDate("2026-08-20"), To: domain.MustDate("2026-09-01")}, "The comparison period overlaps the report period."},
		{domain.Period{From: domain.MustDate("2026-09-10"), To: domain.MustDate("2026-09-20")}, "The comparison period overlaps the report period."},
		{domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-08")}, "The comparison period comes after the report period."},
	} {
		_, err := w.reports.Create(ctx, Options{Period: &september, ComparePeriod: &tc.compare})
		if e, ok := domain.AsError(err); !ok || e.Kind != domain.KindInvalid || e.Detail != tc.want || e.Fix != "Choose a comparison period that ends before Sep 1, 2026." {
			t.Errorf("compare %v: got %v", tc.compare, err)
		}
		if _, _, err := w.reports.Preview(ctx, Options{Period: &september, ComparePeriod: &tc.compare}); !isKind(err, domain.KindInvalid) {
			t.Errorf("preview with compare %v: got %v", tc.compare, err)
		}
	}
	if list, _ := w.reports.List(ctx); len(list) != 0 {
		t.Fatalf("got %d stored reports, want none", len(list))
	}
}

func TestComparisonWithAnEmptyPeriodLeavesOutTheChanges(t *testing.T) {
	w := sampleWorkspace(t)
	// The sample starts on Jun 13, so May has no data.
	june := domain.Period{From: domain.MustDate("2026-06-01"), To: domain.MustDate("2026-06-30")}
	s := snapshotOf(t, w.create(t, Options{Period: &june}))
	v := viewOf(s, false)
	if len(v.Changes) != 0 || v.NoChanges != "No top changes: May 2026 has no data to compare with." {
		t.Errorf("got %d changes and %q", len(v.Changes), v.NoChanges)
	}
	if v.Focus.NoDriver != "No largest change: May 2026 has no data to compare." {
		t.Errorf("got %q", v.Focus.NoDriver)
	}
	if got := plain(v.Answers[0].Text); got != "You spent 2,623.23 USD in June 2026 (Jun 13 to 30). There is no data for May 2026. Import it to compare." {
		t.Errorf("got answer %q", got)
	}
	for _, g := range v.Spend {
		if len(g.Rows) != 1 || g.Rows[0].Compare != "No data" || g.Rows[0].Change != "–" || g.Note != "May 2026 has no data, so the report does not compare the totals." {
			t.Errorf("got spend %+v", g)
		}
	}
	if v.NoFindings != "No findings in this period." {
		t.Errorf("got %q", v.NoFindings)
	}
	html := plain(string(render1(t, s, domain.ReportHTML)))
	md := plain(string(render1(t, s, domain.ReportMarkdown)))
	if !strings.Contains(html, `data-label="Compared with">No data</td>`) || !strings.Contains(md, "| Net cost | 2,623.23 USD | No data | – |") {
		t.Error("the spend summary does not say No data for the comparison period")
	}
	for _, text := range []string{html, md} {
		if strings.Contains(text, "May 2026 0.00 USD") || !strings.Contains(text, "No top changes: May 2026 has no data to compare with.") || !strings.Contains(text, "No findings in this period.") {
			t.Errorf("the report shows a zero total, top changes, or the wrong findings note:\n%s", text)
		}
	}
}

func render1(t *testing.T, s Snapshot, f domain.ReportFormat) []byte {
	t.Helper()
	b, err := render(s, f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMissingValuesUseTheWordsOfTheUI(t *testing.T) {
	missing := analytics.DimensionKey{Kind: analytics.KeyMissing}
	for d, want := range map[domain.Dimension]string{
		domain.DimensionResource: "(no resource ID)", domain.TagDimension("team"): "(no tag)", domain.DimensionService: "(no service)",
		domain.DimensionChargeCategory: "(no value)",
	} {
		if got := KeyText(d, missing); got != want {
			t.Errorf("KeyText(%s) = %q, want %q", d, got, want)
		}
	}
	if got := KeyText(domain.DimensionService, analytics.DimensionKey{Kind: analytics.KeyValue, Value: "Compute"}); got != "Compute" {
		t.Errorf("got %q", got)
	}
}

// hostile is text from a billing file that tries to add markup, a script, or a formula.
const hostile = "<script>alert(1)</script><img src=x onerror=alert(1)>"

func TestBillingDataCannotAddMarkup(t *testing.T) {
	w := newWorkspace(t)
	var csvText strings.Builder
	csvText.WriteString("ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n")
	for d := 1; d <= 31; d++ {
		fmt.Fprintf(&csvText, "2026-08-%02d,10,USD,Compute,aws,=1+1\n", d)
	}
	for d := 1; d <= 30; d++ {
		fmt.Fprintf(&csvText, "2026-09-%02d,10,USD,Compute,aws,=1+1\n2026-09-%02d,20,USD,\"%s *b* [l](javascript:x) | ~\",aws,=1+1\n", d, d, strings.ReplaceAll(hostile, `"`, `""`))
	}
	_ = w.importCSV(t, "hostile.csv", csvText.String())
	w.analyze(t)
	html := string(w.download(t, w.create(t, Options{}).ID).Body)
	if strings.Contains(html, "<script") || strings.Contains(html, "<img") || !strings.Contains(html, "&lt;script&gt;") {
		t.Errorf("the HTML report did not escape the service name:\n%s", html)
	}
	md := string(w.download(t, w.create(t, Options{Format: domain.ReportMarkdown}).ID).Body)
	// Each copy of the service name in the file is the escaped copy.
	escaped := `\<script\>alert(1)\</script\>\<img src=x onerror=alert(1)\> \*b\* \[l\](javascript:x) \| \~`
	if n := strings.Count(md, escaped); n == 0 || strings.Count(md, "alert(1)") != 2*n {
		t.Errorf("the Markdown report did not escape the service name:\n%s", md)
	}
}

func TestRenderersEscapeEachFormat(t *testing.T) {
	impact := domain.MustMoney("-12.5000000000", "USD")
	s := Snapshot{
		Title: "Cost report, September 2026", Period: domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")},
		ComparePeriod: domain.Period{From: domain.MustDate("2026-08-01"), To: domain.MustDate("2026-08-31")},
		Coverage:      Coverage{Accounts: []Account{{Provider: "aws", BillingAccountID: "@acct"}}}, ChangesBy: domain.DimensionService,
		Findings: []Finding{{
			Rank: 1, Title: "=HYPERLINK(\"http://evil\")", RuleName: "+rule", Impact: impact, ImpactLabel: domain.ImpactOneTime,
			Priority: domain.MustDecimal("-1.5000000000"), Scope: domain.Scope{Filters: []domain.Filter{{Dimension: "service", Values: []string{hostile}}}},
			Observation:  domain.Observation{Summary: "*x* _y_ [l](javascript:alert(1)) | z\n# heading\r\n- item", Method: "\tTab"},
			WhyItMatters: "-minus, see https://evil.example or www.evil.example or x@y.example", Evidence: []domain.EvidenceItem{{ID: "E1", Label: "@label", Value: domain.ObservedValue{Text: hostile}}},
			NextSteps: domain.NextSteps{Investigate: []string{"</style><script>alert(1)</script>"}},
		}},
		RulesNotRun: []RuleNote{{Name: "`code`", Reason: "<b>bold</b> & more"}},
	}

	html, err := render(s, domain.ReportHTML)
	if err != nil {
		t.Fatal(err)
	}
	if lower := strings.ToLower(string(html)); strings.Contains(lower, "<script") || strings.Contains(lower, "<img") || strings.Contains(lower, "<b>") {
		t.Errorf("the HTML report has markup from data:\n%s", html)
	}

	md := string(renderMarkdown(s))
	for _, want := range []string{`\*x\* \_y\_ \[l\](javascript:alert(1)) \| z \# heading - item`, `\<script\>`, "\\`code\\`", `\<b\>bold\</b\> \& more`} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown report has no %q:\n%s", want, md)
		}
	}
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(line, "# heading") || strings.HasPrefix(line, "- item") {
			t.Errorf("a data string started a new Markdown line: %q", line)
		}
	}

	data, err := render(s, domain.ReportCSV)
	if err != nil {
		t.Fatal(err)
	}
	data, ok := bytes.CutPrefix(data, []byte(utf8BOM))
	if !ok {
		t.Fatal("the CSV report does not start with a byte order mark")
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	row := map[string]string{}
	for i, name := range rows[0] {
		row[name] = rows[1][i]
	}
	for _, name := range []string{"title", "rule", "why_it_matters"} {
		if !strings.HasPrefix(row[name], "'") {
			t.Errorf("CSV cell %s = %q has no guard", name, row[name])
		}
	}
	if row["impact"] != "-12.5" || row["priority"] != "-1.5" || row["rank"] != "1" {
		t.Errorf("CSV number cells changed: %v", row)
	}
	if !strings.Contains(md, `https\://evil.example`) || !strings.Contains(md, `www\.evil.example`) || !strings.Contains(md, `x\@y.example`) {
		t.Errorf("the Markdown report keeps a bare link:\n%s", md)
	}
	for _, c := range []string{"=1", "+1", "-1", "@1", "\t1", "\r1", "\n1", " =1", "  @1", "\n -1"} {
		if cell(c) != "'"+c {
			t.Errorf("cell(%q) = %q", c, cell(c))
		}
	}
	if cell("1-2") != "1-2" || cell("") != "" {
		t.Error("cell changed a safe value")
	}
}

// No report format writes a control character or a change of the text direction from the data (section 10.1, item 7).
func TestReportsHaveNoControlCharacters(t *testing.T) {
	bad := "\x1b[2J\x1b]0;pwn\x07\u202eEC2\u200b"
	snap := func() Snapshot {
		return Snapshot{
			Title: "Cost report", Period: domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")},
			ComparePeriod: domain.Period{From: domain.MustDate("2026-08-01"), To: domain.MustDate("2026-08-31")},
			ChangesBy:     domain.DimensionService,
			Findings: []Finding{{
				Rank: 1, Title: "Title " + bad, RuleName: "Rule " + bad, Impact: domain.Money{Amount: domain.MustDecimal("1"), Currency: "USD"},
				ImpactLabel: domain.ImpactOneTime, Scope: domain.Scope{Filters: []domain.Filter{{Dimension: "service", Values: []string{bad}}}},
				Observation: domain.Observation{Summary: "Saw " + bad}, Evidence: []domain.EvidenceItem{{ID: "E1", Label: bad, Value: domain.ObservedValue{Text: bad}}},
				NextSteps: domain.NextSteps{Investigate: []string{bad}},
			}},
			RulesNotRun: []RuleNote{{Name: bad, Reason: bad}},
		}
	}
	for _, f := range []domain.ReportFormat{domain.ReportHTML, domain.ReportMarkdown, domain.ReportCSV, domain.ReportJSON} {
		out := strings.TrimPrefix(string(render1(t, snap(), f)), utf8BOM)
		for _, c := range []string{"\x1b", "\x07", "\u202e", "\u200b", `\u001b`, `\u0007`, `\u202e`} {
			if strings.Contains(out, c) {
				t.Errorf("%s report has %q", f, c)
			}
		}
		if !strings.Contains(out, "EC2") {
			t.Errorf("%s report lost the text", f)
		}
	}
}

func TestNumberText(t *testing.T) {
	cases := []struct{ got, want string }{
		{moneyText(domain.MustMoney("4812.405", "USD")), "4,812.40 USD"},
		{moneyText(domain.MustMoney("-1234567.5", "JPY")), "−1,234,568 JPY"},
		{changeText(domain.MustMoney("412.2", "BHD")), "+412.200 BHD"},
		{kindText(moneyText(domain.MustMoney("310", "USD")), domain.CostKindEstimated), "≈ 310.00 USD est."},
		{percentText(ratio("0.2649")), "+26.5 %"},
		{percentText(ratio("-0.05")), "−5.0 %"},
		{percentText(nil), "–"},
		{valueText(domain.ObservedValue{Number: ratio("12.5000000000"), Unit: "times"}), "12.5 times"},
		{valueText(domain.ObservedValue{Number: ratio("1200.0000000000"), Unit: "GB"}), "1,200 GB"},
		{valueText(domain.ObservedValue{Number: ratio("0.23"), Unit: "USD per hour"}), "0.2300 USD per hour"},
		{savings.Plain(domain.MustDecimal("77.2740000000")), "77.274"},
		{savings.Plain(domain.MustDecimal("100.0000000000")), "100"},
	}
	if moneyText(domain.MustMoney("1", "USD")) != "1.00\u00a0USD" || percentText(ratio("0.5")) != "+50.0\u00a0%" {
		t.Error("an amount and its unit can wrap apart")
	}
	for _, c := range cases {
		if plain(c.got) != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

func ratio(s string) *domain.Decimal {
	d := domain.MustDecimal(s)
	return &d
}

// A reviewed finding stays after the deletion of its import, with the IDs of
// the deleted data. The IDs are in mixed case, so that a rule text that
// changed their case would show in the check, which ignores case.
func TestRedactionOfAFindingOfADeletedImport(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	var text strings.Builder
	text.WriteString("ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId\n")
	for d := domain.MustDate("2026-07-01"); d.Compare(domain.MustDate("2026-10-10")) <= 0; d = d.AddDays(1) {
		fmt.Fprintf(&text, "%s,10,USD,Compute,Sample Cloud,SecretAcct77,Secret-VM-1\n", d)
		if d.Compare(domain.MustDate("2026-09-01")) >= 0 {
			fmt.Fprintf(&text, "%s,40,USD,Vector DB,Sample Cloud,SecretAcct77,Secret-Vec-9\n", d)
		}
	}
	id := w.importCSV(t, "secret.csv", text.String())
	w.analyze(t)
	list, err := w.findings.List(ctx, findings.Filter{Tab: domain.TabOpen})
	if err != nil {
		t.Fatal(err)
	}
	reviewed := 0
	for _, f := range list.Findings {
		if strings.Contains(f.Title, "SecretAcct77") {
			if _, err := w.findings.Review(ctx, f.Key, findings.ReviewRequest{Action: domain.ActionAcknowledge}); err != nil {
				t.Fatal(err)
			}
			reviewed++
		}
	}
	if reviewed == 0 {
		t.Fatal("the secret account has no finding")
	}
	if _, err := w.ingest.Delete(ctx, id, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	w.analyze(t)

	r := w.create(t, Options{Format: domain.ReportJSON, Redact: true, Statuses: []domain.ReviewStatus{domain.ReviewAcknowledged}})
	if snap := snapshotOf(t, r); len(snap.Findings) != reviewed {
		t.Fatalf("got %d acknowledged findings, want %d", len(snap.Findings), reviewed)
	}
	for _, format := range domain.ReportFormat("").Values() {
		out := strings.ToLower(string(w.download(t, w.create(t, Options{Format: format, Redact: true}).ID).Body) + string(r.Snapshot))
		for _, real := range []string{"secretacct77", "secret-vm-1", "secret-vec-9"} {
			if strings.Contains(out, real) {
				t.Errorf("the redacted %s report has the ID %s of a deleted import", format, real)
			}
		}
	}
}

func TestCSPAllowsExactlyTheStyleOfTheReport(t *testing.T) {
	html, err := renderHTML(Snapshot{}, false)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)<style>(.*)</style>`).FindSubmatch(html)
	if m == nil {
		t.Fatal("the report has no style element")
	}
	sum := sha256.Sum256(m[1])
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	// The template escapes the attribute, for example "+" as "&#43;", and the browser reads the original text.
	if !strings.Contains(stdhtml.UnescapeString(string(html)), "style-src "+hash) {
		t.Fatalf("the Content-Security-Policy does not allow the style element, want %s", hash)
	}
}

func TestNegativeNetCost(t *testing.T) {
	gbp := func(s string) domain.Money { return domain.MustMoney(s, "GBP") }
	point := func(day, amount string) analytics.TrendPoint {
		d := domain.MustDate(day)
		return analytics.TrendPoint{Start: d, End: d, DayCount: 1, Amount: gbp(amount)}
	}
	cov := Coverage{FirstDate: domain.MustDate("2026-09-01"), DataEndDate: domain.MustDate("2026-09-30")}
	v := dailyViewOf(analytics.TrendGroup{
		CostGroup: analytics.CostGroup{Currency: "GBP", CostKind: domain.CostKindActual},
		Series:    []analytics.TrendSeries{{Points: []analytics.TrendPoint{point("2026-09-01", "10"), point("2026-09-02", "-30")}}},
	}, cov)
	if v.ZeroY != "33.00" || v.Bars[1].Y != "33.00" || v.Bars[1].H != "99.00" {
		t.Errorf("got zero line %s and bar %+v, want the negative bar below the zero line", v.ZeroY, v.Bars[1])
	}
	if plain(v.Extremes) != "Highest day: 10.00 GBP. Lowest day: −30.00 GBP, below the zero line." {
		t.Errorf("got caption %q", v.Extremes)
	}
	est := dailyViewOf(analytics.TrendGroup{
		CostGroup: analytics.CostGroup{Currency: "GBP", CostKind: domain.CostKindEstimated},
		Series:    []analytics.TrendSeries{{Points: []analytics.TrendPoint{point("2026-09-01", "10")}}},
	}, cov)
	if plain(est.Extremes) != "Highest day: ≈ 10.00 GBP est." || est.ZeroY != "131.50" {
		t.Errorf("got caption %q and zero line %s", est.Extremes, est.ZeroY)
	}

	month := analytics.PeriodStatus{DayCount: 30, DaysWithData: 30}
	s := Snapshot{
		Period:        domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")},
		ComparePeriod: domain.Period{From: domain.MustDate("2026-06-01"), To: domain.MustDate("2026-06-30")},
		Coverage:      Coverage{FirstDate: domain.MustDate("2026-06-01"), DataEndDate: domain.MustDate("2026-09-30"), Period: month, ComparePeriod: month},
	}
	g := SpendGroup{
		CostGroup: analytics.CostGroup{Currency: "GBP", CostKind: domain.CostKindActual}, Net: gbp("-50"),
		Compare: analytics.CompareValues{A: gbp("-26"), B: gbp("-50"), Change: gbp("-24"), RelativeChange: ratio("0.923")},
	}
	if got := plain(answerOf(s, g, nil).Text); got != "You spent −50.00 GBP in September 2026. That is 24.00 GBP less than June 2026." {
		t.Errorf("got %q", got)
	}
	if row := spendViewOf(s, g).Rows[0]; row.Percent != "" {
		t.Errorf("got net change percent %q, want no percent of a negative amount", row.Percent)
	}
	g.Compare.A, g.Compare.Change = gbp("40"), gbp("-90")
	if got := plain(answerOf(s, g, nil).Text); !strings.HasSuffix(got, "(+92.3 %).") {
		t.Errorf("a positive earlier amount keeps its percent: got %q", got)
	}
}

// plain changes the no-break spaces of the report texts into spaces, so that the tests read easily.
func plain(s string) string { return strings.ReplaceAll(s, nbsp, " ") }

func TestReportReadsLikeTheOverview(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	list, err := w.findings.List(ctx, findings.Filter{Tab: domain.TabOpen})
	if err != nil {
		t.Fatal(err)
	}
	vector := slices.IndexFunc(list.Findings, func(f storage.Finding) bool { return strings.Contains(f.Title, "Vector DB") })
	if vector < 0 {
		t.Fatal("the sample has no Vector DB finding")
	}
	if _, err := w.findings.Review(ctx, list.Findings[vector].Key, findings.ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected}); err != nil {
		t.Fatal(err)
	}
	all := []domain.ReviewStatus{domain.ReviewOpen, domain.ReviewDismissed}
	s := snapshotOf(t, w.create(t, Options{Statuses: all}))
	v := viewOf(s, false)

	if got := plain(v.Answers[0].Text); got != "You spent 4,607.45 USD in September 2026. That is about the same as August 2026 in total, but 3.80 USD more each day (+2.5 %)." {
		t.Errorf("got USD answer %q", got)
	}
	// The EUR answer has the Overview words: the daily clause with the 2 % limit and the share of the change.
	if got := plain(v.Answers[len(v.Answers)-1].Text); got != "You spent 370.57 EUR in September 2026. That is 10.58 EUR less than August 2026 (−2.8 %), but about the same each day. Three changes explain 94.7 % of the decrease." {
		t.Errorf("got EUR answer %q", got)
	}
	if got := plain(v.Focus.Drivers[0]); got != "The largest change in USD: Vector DB is new and adds 100.80 USD." {
		t.Errorf("got driver %q", got)
	}
	if len(v.Focus.Findings) != min(len(s.Findings), focusCount) || v.Focus.Findings[0].Rank != 1 {
		t.Errorf("got focus %+v", v.Focus.Findings)
	}

	usd := v.Changes[0]
	first, last := usd.Rows[0], usd.Rows[len(usd.Rows)-1]
	if first.Before == "" || first.After != "" || last.Before != "" || last.After == "" {
		t.Errorf("the totals are in the wrong columns: first %+v, last %+v", first, last)
	}
	if usd.Rows[1].Label != "New: Vector DB" || !strings.HasSuffix(usd.Rows[len(usd.Rows)-2].Label, "other services") {
		t.Errorf("got labels %q and %q", usd.Rows[1].Label, usd.Rows[len(usd.Rows)-2].Label)
	}
	for _, r := range usd.Rows {
		if strings.Contains(r.Change, "less") || strings.Contains(r.Change, "more") {
			t.Errorf("the change %q has a sign and a word", r.Change)
		}
	}
	if !usd.Zoomed || usd.Steps[0].Class != "total" || usd.Steps[1].Class != "up" || usd.Steps[0].Out == "" || usd.Steps[len(usd.Steps)-1].In == "" {
		t.Errorf("got waterfall %+v", usd.Steps)
	}

	for _, f := range v.Findings {
		meta := map[string]string{}
		for _, m := range f.Meta {
			meta[m.Label] = plain(m.Value)
		}
		switch {
		case strings.Contains(f.Title, "Vector DB"):
			if !strings.HasPrefix(meta["Review"], "Dismissed on ") || !strings.HasSuffix(meta["Review"], ", expected cost") {
				t.Errorf("got review %q", meta["Review"])
			}
		case strings.Contains(f.Title, "spiked on Aug 26"):
			t.Error("the September report shows the spike of Aug 26")
		case strings.Contains(f.Title, "grew"):
			if !strings.HasPrefix(meta["First found"], "By the analysis on ") {
				t.Errorf("a continuous finding has no first found date, or repeats its label: %v", meta)
			}
		}
		if meta["Key"] != "" {
			t.Error("the finding meta shows the key, which belongs in the appendix")
		}
	}
	if len(v.Keys) != len(s.Findings) {
		t.Errorf("got %d keys in the appendix", len(v.Keys))
	}

	august := domain.Period{From: domain.MustDate("2026-08-01"), To: domain.MustDate("2026-08-31")}
	aug := snapshotOf(t, w.create(t, Options{Period: &august, Statuses: all}))
	for _, f := range viewOf(aug, false).Findings {
		if !strings.Contains(f.Title, "spiked on Aug 26") {
			continue
		}
		if f.Meta[0] != (fact{"Where", "Account prod-main · Data Transfer"}) || f.Meta[1] != (fact{"Days", "Aug 26, 2026"}) {
			t.Errorf("got meta %v", f.Meta)
		}
	}
	data, err := render(aug, domain.ReportCSV)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte(utf8BOM)))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := func(name string) int { return slices.Index(rows[0], name) }
	spike := slices.IndexFunc(rows, func(r []string) bool { return strings.Contains(r[1], "spiked") })
	if !strings.Contains(rows[spike][col("evidence")], "10.85 USD → 88.13 USD") || rows[spike][col("period_from")] != "2026-08-01" ||
		rows[spike][col("investigate_steps")] == "" || rows[spike][col("change_steps")] == "" {
		t.Errorf("got CSV row %v", rows[spike])
	}
}

func TestPartialPeriodComparesDaysWithData(t *testing.T) {
	w := sampleWorkspace(t)
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	s := snapshotOf(t, w.create(t, Options{Period: &october}))
	v := viewOf(s, false)
	for _, a := range v.Answers {
		// The answer of the allocated cost names the period first, because allocated cost is no more spending.
		if !strings.Contains(a.Text, " in October 2026 so far (Oct 1 to 10)") || !strings.Contains(a.Text, ". On the days with data, that is ") ||
			!strings.Contains(a.Text, " each day ") {
			t.Errorf("the answer compares totals of 10 and 30 days: %q", plain(a.Text))
		}
	}
	if got := strings.Join(v.AnswerNotes, " "); !strings.Contains(got, "This month is not complete. It has 10 of 31 days.") {
		t.Errorf("got notes %q", got)
	}
	for _, g := range v.Spend {
		if g.Rows[0].Change != "–" || g.Rows[0].Percent != "" || g.Rows[1].Label != "Each day with data" {
			t.Errorf("the spend table compares totals of a partial period: %+v", g.Rows)
		}
	}
	// The changes compare the same 8 settled days of both months, so the drivers compare and name those days.
	if len(v.Focus.Drivers) == 0 || v.Focus.NoDriver != "" {
		t.Errorf("got drivers %v and %q", v.Focus.Drivers, v.Focus.NoDriver)
	}
	for _, d := range v.Focus.Drivers {
		if text := plain(d); strings.Contains(text, "September 2026") || !strings.Contains(text, "Oct 1 to Oct 8, 2026") {
			t.Errorf("the driver does not name the days of its amounts: %q", text)
		}
	}
	for _, f := range v.Focus.Findings {
		if f.Share != "" {
			t.Errorf("a monthly impact is compared with the total of 10 days: %q", f.Share)
		}
	}
	// The changes compare the settled days of October with the same days of September, as the Overview does.
	for _, c := range v.Changes {
		if c.Note != "October 2026 is not complete, so the changes compare its first 8 days with the same days of September 2026." {
			t.Errorf("got note %q", c.Note)
		}
		if c.Rows[0].Label != "Sep 1 to Sep 8, 2026" || c.Rows[len(c.Rows)-1].Label != "Oct 1 to Oct 8, 2026" {
			t.Errorf("got rows %+v", c.Rows)
		}
	}
	if v.Spend[0].Note != "October 2026 has days with no data, so the totals do not compare. The table compares the cost of each day with data." {
		t.Errorf("got %q", v.Spend[0].Note)
	}
	if plain(v.Subtitle) != "Compared with September 2026. Data: Oct 1 to Oct 10, 2026, 3 accounts." {
		t.Errorf("got subtitle %q", plain(v.Subtitle))
	}
	for _, d := range v.Daily {
		if len(d.Bars) != 10 || len(d.Rows) != 10 {
			t.Errorf("got %d bars and %d rows, want a bar and a row for each of the 10 days with data", len(d.Bars), len(d.Rows))
		}
	}
	if v.DataEnd != "Data ends Oct 10, 2026." {
		t.Errorf("got %q", v.DataEnd)
	}
	md := plain(string(renderMarkdown(s)))
	for _, want := range []string{"The amounts are totals. October 2026 is not complete, so the changes compare its first 8 days with the same days of September 2026.", "| Oct 10, 2026 | 68.22 USD provisional |\n\n", "## Daily cost\n\nData ends Oct 10, 2026.\n", "\n\nThe last 2 days can still change. The daily averages do not include them.\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown report has no %q", want)
		}
	}
}

func TestPeriodWithNoDataIsNotStored(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	january := domain.Period{From: domain.MustDate("2025-01-01"), To: domain.MustDate("2025-01-31")}
	_, err := w.reports.Create(ctx, Options{Period: &january})
	if e, ok := domain.AsError(err); !ok || e.Kind != domain.KindConflict || e.Detail != "No cost data in January 2025." ||
		e.Fix != "The data covers Jun 13 to Oct 10, 2026. Choose a period in that range." {
		t.Fatalf("got %v: %q", err, e.Fix)
	}
	if _, err := w.reports.Create(ctx, Options{Period: &january, Redact: true}); !isKind(err, domain.KindConflict) {
		t.Fatalf("a redacted report of a period with no data: got %v", err)
	}
	if list, err := w.reports.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("got %d stored reports, %v", len(list), err)
	}
	if n := pseudonymCount(t, w); n != 0 {
		t.Fatalf("a refused export stored %d stand-in names", n)
	}
	// June starts on Jun 13, and May has no data.
	june := domain.Period{From: domain.MustDate("2026-06-01"), To: domain.MustDate("2026-06-30")}
	v := viewOf(snapshotOf(t, w.create(t, Options{Period: &june})), false)
	if got := plain(v.Subtitle); got != "Compared with May 2026, which has no data. Data: Jun 13 to Jun 30, 2026, 3 accounts." {
		t.Errorf("got subtitle %q", got)
	}
	if got := plain(v.Answers[0].Text); !strings.Contains(got, " in June 2026 (Jun 13 to 30). There is no data for May 2026.") {
		t.Errorf("got answer %q", got)
	}
	// The preview still shows the choices, and says that the period has no data.
	_, html, err := w.reports.Preview(ctx, Options{Period: &january})
	if err != nil || !strings.Contains(string(html), "No data in January 2025.") {
		t.Fatalf("got %v:\n%s", err, html)
	}
}

func TestExportTimeUsesTheReportingTimeZone(t *testing.T) {
	w := sampleWorkspace(t)
	s := snapshotOf(t, w.create(t, Options{TimeZone: "Europe/Berlin"}))
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]string{}
	for _, f := range viewOf(s, false).Facts {
		facts[f.Label] = f.Value
	}
	if want := s.CreatedAt.In(berlin).Format("Jan 2, 2006, 15:04") + " Europe/Berlin"; facts["Exported"] != want {
		t.Errorf("got export time %q, want %q", facts["Exported"], want)
	}
	if !strings.HasSuffix(facts["Findings from"], " Europe/Berlin") {
		t.Errorf("got %q", facts["Findings from"])
	}
	if _, err := w.reports.Create(context.Background(), Options{TimeZone: "Mars/Base"}); !isKind(err, domain.KindInvalid) {
		t.Errorf("an unknown time zone: got %v", err)
	}
}

func TestReportTextsReadWell(t *testing.T) {
	if got := scopeText(domain.Scope{Filters: []domain.Filter{
		{Dimension: domain.DimensionBillingAccount, Values: []string{"account-2"}},
		{Dimension: domain.DimensionResource, Values: []string{"resource-7"}},
		{Dimension: domain.DimensionService, Values: []string{"Compute"}},
	}}); got != "account-2 · resource-7 · Compute" {
		t.Errorf("a stand-in name repeats its label: %q", got)
	}
	if got := scopeText(domain.Scope{Filters: []domain.Filter{{Dimension: domain.DimensionBillingAccount, Values: []string{"prod-main"}}}}); got != "Account prod-main" {
		t.Errorf("got %q", got)
	}

	w := sampleWorkspace(t)
	s := snapshotOf(t, w.create(t, Options{Redact: true}))
	html, err := render(s, domain.ReportHTML)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<th scope="col"><span class="visually-hidden">Amount</span></th>`, "resource names with stand-in names, such as account-1."} {
		if !strings.Contains(string(html), want) {
			t.Errorf("the HTML report has no %q", want)
		}
	}
	md := plain(string(renderMarkdown(s)))
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`\| Net cost \| [\d,.]+ USD \| [\d,.]+ USD \| [+−]?[\d,.]+ USD \([+−][\d.]+ %\) \|`),
		regexp.MustCompile(`, a month if it continues \([\d.]+ % of the September 2026 total\) \|`),
		regexp.MustCompile(`\*\*Investigate( \(generic steps\))?\*\*`),
	} {
		if !want.MatchString(md) {
			t.Errorf("the Markdown report does not match %s:\n%s", want, md)
		}
	}
	if strings.Contains(md, "pseudonym") || strings.Contains(md, "Account account-") {
		t.Error("the Markdown report uses the word pseudonym or repeats a label")
	}
}

func TestContinuousFindingOnlyInPeriodsOfItsDetectionSpan(t *testing.T) {
	w := sampleWorkspace(t)
	growth := func(s Snapshot) bool {
		return slices.ContainsFunc(s.Findings, func(f Finding) bool { return f.RuleID == "anomaly.sustained_growth" })
	}
	// The run that found the growth has the reference date Oct 8 and a lookback of 90 days, so its span starts on Jul 11.
	june := domain.Period{From: domain.MustDate("2026-06-01"), To: domain.MustDate("2026-06-30")}
	s := snapshotOf(t, w.create(t, Options{Period: &june}))
	if growth(s) || s.FindingsOutside == 0 {
		t.Errorf("the June report shows the growth found on later data: %d findings, %d outside", len(s.Findings), s.FindingsOutside)
	}
	july := domain.Period{From: domain.MustDate("2026-07-01"), To: domain.MustDate("2026-07-31")}
	if s := snapshotOf(t, w.create(t, Options{Period: &july})); !growth(s) {
		t.Error("the July report does not show the growth of its detection span")
	}
}

// answerCases are the cases of the answer sentence that the Overview test also reads, so both say the same words.
type answerCases struct {
	Cases []struct {
		Name         string              `json:"name"`
		Currency     string              `json:"currency"`
		DayCountA    int                 `json:"day_count_a"`
		DayCountB    int                 `json:"day_count_b"`
		Total        map[string]string   `json:"total"`
		Contributors []map[string]string `json:"contributors"`
		Sentence     string              `json:"sentence"`
	} `json:"cases"`
}

func TestAnswerSharesItsCasesWithTheOverview(t *testing.T) {
	data, err := os.ReadFile("../../web/src/screens/overview/answerCases.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared answerCases
	if err := json.Unmarshal(data, &shared); err != nil {
		t.Fatal(err)
	}
	for _, c := range shared.Cases {
		money := func(field string) domain.Money { return domain.MustMoney(c.Total[field], c.Currency) }
		ratio := func(field string) *domain.Decimal { d := domain.MustDecimal(c.Total[field]); return &d }
		compare := domain.Period{From: domain.MustDate("2026-01-01"), To: domain.MustDate("2026-01-01").AddDays(c.DayCountA - 1)}
		period := domain.Period{From: domain.MustDate("2026-03-01"), To: domain.MustDate("2026-03-01").AddDays(c.DayCountB - 1)}
		s := Snapshot{
			Period: period, ComparePeriod: compare,
			Coverage: Coverage{
				FirstDate: compare.From, DataEndDate: period.To,
				ComparePeriod: analytics.PeriodStatus{DayCount: c.DayCountA, DaysWithData: c.DayCountA},
				Period:        analytics.PeriodStatus{DayCount: c.DayCountB, DaysWithData: c.DayCountB},
			},
		}
		group := analytics.CostGroup{Currency: domain.Currency(c.Currency), CostKind: domain.CostKindActual}
		g := SpendGroup{CostGroup: group, Net: money("b"), Compare: analytics.CompareValues{
			A: money("a"), B: money("b"), Change: money("change"), RelativeChange: ratio("relative_change"),
			DailyAverageA: money("daily_average_a"), DailyAverageB: money("daily_average_b"),
			DailyAverageChange: money("daily_average_change"), DailyAverageRelativeChange: ratio("daily_average_relative_change"),
		}}
		changes := analytics.ContributorsGroup{CostGroup: group}
		for _, k := range c.Contributors {
			share := domain.MustDecimal(k["share_of_change"])
			changes.Contributors = append(changes.Contributors, analytics.Contributor{
				Change: domain.MustMoney(k["change"], c.Currency), ShareOfChange: &share,
			})
		}
		want := " " + strings.ReplaceAll(c.Sentence, "{previous}", PeriodText(compare))
		if got := plain(answerOf(s, g, &changes).Text); !strings.HasSuffix(got, want) {
			t.Errorf("%s: got %q, want the end %q", c.Name, got, want)
		}
	}
}

// The JSON report has the savings totals in the form of the findings list, also when it is redacted and when the
// stored snapshot is from an earlier version with no totals.
func TestJSONSavingsTotals(t *testing.T) {
	w := sampleWorkspace(t)
	type total struct {
		Currency        string       `json:"currency"`
		Low             domain.Money `json:"low"`
		High            domain.Money `json:"high"`
		FindingsCounted int          `json:"findings_counted"`
		NotEstimated    int          `json:"not_estimated"`
		Overlap         bool         `json:"overlap"`
	}
	check := func(name string, body []byte) {
		t.Helper()
		var got struct {
			SavingsTotals []total `json:"savings_totals"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.SavingsTotals) != 2 {
			t.Fatalf("%s: got %+v", name, got.SavingsTotals)
		}
		usd, eur := got.SavingsTotals[0], got.SavingsTotals[1]
		if usd.Currency != "USD" || usd.Low.Rounded().String() != "506.51" || usd.High.Rounded().String() != "1258.18" ||
			usd.High.Currency != "USD" || usd.FindingsCounted == 0 || !usd.Overlap {
			t.Errorf("%s: got USD %+v", name, usd)
		}
		if eur.Currency != "EUR" || eur.Low.Rounded().String() != "76.71" || eur.FindingsCounted != 1 || eur.Overlap {
			t.Errorf("%s: got EUR %+v", name, eur)
		}
	}
	r := w.create(t, Options{Format: domain.ReportJSON})
	check("plain", w.download(t, r.ID).Body)
	check("redacted", w.download(t, w.create(t, Options{Format: domain.ReportJSON, Redact: true}).ID).Body)
	var old map[string]any
	if err := json.Unmarshal(r.Snapshot, &old); err != nil {
		t.Fatal(err)
	}
	delete(old, "savings_totals")
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.DB().ExecContext(context.Background(), "UPDATE report SET snapshot = ? WHERE id = ?", string(data), r.ID); err != nil {
		t.Fatal(err)
	}
	check("earlier version", w.download(t, r.ID).Body)
}

// Allocated cost is a share of the actual cost: the answer does not call it spending, and each amount of its group has the mark.
func TestAllocatedCostIsNoSpending(t *testing.T) {
	w := sampleWorkspace(t)
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	md := plain(string(w.download(t, w.create(t, Options{Format: domain.ReportMarkdown, Period: &september}).ID).Body))
	for _, want := range []string{
		"Allocated cost in September 2026: 187.20 USD alloc. That is 6.24 USD alloc. less than August 2026",
		"Allocated cost is a share of the actual cost, not more spending.",
		"The largest change in USD, allocated: Kubernetes costs 6.24 USD alloc. less than in August 2026.",
		"| Kubernetes | 193.44 USD alloc. | 187.20 USD alloc. | −6.24 USD alloc. |",
		"Gross cost 187.20 USD alloc., credits 0.00 USD alloc., refunds 0.00 USD alloc.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown report has no %q", want)
		}
	}
	if strings.Contains(md, "You spent 187.20 USD alloc.") {
		t.Error("the report calls allocated cost spending")
	}
}

func TestSavingsSection(t *testing.T) {
	w := sampleWorkspace(t)
	r := w.create(t, Options{Format: domain.ReportMarkdown})
	s := snapshotOf(t, r)
	i := slices.IndexFunc(s.Findings, func(f Finding) bool { return f.RuleID == "optimize.oversized" })
	if i < 0 || s.Findings[i].Savings == nil || s.Findings[i].Savings.Expected == nil || s.Findings[i].Savings.Formula == "" {
		t.Fatalf("the report has no estimate of the oversized finding: %+v", s.Findings)
	}
	md := string(w.download(t, r.ID).Body)
	for _, want := range []string{
		"## Savings", "Estimates from the analysis on", "### USD", "### EUR",
		"Potential savings: 506.51–1,258.18 USD a month. The total counts only the open findings. Node and workload savings can overlap.",
		"Allocated cost of checkout: CPU 116.89 USD and memory 36.53 USD a month",
		"Potential savings: 76.71–153.42 EUR a month. The total counts only the open findings.", "From your bill", "Keep logs for: 90 days (default)",
		// The formula shows the volume with the decimal place of its assumption, so that the product is right.
		"avoidable_expected = (1.5625 − 1.2500) × 233.8 = 73.06 USD",
	} {
		if !strings.Contains(plain(md), want) {
			t.Errorf("the Markdown report has no %q", want)
		}
	}
	html := string(w.download(t, w.create(t, Options{Format: domain.ReportHTML}).ID).Body)
	if !strings.Contains(html, "<h2>Savings</h2>") {
		t.Error("the HTML report has no savings section")
	}
	// Only the amounts of a range use the mono type.
	if !strings.Contains(plain(html), `<span class="amount">160.72–401.81 USD</span> a month, potential.`) {
		t.Error("the range of the HTML report does not keep its words out of the amount")
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(w.download(t, w.create(t, Options{Format: domain.ReportCSV}).ID).Body), utf8BOM))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := slices.Index(rows[0], "savings_expected")
	src := slices.Index(rows[0], "price_source")
	if col < 0 || src < 0 || slices.Index(rows[0], "measured_status") != len(rows[0])-1 {
		t.Fatalf("got columns %v", rows[0])
	}
	estimated := 0
	for _, row := range rows[1:] {
		if row[col] != "" {
			estimated++
			if _, err := domain.ParseDecimal(row[col]); err != nil || (row[src] != "observed_unit_rate" && row[src] != "allocated_cost") {
				t.Errorf("got %q and %q", row[col], row[src])
			}
		}
	}
	if estimated == 0 {
		t.Error("no CSV row has savings")
	}
	// A resolved finding says when it was resolved, before its measured savings.
	f := s.Findings[i]
	f.Status = domain.ReviewResolved
	f.Savings.Measured = &Measured{Status: savings.MeasuredWaiting, ResolvedOn: domain.MustDate("2026-10-30"), After: domain.Period{To: domain.MustDate("2026-12-06")}}
	if got := savingsRowOf(f).Measured; got != "Resolved on Oct 30, 2026. Not measured yet: needs data up to Dec 6, 2026." {
		t.Errorf("got %q", got)
	}
	// A snapshot of version 1 is from before milestone M5, so it has no savings section.
	s.Version = 1
	if strings.Contains(string(render1(t, s, domain.ReportMarkdown)), "## Savings") {
		t.Error("an old report got a savings section")
	}
}

// An account with the totals of a quick start in the comparison period has one change, its total, and the report says
// why in "What to check next" and in the top changes (section 5.4.2, "Origin kind").
func TestChangesOfAnAccountWithTotalsOnly(t *testing.T) {
	usd := func(s string) domain.Money { return domain.MustMoney(s, "USD") }
	month := analytics.PeriodStatus{DayCount: 30, DaysWithData: 30}
	s := Snapshot{
		Period:        domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")},
		ComparePeriod: domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")},
		Coverage:      Coverage{Period: analytics.PeriodStatus{DayCount: 31, DaysWithData: 31}, ComparePeriod: month},
		ChangesBy:     domain.DimensionService,
		Changes: []analytics.ContributorsGroup{{
			CostGroup: analytics.CostGroup{Currency: "USD", CostKind: domain.CostKindActual},
			TotalA:    usd("375"), TotalB: usd("387.5"), Change: usd("12.5"),
			Contributors: []analytics.Contributor{{
				Dimension: domain.DimensionService, Key: analytics.DimensionKey{Kind: analytics.KeyAccount, Value: "111122223333"},
				Status: analytics.ContributorChanged, A: usd("375"), B: usd("387.5"), Change: usd("12.5"),
				Split: analytics.PriceVolumeSplit{Reason: analytics.SplitTotals},
			}},
		}},
		ChangesTotals: []analytics.TotalsAccount{{Provider: "AWS", BillingAccountID: "111122223333", TotalsA: true, Connection: "AWS cost totals"}},
	}
	note := "September 2026 has totals only, from AWS cost totals. The changes show only the total of account 111122223333."
	text := plain(string(renderMarkdown(s)))
	for _, want := range []string{
		"The largest change: Total of account 111122223333 costs 12.50 USD more than in September 2026.\n\n" + md(note),
		"| Total of account 111122223333 | 375.00 USD | 387.50 USD | +12.50 USD | Not available: a period has only the totals of a quick start. |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the Markdown report has no %q:\n%s", want, text)
		}
	}
	if strings.Count(text, md(note)) != 2 {
		t.Errorf("want the note in What to check next and in the top changes:\n%s", text)
	}
	html, err := render(s, domain.ReportHTML)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(plain(string(html)), note) != 2 {
		t.Errorf("want the note twice in the HTML report:\n%s", html)
	}
	s.ChangesTotals[0].Connection, s.ChangesTotals[0].TotalsB = "", true
	if got := TotalsNote(s.ChangesTotals[0], "September 2026", "October 2026"); got != "September 2026 and October 2026 have totals only. The changes show only the total of account 111122223333." {
		t.Errorf("got %q", got)
	}
}
