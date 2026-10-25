package findings

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/sample"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// fakeRule is a rule whose findings the test gives directly.
type fakeRule struct {
	id      string
	kind    domain.RuleKind
	version string
}

func (r fakeRule) ID() string                     { return cmp.Or(r.id, "anomaly.fake") }
func (r fakeRule) Version() string                { return r.version }
func (r fakeRule) Kind() domain.RuleKind          { return r.kind }
func (fakeRule) Name() string                     { return "Fake rule" }
func (fakeRule) Description() string              { return "A rule for tests." }
func (fakeRule) Requires() []domain.DataNeed      { return nil }
func (fakeRule) DefaultParams() []detection.Param { return nil }
func (fakeRule) Evaluate(context.Context, detection.RuleContext) (detection.Result, error) {
	return detection.Result{}, errors.New("the test gives the findings directly")
}

type testService struct {
	*Service
	clock time.Time
}

func newTestService(t *testing.T) *testService {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ts := &testService{clock: time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC)}
	ts.Service = &Service{
		store: store, engine: analytics.New(store.DB()), rules: []detection.Rule{fakeRule{}}, version: "test",
		now: func() time.Time { return ts.clock },
	}
	return ts
}

func scope(service string) domain.Scope {
	return domain.Scope{
		Filters: []domain.Filter{
			{Dimension: domain.DimensionProvider, Values: []string{"AWS"}},
			{Dimension: domain.DimensionBillingAccount, Values: []string{"prod"}},
			{Dimension: domain.DimensionService, Values: []string{service}},
		},
		Currencies: []domain.Currency{"USD"}, CostKinds: []domain.CostKind{domain.CostKindActual},
	}
}

func eventFinding(service, day, impact string) detection.Finding {
	d := domain.MustDate(day)
	return detection.Finding{
		Scope: scope(service), EventStart: &d, EventEnd: &d, Title: service + " spiked", Impact: domain.MustMoney(impact, "USD"),
		ImpactLabel: domain.ImpactOneTime, Confidence: domain.ConfidenceHigh, Risk: domain.RiskLow,
		ConfidenceReasons: []string{"Clear."}, RiskReasons: []string{"Safe."}, MissingData: []string{},
		Evidence: []domain.EvidenceItem{{ID: "E1", Label: "Cost", Value: domain.ObservedValue{Text: "x"}}},
	}
}

// run saves an analysis run of the fake rule with the findings, one hour after the last run.
func (ts *testService) run(t *testing.T, version string, found ...detection.Finding) storage.AnalysisRun {
	t.Helper()
	ts.clock = ts.clock.Add(time.Hour)
	r := fakeRule{kind: domain.RuleEvent, version: version}
	ref := domain.MustDate("2026-10-08")
	run, err := ts.save(context.Background(), testRun(ref),
		[]detection.Outcome{{Rule: r, Params: detection.Params{}, Result: detection.Result{Status: domain.RuleEvaluated, Findings: found}}})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func (ts *testService) list(t *testing.T, tab domain.FindingTab) List {
	t.Helper()
	l, err := ts.List(context.Background(), Filter{Tab: tab})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (ts *testService) only(t *testing.T, tab domain.FindingTab) storage.Finding {
	t.Helper()
	l := ts.list(t, tab)
	if len(l.Findings) != 1 {
		t.Fatalf("%s: got %d findings, want 1", tab, len(l.Findings))
	}
	return l.Findings[0]
}

func (ts *testService) runKinds(t *testing.T, key string) []domain.FindingEventKind {
	t.Helper()
	d, err := ts.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.FindingEventKind
	for _, e := range d.Runs {
		out = append(out, e.Kind)
	}
	return out
}

// A rule that did not run checked nothing, so its findings keep their state.
func TestRuleThatDidNotRunKeepsItsFindings(t *testing.T) {
	ts := newTestService(t)
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"))
	ref := domain.MustDate("2026-10-08")
	for _, status := range []domain.RuleStatus{domain.RuleTurnedOff, domain.RuleMissingData, domain.RuleNotEnoughHistory} {
		ts.clock = ts.clock.Add(time.Hour)
		_, err := ts.save(context.Background(), testRun(ref),
			[]detection.Outcome{{Rule: fakeRule{kind: domain.RuleEvent, version: "1.0"}, Params: detection.Params{}, Result: detection.Result{Status: status}}})
		if err != nil {
			t.Fatal(err)
		}
		if f := ts.only(t, domain.TabOpen); f.DetectionState != domain.DetectionActive {
			t.Fatalf("%s: got %+v", status, f)
		}
	}
}

func TestPriority(t *testing.T) {
	for _, c := range []struct {
		c    domain.Confidence
		r    domain.Risk
		want string
	}{
		{domain.ConfidenceHigh, domain.RiskLow, "100"}, {domain.ConfidenceMedium, domain.RiskMedium, "54"},
		{domain.ConfidenceLow, domain.RiskHigh, "24"},
	} {
		if got := Priority(domain.MustDecimal("100"), c.c, c.r); got.CmpTo(domain.MustDecimal(c.want)) != 0 {
			t.Errorf("%s, %s: got %s, want %s", c.c, c.r, got, c.want)
		}
	}
}

// A finding whose cost continues ranks above an event that ended more than 30
// days before the reference date of its account. This is also true when the
// event added more. An event that ended 30 days before still ranks by its priority.
func TestOngoingCostRanksAboveAnOldEvent(t *testing.T) {
	ts := newTestService(t)
	old := eventFinding("Data Transfer", "2026-09-07", "900") // 31 days before Oct 8
	recent := eventFinding("Compute", "2026-09-08", "300")    // 30 days before Oct 8
	priceBack := eventFinding("Database", "2026-08-01", "500")
	priceBack.ImpactLabel = domain.ImpactIfItContinues
	ongoing := eventFinding("Vector DB", "2026-09-01", "192")
	ongoing.ImpactLabel, ongoing.Risk = domain.ImpactIfItContinues, domain.RiskHigh
	ongoing.EventStart, ongoing.EventEnd = nil, nil
	other := eventFinding("Search", "2026-08-01", "100") // in an account whose data ends Aug 20
	other.Scope.Filters[1].Values = []string{"dev"}
	ts.clock = ts.clock.Add(time.Hour)
	run := testRun(domain.MustDate("2026-10-08"))
	run.Coverage.Accounts = append(run.Coverage.Accounts, storage.RunAccount{
		Provider: "AWS", BillingAccountID: "dev", Currency: "USD", FirstDate: firstDataDate, ReferenceDate: domain.MustDate("2026-08-20"),
	})
	r := fakeRule{kind: domain.RuleEvent, version: "1.0"}
	growth := fakeRule{id: "anomaly.growth", kind: domain.RuleContinuous, version: "1.0"}
	if _, err := ts.save(context.Background(), run, []detection.Outcome{
		{Rule: r, Result: detection.Result{Status: domain.RuleEvaluated, Findings: []detection.Finding{old, recent, priceBack, other}}},
		{Rule: growth, Result: detection.Result{Status: domain.RuleEvaluated, Findings: []detection.Finding{ongoing}}},
	}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range ts.list(t, domain.TabOpen).Findings {
		got = append(got, f.Title)
	}
	want := []string{"Compute spiked", "Vector DB spiked", "Search spiked", "Data Transfer spiked", "Database spiked"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestListSortsByCurrencyThenPriority(t *testing.T) {
	ts := newTestService(t)
	low := eventFinding("Storage", "2026-09-02", "500")
	low.Confidence = domain.ConfidenceLow
	eur := eventFinding("CDN", "2026-09-03", "10")
	eur.Impact = domain.MustMoney("10", "EUR")
	eur.Scope.Currencies = []domain.Currency{"EUR"}
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "200"), low, eur)
	l := ts.list(t, domain.TabOpen)
	if len(l.Findings) != 3 || l.Findings[0].Impact.Currency != "EUR" || l.Findings[1].Title != "Compute spiked" ||
		l.Findings[2].Priority.CmpTo(domain.MustDecimal("150")) != 0 || len(l.Currencies) != 2 {
		t.Fatalf("got %+v", l.Findings)
	}
	top, err := ts.List(context.Background(), Filter{Tab: domain.TabOpen, Currency: "USD", MinConfidence: domain.ConfidenceHigh, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(top.Findings) != 1 || top.Total != 1 || top.Counts[domain.TabOpen] != 1 {
		t.Fatalf("got %+v", top)
	}
	last, err := ts.List(context.Background(), Filter{Tab: domain.TabOpen, Offset: 2, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Findings) != 1 || last.Total != 3 || last.Findings[0].Title != "Storage spiked" {
		t.Fatalf("got %+v", last)
	}
}

type noReporter struct{}

func (noReporter) Progress(int, string) {}
func (noReporter) SetImport(string)     {}

// The sample has more cost in USD than in EUR, so USD comes first, although EUR is first in alphabetical order.
func TestListPutsTheMainCurrencyFirst(t *testing.T) {
	ts := newTestService(t)
	if err := sample.Import(context.Background(), ingest.New(ts.store), ts.store, noReporter{}); err != nil {
		t.Fatal(err)
	}
	eur := eventFinding("CDN", "2026-09-03", "900")
	eur.Impact = domain.MustMoney("900", "EUR")
	eur.Scope.Currencies = []domain.Currency{"EUR"}
	ts.run(t, "1.0", eur, eventFinding("Compute", "2026-09-01", "10"))
	l := ts.list(t, domain.TabOpen)
	if len(l.Findings) != 2 || l.Findings[0].Impact.Currency != "USD" || !slices.Equal(l.Currencies, []domain.Currency{"USD", "EUR"}) {
		t.Fatalf("got currencies %v and findings %+v", l.Currencies, l.Findings)
	}
}

func TestRunKeepsTheNotesOfARule(t *testing.T) {
	ts := newTestService(t)
	ref := domain.MustDate("2026-10-08")
	note := "Left out 1 SKU with more than one unit: vm-4 in acct-1."
	_, err := ts.save(context.Background(), testRun(ref), []detection.Outcome{{
		Rule: fakeRule{kind: domain.RuleEvent, version: "1.0"}, Params: detection.Params{},
		Result: detection.Result{Status: domain.RuleEvaluated, Notes: []string{note}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := ts.Runs(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || len(runs[0].Rules) != 1 || len(runs[0].Rules[0].Notes) != 1 || runs[0].Rules[0].Notes[0] != note {
		t.Fatalf("got %+v", runs)
	}
}

func TestLifecycle(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"))
	f := ts.only(t, domain.TabOpen)
	if f.FirstSeenRun != 1 || f.DetectionState != domain.DetectionActive || len(f.Key) == 0 {
		t.Fatalf("got %+v", f)
	}
	if _, err := ts.Review(ctx, f.Key, ReviewRequest{Action: domain.ActionAcknowledge}); err != nil {
		t.Fatal(err)
	}

	// The same event again with a new rule version and impact: the user status stays.
	ts.run(t, "1.1", eventFinding("Compute", "2026-09-01", "120"))
	f = ts.only(t, domain.TabAcknowledged)
	if f.FirstSeenRun != 1 || f.LastSeenRun != 2 || f.RuleVersion != "1.1" || f.Impact.Amount.String() != "120.0000000000" {
		t.Fatalf("got %+v", f)
	}
	kinds := ts.runKinds(t, f.Key)
	if len(kinds) != 3 || kinds[1] != domain.EventRuleUpdated || kinds[2] != domain.EventUpdated {
		t.Fatalf("got history %v", kinds)
	}

	// A run that does not reproduce the finding ends it. An open finding then moves to the ended list.
	if err := ts.Undo(ctx, f.Key, ts.lastReview(t, f.Key)); err != nil {
		t.Fatal(err)
	}
	ts.run(t, "1.1")
	ended := ts.only(t, domain.TabEnded)
	if ended.DetectionState != domain.DetectionNoLongerDetected || ended.NoLongerDetectedAt == nil || len(ts.list(t, domain.TabOpen).Findings) != 0 {
		t.Fatalf("got %+v", ended)
	}

	// A later run that reproduces it makes it active and open again.
	ts.run(t, "1.1", eventFinding("Compute", "2026-09-01", "120"))
	f = ts.only(t, domain.TabOpen)
	kinds = ts.runKinds(t, f.Key)
	if f.NoLongerDetectedAt != nil || kinds[len(kinds)-2] != domain.EventNoLongerDetected || kinds[len(kinds)-1] != domain.EventDetectedAgain {
		t.Fatalf("got %+v with history %v", f, kinds)
	}

	// A new event of the same scope is a new finding.
	ts.run(t, "1.1", eventFinding("Compute", "2026-09-01", "120"), eventFinding("Compute", "2026-09-20", "80"))
	if l := ts.list(t, domain.TabOpen); len(l.Findings) != 2 || l.Findings[0].Key == l.Findings[1].Key {
		t.Fatalf("got %+v", l.Findings)
	}
}

func (ts *testService) lastReview(t *testing.T, key string) string {
	t.Helper()
	d, err := ts.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return d.Reviews[len(d.Reviews)-1].ID
}

func TestSuppressionHidesLaterEvents(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"))
	source := ts.only(t, domain.TabOpen)
	e, err := ts.Review(ctx, source.Key, ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected, Suppress: domain.Suppress30Days})
	if err != nil {
		t.Fatal(err)
	}
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-15", "90"),
		eventFinding("Storage", "2026-09-15", "90"))
	l := ts.list(t, domain.TabDismissed)
	if len(l.Findings) != 2 {
		t.Fatalf("got %d dismissed findings, want the source and the hidden one", len(l.Findings))
	}
	var hidden storage.Finding
	for _, f := range l.Findings {
		if f.Key != source.Key {
			hidden = f
		}
	}
	info, ok := l.Suppressions[hidden.SuppressionID]
	if hidden.SuppressionID != e.SuppressionID || !ok || info.HiddenCount != 1 || info.SourceTitle != source.Title || info.RuleName != "Fake rule" {
		t.Fatalf("got %+v and %+v", hidden, info)
	}
	if kinds := ts.runKinds(t, hidden.Key); len(kinds) != 2 || kinds[1] != domain.EventSuppressed {
		t.Fatalf("got history %v", kinds)
	}
	if open := ts.only(t, domain.TabOpen); open.Title != "Storage spiked" {
		t.Fatalf("another scope must stay open: got %+v", open)
	}
	sups, err := ts.Suppressions(ctx)
	if err != nil || len(sups) != 1 {
		t.Fatalf("got %+v, %v", sups, err)
	}

	if err := ts.DeleteSuppression(ctx, e.SuppressionID); err != nil {
		t.Fatal(err)
	}
	if d, _ := ts.Get(ctx, hidden.Key); d.Finding.Status != domain.ReviewOpen || d.Finding.SuppressionID != "" {
		t.Fatalf("the hidden finding must return to open: got %+v", d.Finding)
	}
	if d, _ := ts.Get(ctx, source.Key); d.Finding.Status != domain.ReviewDismissed {
		t.Fatalf("the source finding must stay dismissed: got %s", d.Finding.Status)
	}
	if err := ts.DeleteSuppression(ctx, e.SuppressionID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("second delete: got %v", err)
	}
}

func TestExpiredSuppressionHidesNothing(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"))
	source := ts.only(t, domain.TabOpen)
	if _, err := ts.Review(ctx, source.Key, ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected,
		Suppress: domain.Suppress30Days}); err != nil {
		t.Fatal(err)
	}
	ts.clock = ts.clock.Add(31 * 24 * time.Hour)
	ts.run(t, "1.0", eventFinding("Compute", "2026-10-01", "90"))
	if open := ts.only(t, domain.TabOpen); open.SuppressionID != "" {
		t.Fatalf("got %+v", open)
	}
	if sups, err := ts.Suppressions(ctx); err != nil || len(sups) != 0 {
		t.Fatalf("an expired suppression is not active: got %+v, %v", sups, err)
	}
}

func TestUndo(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-10", "100"))
	l := ts.list(t, domain.TabOpen)
	key, other := l.Findings[0].Key, l.Findings[1].Key

	dismiss, err := ts.Review(ctx, key, ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected, Suppress: domain.SuppressNoExpiry})
	if err != nil {
		t.Fatal(err)
	}
	resolve, err := ts.Review(ctx, key, ReviewRequest{Action: domain.ActionResolve})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Review(ctx, key, ReviewRequest{Action: domain.ActionResolve}); kind(err) != domain.KindConflict {
		t.Fatalf("resolve twice: got %v", err)
	}
	if err := ts.Undo(ctx, key, dismiss.ID); kind(err) != domain.KindConflict {
		t.Fatalf("undo of an earlier action: got %v", err)
	}
	if err := ts.Undo(ctx, key, "nope"); kind(err) != domain.KindNotFound {
		t.Fatalf("undo of an unknown action: got %v", err)
	}
	if err := ts.Undo(ctx, key, resolve.ID); err != nil {
		t.Fatal(err)
	}
	if err := ts.Undo(ctx, key, resolve.ID); kind(err) != domain.KindConflict {
		t.Fatalf("undo twice: got %v", err)
	}

	// A suppressed new event, then the undo of the dismissal that made the suppression.
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-10", "100"),
		eventFinding("Compute", "2026-09-20", "100"))
	if l := ts.list(t, domain.TabDismissed); len(l.Findings) != 2 {
		t.Fatalf("got %d dismissed findings, want 2", len(l.Findings))
	}
	if err := ts.Undo(ctx, key, dismiss.ID); err != nil {
		t.Fatal(err)
	}
	if l := ts.list(t, domain.TabOpen); len(l.Findings) != 3 {
		t.Fatalf("after the undo all findings are open: got %d", len(l.Findings))
	}
	if sups, _ := ts.Suppressions(ctx); len(sups) != 0 {
		t.Fatalf("the undo must delete the suppression: got %+v", sups)
	}
	if d, _ := ts.Get(ctx, other); d.Finding.Status != domain.ReviewOpen {
		t.Fatalf("got %s", d.Finding.Status)
	}

	// The undo of an action on a hidden finding links it to its suppression again.
	sup, err := ts.Review(ctx, other, ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected, Suppress: domain.SuppressNoExpiry})
	if err != nil {
		t.Fatal(err)
	}
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-10", "100"),
		eventFinding("Compute", "2026-09-20", "100"), eventFinding("Compute", "2026-09-30", "100"))
	hidden := ts.hiddenBy(t, sup.SuppressionID)
	ack, err := ts.Review(ctx, hidden, ReviewRequest{Action: domain.ActionAcknowledge})
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.Undo(ctx, hidden, ack.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := ts.Get(ctx, hidden); d.Finding.Status != domain.ReviewDismissed || d.Finding.SuppressionID != sup.SuppressionID {
		t.Fatalf("the undo must hide the finding again: got %+v", d.Finding)
	}
	if err := ts.DeleteSuppression(ctx, sup.SuppressionID); err != nil {
		t.Fatal(err)
	}
	if d, _ := ts.Get(ctx, hidden); d.Finding.Status != domain.ReviewOpen {
		t.Fatalf("the delete of the suppression must open the finding: got %s", d.Finding.Status)
	}
	if sups, _ := ts.Suppressions(ctx); len(sups) != 0 {
		t.Fatalf("a deleted suppression is not in the list: got %+v", sups)
	}
	restored, err := ts.RestoreSuppression(ctx, sup.SuppressionID)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := ts.Get(ctx, hidden); d.Finding.Status != domain.ReviewDismissed || d.Finding.SuppressionID != sup.SuppressionID ||
		restored.HiddenCount != 1 {
		t.Fatalf("the restore must hide the finding again: got %+v, %+v", d.Finding, restored)
	}
	if _, err := ts.RestoreSuppression(ctx, sup.SuppressionID); kind(err) != domain.KindConflict {
		t.Fatalf("only a deleted suppression can be restored: got %v", err)
	}
	if _, err := ts.RestoreSuppression(ctx, "no-such-id"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if err := ts.DeleteSuppression(ctx, sup.SuppressionID); err != nil {
		t.Fatal(err)
	}

	// The suppression is gone before the undo, so the finding returns to open.
	if err := ts.Undo(ctx, other, sup.ID); err != nil {
		t.Fatal(err)
	}
	sup, err = ts.Review(ctx, other, ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected, Suppress: domain.SuppressNoExpiry})
	if err != nil {
		t.Fatal(err)
	}
	ts.run(t, "1.0", eventFinding("Compute", "2026-10-05", "100"))
	hidden = ts.hiddenBy(t, sup.SuppressionID)
	ack, err = ts.Review(ctx, hidden, ReviewRequest{Action: domain.ActionAcknowledge})
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.DeleteSuppression(ctx, sup.SuppressionID); err != nil {
		t.Fatal(err)
	}
	if err := ts.Undo(ctx, hidden, ack.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := ts.Get(ctx, hidden); d.Finding.Status != domain.ReviewOpen || d.Finding.SuppressionID != "" {
		t.Fatalf("got %+v", d.Finding)
	}
}

// hiddenBy returns the key of the one finding that the suppression hides.
func (ts *testService) hiddenBy(t *testing.T, supID string) string {
	t.Helper()
	var keys []string
	for _, f := range ts.list(t, domain.TabDismissed).Findings {
		if f.SuppressionID == supID {
			keys = append(keys, f.Key)
		}
	}
	if len(keys) != 1 {
		t.Fatalf("suppression %s hides %d findings, want 1", supID, len(keys))
	}
	return keys[0]
}

func kind(err error) domain.ErrorKind {
	if e, ok := domain.AsError(err); ok {
		return e.Kind
	}
	return 0
}

func TestReviewRequestValidation(t *testing.T) {
	long := make([]byte, MaxNoteLength+1)
	for i := range long {
		long[i] = 'a'
	}
	for name, r := range map[string]ReviewRequest{
		"unknown action":           {Action: "ignore"},
		"dismiss with no reason":   {Action: domain.ActionDismiss},
		"other with no note":       {Action: domain.ActionDismiss, Reason: domain.DismissOther, Note: "  "},
		"note with another reason": {Action: domain.ActionDismiss, Reason: domain.DismissNotRelevant, Note: "x"},
		"note too long":            {Action: domain.ActionDismiss, Reason: domain.DismissOther, Note: string(long)},
		"suppress not expected":    {Action: domain.ActionDismiss, Reason: domain.DismissFalsePositive, Suppress: domain.Suppress30Days},
		"unknown duration":         {Action: domain.ActionDismiss, Reason: domain.DismissExpected, Suppress: "forever"},
		"reason with resolve":      {Action: domain.ActionResolve, Reason: domain.DismissExpected},
	} {
		if err := r.validate(); kind(err) != domain.KindInvalid {
			t.Errorf("%s: got %v", name, err)
		}
	}
	ok := ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissOther, Note: "We moved this to a new team."}
	if err := ok.validate(); err != nil {
		t.Fatal(err)
	}
}

// computeKey returns the key of the event finding of the fake rule on Compute that starts on day.
func computeKey(t *testing.T, day string) string {
	t.Helper()
	scopeKey, err := domain.ScopeKey(scope("Compute"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := domain.FindingKey("anomaly.fake", domain.RuleEvent, scopeKey, domain.MustDate(day))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func (ts *testService) status(t *testing.T, key string) storage.Finding {
	t.Helper()
	d, err := ts.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return d.Finding
}

// suppressTwo dismisses the first Compute event with a suppression of the
// duration, and runs again so that the suppression hides two new events.
func suppressTwo(t *testing.T, ts *testService, d domain.SuppressionDuration) string {
	t.Helper()
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"))
	e, err := ts.Review(context.Background(), computeKey(t, "2026-09-01"),
		ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected, Suppress: d})
	if err != nil {
		t.Fatal(err)
	}
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-10", "100"),
		eventFinding("Compute", "2026-09-20", "100"))
	return e.SuppressionID
}

// The restore hides again only the reopened findings that are open now. Two
// findings stay as they are. One is a finding that the user reviewed after the
// delete. The other is a finding that a run found while the suppression was deleted.
func TestRestoreSuppressionHidesOnlyTheReopenedOpenFindings(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	supID := suppressTwo(t, ts, domain.Suppress90Days)
	acked, hidden, later := computeKey(t, "2026-09-10"), computeKey(t, "2026-09-20"), computeKey(t, "2026-09-30")
	if err := ts.DeleteSuppression(ctx, supID); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Review(ctx, acked, ReviewRequest{Action: domain.ActionAcknowledge}); err != nil {
		t.Fatal(err)
	}
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-10", "100"),
		eventFinding("Compute", "2026-09-20", "100"), eventFinding("Compute", "2026-09-30", "100"))
	info, err := ts.RestoreSuppression(ctx, supID)
	if err != nil {
		t.Fatal(err)
	}
	if f := ts.status(t, acked); f.Status != domain.ReviewAcknowledged || f.SuppressionID != "" {
		t.Errorf("the acknowledged finding must stay acknowledged: got %s, suppression %q", f.Status, f.SuppressionID)
	}
	if f := ts.status(t, hidden); f.Status != domain.ReviewDismissed || f.SuppressionID != supID {
		t.Errorf("the reopened finding must be hidden again: got %s, suppression %q", f.Status, f.SuppressionID)
	}
	if f := ts.status(t, later); f.Status != domain.ReviewOpen || f.SuppressionID != "" {
		t.Errorf("a finding found while the suppression was deleted must stay open: got %s, suppression %q", f.Status, f.SuppressionID)
	}
	if info.HiddenCount != 1 {
		t.Errorf("got hidden count %d, want 1", info.HiddenCount)
	}
}

// A restore undoes the delete of an expired suppression too. The suppression
// keeps its expiry date, so it hides its earlier findings again but no new ones.
func TestRestoreExpiredSuppression(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	supID := suppressTwo(t, ts, domain.Suppress30Days)
	ts.clock = ts.clock.Add(40 * 24 * time.Hour)
	if err := ts.DeleteSuppression(ctx, supID); err != nil {
		t.Fatal(err)
	}
	info, err := ts.RestoreSuppression(ctx, supID)
	if err != nil {
		t.Fatal(err)
	}
	if info.ExpiresAt == nil || info.Active(ts.clock) || info.HiddenCount != 2 {
		t.Fatalf("got %+v", info)
	}
	for _, day := range []string{"2026-09-10", "2026-09-20"} {
		if f := ts.status(t, computeKey(t, day)); f.Status != domain.ReviewDismissed || f.SuppressionID != supID {
			t.Errorf("%s: got %s, suppression %q", day, f.Status, f.SuppressionID)
		}
	}
	if sups, _ := ts.Suppressions(ctx); len(sups) != 0 {
		t.Errorf("an expired suppression is not active: got %+v", sups)
	}
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-10", "100"),
		eventFinding("Compute", "2026-09-20", "100"), eventFinding("Compute", "2026-10-01", "100"))
	if f := ts.status(t, computeKey(t, "2026-10-01")); f.Status != domain.ReviewOpen {
		t.Errorf("an expired suppression must not hide a new finding: got %s", f.Status)
	}
}

// firstDataDate is the first date with data in the runs of the tests.
var firstDataDate = domain.MustDate("2026-06-01")

func testRun(ref domain.Date) storage.AnalysisRun {
	first := firstDataDate
	return storage.AnalysisRun{ReferenceDate: &ref, LookbackDays: 90, Coverage: storage.RunCoverage{FirstDate: &first, Accounts: []storage.RunAccount{
		{Provider: "AWS", BillingAccountID: "prod", Currency: "USD", FirstDate: first, ReferenceDate: ref},
	}}}
}

// saveOutcomes saves an analysis run with the outcomes, one hour after the last run, with a lookback window of 90 days.
func (ts *testService) saveOutcomes(t *testing.T, outcomes ...detection.Outcome) {
	t.Helper()
	ts.clock = ts.clock.Add(time.Hour)
	ref := domain.MustDate("2026-10-08")
	if _, err := ts.save(context.Background(), testRun(ref), outcomes); err != nil {
		t.Fatal(err)
	}
}

// The rule did not examine the days before the lookback window, so an event on those days keeps its state.
func TestEventBeforeTheLookbackWindowKeepsItsState(t *testing.T) {
	ts := newTestService(t)
	ts.run(t, "1.0", eventFinding("Compute", "2026-07-01", "100"), eventFinding("Storage", "2026-09-20", "100"))
	ts.run(t, "1.0")
	if f := ts.only(t, domain.TabOpen); f.EventStart.String() != "2026-07-01" || f.DetectionState != domain.DetectionActive {
		t.Fatalf("got %+v", f)
	}
	if f := ts.only(t, domain.TabEnded); f.EventStart.String() != "2026-09-20" || f.EndedByLimits {
		t.Fatalf("got %+v", f)
	}

	// The window is the only reason to keep it. A new rule version, new limits, or data that no longer covers the event end it.
	ts.run(t, "1.1")
	if l := ts.list(t, domain.TabEnded); len(l.Findings) != 2 {
		t.Fatalf("new rule version: got %+v", l.Findings)
	}
	ts = newTestService(t)
	r := fakeRule{kind: domain.RuleEvent, version: "1.0"}
	old := eventFinding("Compute", "2026-07-01", "100")
	ts.saveOutcomes(t, detection.Outcome{Rule: r, Params: detection.Params{"min": domain.DecimalOf(1)},
		Result: detection.Result{Status: domain.RuleEvaluated, Findings: []detection.Finding{old}}})
	ts.saveOutcomes(t, detection.Outcome{Rule: r, Params: detection.Params{"min": domain.DecimalOf(2)}, Result: detection.Result{Status: domain.RuleEvaluated}})
	if f := ts.only(t, domain.TabEnded); !f.EndedByLimits {
		t.Fatalf("new limits: got %+v", f)
	}
	ts = newTestService(t)
	ts.run(t, "1.0", eventFinding("Compute", "2026-07-01", "100"))
	firstDataDate = domain.MustDate("2026-08-01")
	defer func() { firstDataDate = domain.MustDate("2026-06-01") }()
	ts.run(t, "1.0")
	if f := ts.only(t, domain.TabEnded); f.EventStart.String() != "2026-07-01" {
		t.Fatalf("data gone: got %+v", f)
	}
}

// A parameter that a new rule version adds is not a change of the limits.
func TestNewParameterIsNotNewLimits(t *testing.T) {
	ts := newTestService(t)
	r := fakeRule{kind: domain.RuleEvent, version: "1.0"}
	ts.saveOutcomes(t, detection.Outcome{Rule: r, Params: detection.Params{"min": domain.DecimalOf(1)},
		Result: detection.Result{Status: domain.RuleEvaluated, Findings: []detection.Finding{eventFinding("Compute", "2026-09-01", "100")}}})
	ts.saveOutcomes(t, detection.Outcome{Rule: r, Params: detection.Params{"min": domain.DecimalOf(1), "new": domain.DecimalOf(3)},
		Result: detection.Result{Status: domain.RuleEvaluated}})
	if f := ts.only(t, domain.TabEnded); f.EndedByLimits {
		t.Fatalf("got %+v", f)
	}
}

// A finding that ends in a run with other limits says so, so that it does not read as "not detected".
func TestFindingThatEndsAfterNewLimits(t *testing.T) {
	ts := newTestService(t)
	r := fakeRule{kind: domain.RuleEvent, version: "1.0"}
	ts.saveOutcomes(t, detection.Outcome{Rule: r, Params: detection.Params{"min": domain.DecimalOf(1)},
		Result: detection.Result{Status: domain.RuleEvaluated, Findings: []detection.Finding{eventFinding("Compute", "2026-09-01", "100")}}})
	ts.saveOutcomes(t, detection.Outcome{Rule: r, Params: detection.Params{"min": domain.DecimalOf(2)},
		Result: detection.Result{Status: domain.RuleEvaluated}})
	f := ts.only(t, domain.TabEnded)
	d, err := ts.Get(context.Background(), f.Key)
	if err != nil {
		t.Fatal(err)
	}
	if last := d.Runs[len(d.Runs)-1]; !f.EndedByLimits || last.Kind != domain.EventNoLongerDetected || last.Note != limitsNote {
		t.Fatalf("got %+v with history %+v", f, d.Runs)
	}
}

// One event, one finding: the kept finding of a rule that did not run also shows its event.
func TestSameEventWithARuleThatDidNotRun(t *testing.T) {
	ts := newTestService(t)
	spike := fakeRule{id: "anomaly.spike", kind: domain.RuleEvent, version: "1.0"}
	usage := fakeRule{id: "anomaly.usage_change", kind: domain.RuleEvent, version: "1.0"}
	usageFinding := eventFinding("vm-4", "2026-09-01", "50")
	usageFinding.SameEventAs = []detection.Ref{{RuleID: spike.ID(), Scope: scope("Compute")}}
	outcome := func(r fakeRule, status domain.RuleStatus, found ...detection.Finding) detection.Outcome {
		return detection.Outcome{Rule: r, Params: detection.Params{}, Result: detection.Result{Status: status, Findings: found}}
	}
	ts.saveOutcomes(t, outcome(spike, domain.RuleEvaluated, eventFinding("Compute", "2026-09-01", "100")))

	// The spike rule is off. Its finding stays, so the run does not include the usage finding.
	ts.saveOutcomes(t, outcome(spike, domain.RuleTurnedOff), outcome(usage, domain.RuleEvaluated, usageFinding))
	if f := ts.only(t, domain.TabOpen); f.RuleID != spike.ID() {
		t.Fatalf("got %+v", f)
	}

	// A usage finding from a run in which the spike rule found nothing goes when a spike finding shows the event. It does not end.
	ts = newTestService(t)
	ts.saveOutcomes(t, outcome(spike, domain.RuleEvaluated), outcome(usage, domain.RuleEvaluated, usageFinding))
	if f := ts.only(t, domain.TabOpen); f.RuleID != usage.ID() {
		t.Fatalf("got %+v", f)
	}
	shown := detection.Outcome{Rule: usage, Params: detection.Params{}, Result: detection.Result{Status: domain.RuleEvaluated},
		SameEvent: []detection.Finding{usageFinding}}
	ts.saveOutcomes(t, outcome(spike, domain.RuleEvaluated, eventFinding("Compute", "2026-09-01", "100")), shown)
	if f := ts.only(t, domain.TabOpen); f.RuleID != spike.ID() {
		t.Fatalf("got %+v", f)
	}
	if l := ts.list(t, domain.TabEnded); len(l.Findings) != 0 {
		t.Fatalf("the usage finding must not end: got %+v", l.Findings)
	}

	// A usage finding with review actions keeps them: it stays as it is, also when the user undid the review.
	ts = newTestService(t)
	ts.saveOutcomes(t, outcome(spike, domain.RuleEvaluated), outcome(usage, domain.RuleEvaluated, usageFinding))
	f := ts.only(t, domain.TabOpen)
	if _, err := ts.Review(context.Background(), f.Key, ReviewRequest{Action: domain.ActionAcknowledge}); err != nil {
		t.Fatal(err)
	}
	if err := ts.Undo(context.Background(), f.Key, ts.lastReview(t, f.Key)); err != nil {
		t.Fatal(err)
	}
	ts.saveOutcomes(t, outcome(spike, domain.RuleEvaluated, eventFinding("Compute", "2026-09-01", "100")), shown)
	d, err := ts.Get(context.Background(), f.Key)
	if err != nil || len(d.Reviews) != 1 || d.Finding.DetectionState != domain.DetectionActive {
		t.Fatalf("got %+v, %v", d, err)
	}
}
