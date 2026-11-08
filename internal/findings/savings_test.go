package findings

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/sample"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// sampleService imports the sample and runs all rules. The reporting time zone is UTC.
func sampleService(t *testing.T) *testService {
	t.Helper()
	ts := newTestService(t)
	ts.rules = rules.All()
	ctx := context.Background()
	if err := ts.store.PutSettings(ctx, map[string]any{reportingZoneSetting: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if err := sample.Import(ctx, ingest.New(ts.store), ts.store, noReporter{}); err != nil {
		t.Fatal(err)
	}
	ts.analyze(t)
	return ts
}

func (ts *testService) analyze(t *testing.T) {
	t.Helper()
	ts.clock = ts.clock.Add(time.Minute)
	if _, err := ts.Analyze(context.Background(), "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
}

// byRule returns the finding of a rule on a resource.
func (ts *testService) byRule(t *testing.T, ruleID, resource string) storage.Finding {
	t.Helper()
	all, err := ts.store.Findings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if f.RuleID == ruleID && (resource == "" || scopeValue(f.Scope, domain.DimensionResource) == resource) {
			return f
		}
	}
	t.Fatalf("no finding of %s on %s", ruleID, resource)
	return storage.Finding{}
}

func ptr(s string) *string { return &s }

func TestAssumptionOverrideChangesTheEstimateAtOnce(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	f := ts.byRule(t, savings.RuleIdleCompute, "i-eu-1")
	c, err := ts.ChangeAssumption(ctx, f.Key, savings.ShareThatStops, ptr("50"))
	if err != nil {
		t.Fatal(err)
	}
	// B is 153.42 EUR. A share of 50 % halves the expected value.
	e := c.Savings.Estimate
	if e.Expected.Round(2).String() != "76.71" || c.Impact.Amount.CmpTo(*e.Expected) != 0 ||
		c.Priority.CmpTo(Priority(c.Impact.Amount, f.Confidence, f.Risk)) != 0 {
		t.Fatalf("got %s, impact %s, priority %s", e.Expected, c.Impact, c.Priority)
	}
	stored := ts.byRule(t, savings.RuleIdleCompute, "i-eu-1")
	if stored.Impact.Amount.CmpTo(c.Impact.Amount) != 0 || stored.Priority.CmpTo(c.Priority) != 0 {
		t.Fatalf("the stored finding has impact %s and priority %s", stored.Impact, stored.Priority)
	}
	d, err := ts.Get(ctx, f.Key)
	if err != nil {
		t.Fatal(err)
	}
	last := d.Runs[len(d.Runs)-1]
	if last.Kind != domain.EventAssumptionChanged || last.Note != `Changed "Share of the cost that stops" from 100 to 50 %.` {
		t.Fatalf("got history %+v", last)
	}
	// Each later run applies the override, and the finding stays.
	ts.analyze(t)
	again := ts.byRule(t, savings.RuleIdleCompute, "i-eu-1")
	if again.DetectionState != domain.DetectionActive || again.Savings.Estimate.Expected.CmpTo(*e.Expected) != 0 {
		t.Fatalf("after a run: %+v", again.Savings.Estimate)
	}
	if _, err := ts.ChangeAssumption(ctx, f.Key, savings.ShareThatStops, ptr("40")); err == nil || !strings.Contains(fixOf(err), "Use a value from 50 to 100.") {
		t.Fatalf("a value outside the range: got %v", err)
	}
	reset, err := ts.ChangeAssumption(ctx, f.Key, savings.ShareThatStops, nil)
	if err != nil || reset.Savings.Estimate.Expected.Round(2).String() != "153.42" {
		t.Fatalf("reset: got %v %+v", err, reset.Savings.Estimate)
	}
	// A save of the value that the estimate uses already, and a second reset, add no history line.
	lines := func() int {
		d, err := ts.Get(ctx, f.Key)
		if err != nil {
			t.Fatal(err)
		}
		return len(d.Runs)
	}
	before := lines()
	for _, v := range []*string{ptr("100"), nil} {
		if _, err := ts.ChangeAssumption(ctx, f.Key, savings.ShareThatStops, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ts.ChangeAssumption(ctx, f.Key, savings.ShareThatStops, ptr("60")); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.ChangeAssumption(ctx, f.Key, savings.ShareThatStops, ptr("60")); err != nil {
		t.Fatal(err)
	}
	if got := lines(); got != before+1 {
		t.Fatalf("got %d new history lines, want 1", got-before)
	}
	anomaly := ts.byRule(t, "anomaly.spike", "")
	if _, err := ts.ChangeAssumption(ctx, anomaly.Key, savings.ShareThatStops, ptr("60")); kindOf(err) != domain.KindNotFound {
		t.Fatalf("an anomaly: got %v", err)
	}
	if _, err := ts.ChangeAssumption(ctx, f.Key, "keep_logs_days", ptr("60")); kindOf(err) != domain.KindNotFound {
		t.Fatalf("an assumption of another rule: got %v", err)
	}
}

func fixOf(err error) string {
	if e, ok := domain.AsError(err); ok {
		return e.Fix
	}
	return ""
}

func kindOf(err error) domain.ErrorKind {
	if e, ok := domain.AsError(err); ok {
		return e.Kind
	}
	return 0
}

// A whole number of days can end with ".0", and the stored value has no fraction. A fraction is an error.
func TestDaysAcceptAWholeNumberWithAPoint(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	f := ts.byRule(t, savings.RuleLogRetention, "logs-archive")
	c, err := ts.ChangeAssumption(ctx, f.Key, savings.KeepLogsDays, ptr("30.0"))
	if err != nil || find(c.Savings.Estimate, savings.KeepLogsDays) != "30" {
		t.Fatalf("got %v %+v", err, c.Savings.Estimate.Assumptions)
	}
	if _, err := ts.ChangeAssumption(ctx, f.Key, savings.KeepLogsDays, ptr("30.5")); err == nil || fixOf(err) != "Enter a whole number of days, for example 30." {
		t.Fatalf("a fraction: got %v", err)
	}
}

func find(e savings.Estimate, id string) string {
	for _, a := range e.Assumptions {
		if a.ID == id {
			return a.Value
		}
	}
	return ""
}

// A smaller type with a user price changes the price source. A price in another currency never applies.
func TestSmallerTypeUsesAUserPrice(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	f := ts.byRule(t, savings.RuleOversized, "i-web-2")
	c, err := ts.ChangeAssumption(ctx, f.Key, savings.SmallerType, ptr("vm-standard-2"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Savings.Estimate.PriceSource != savings.PriceObserved || !strings.Contains(c.Savings.Estimate.Formula, "No price for vm-standard-2.") {
		t.Fatalf("with no price: got %s %q", c.Savings.Estimate.PriceSource, c.Savings.Estimate.Formula)
	}
	unit := ""
	for _, a := range f.Savings.Estimate.Assumptions {
		if a.ID == savings.ObservedConsumedUnit {
			unit = a.Value
		}
	}
	if unit == "" {
		t.Fatal("the oversized finding has no consumed unit")
	}
	eur := savings.Price{ID: "p-eur", Provider: providerOf(f), SKUOrType: "vm-standard-2", Unit: unit, Amount: domain.MustMoney("0.05", "EUR")}
	if err := ts.store.SavePrice(ctx, eur); err != nil {
		t.Fatal(err)
	}
	c, err = ts.ChangeAssumption(ctx, f.Key, savings.SmallerType, ptr("vm-standard-2"))
	if err != nil || !strings.Contains(c.Savings.Estimate.Formula, "Your price for vm-standard-2 is in EUR. This cost is in USD.") {
		t.Fatalf("got %v %q", err, c.Savings.Estimate.Formula)
	}
	usd := eur
	usd.ID, usd.Amount = "p-usd", domain.MustMoney("0.05", "USD")
	if err := ts.store.SavePrice(ctx, usd); err != nil {
		t.Fatal(err)
	}
	c, err = ts.ChangeAssumption(ctx, f.Key, savings.SmallerType, ptr("vm-standard-2"))
	if err != nil || c.Savings.Estimate.PriceSource != savings.PriceUser {
		t.Fatalf("got %v %+v", err, c.Savings.Estimate)
	}
}

func providerOf(f storage.Finding) string { return scopeValue(f.Scope, domain.DimensionProvider) }

func TestMeasuredSavingsAfterAResolve(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	f := ts.byRule(t, savings.RuleOversized, "i-web-2")
	// R is Aug 1, so the after window ends on Sep 6, before the reference date of Oct 8.
	ts.clock = time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	e, err := ts.Review(ctx, f.Key, ReviewRequest{Action: domain.ActionResolve})
	if err != nil {
		t.Fatal(err)
	}
	m := ts.byRule(t, savings.RuleOversized, "i-web-2").Savings.Measured
	if m == nil || m.Status != savings.MeasuredWaiting || m.ResolvedOn.String() != "2026-08-01" || m.NeedsDataTo().String() != "2026-09-06" {
		t.Fatalf("after the resolve: %+v", m)
	}
	ts.clock = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	ts.analyze(t)
	m = ts.byRule(t, savings.RuleOversized, "i-web-2").Savings.Measured
	if m == nil || m.Status != savings.MeasuredDone || m.Value == nil {
		t.Fatalf("after the run: %+v", m)
	}
	// The price of vm-standard-4 changed on Sep 6, inside the windows.
	if len(m.Caveats) == 0 || !strings.Contains(strings.Join(m.Caveats, " "), "The price of vm-standard-4 changed") || m.Confidence == domain.ConfidenceHigh {
		t.Fatalf("got caveats %v, confidence %s", m.Caveats, m.Confidence)
	}
	if kinds := ts.runKinds(t, f.Key); kinds[len(kinds)-1] != domain.EventMeasured {
		t.Fatalf("got history %v", kinds)
	}
	if err := ts.Undo(ctx, f.Key, e.ID); err != nil {
		t.Fatal(err)
	}
	if m := ts.byRule(t, savings.RuleOversized, "i-web-2").Savings.Measured; m != nil {
		t.Fatalf("the undo kept the measurement %+v", m)
	}
}

func TestMeasuredSavingsNeedDataOnAllDaysOfTheWindows(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	f := ts.byRule(t, savings.RuleGPUUtilization, "gpu-node-1")
	// R is Jun 20. The data starts on Jun 13, so the before window has 23 days with no data.
	ts.clock = time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	if _, err := ts.Review(ctx, f.Key, ReviewRequest{Action: domain.ActionResolve}); err != nil {
		t.Fatal(err)
	}
	spike := ts.byRule(t, "anomaly.spike", "")
	if _, err := ts.Review(ctx, spike.Key, ReviewRequest{Action: domain.ActionResolve}); err != nil {
		t.Fatal(err)
	}
	ts.clock = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	ts.analyze(t)
	m := ts.byRule(t, savings.RuleGPUUtilization, "gpu-node-1").Savings.Measured
	if m == nil || m.Status != savings.MeasuredNotMeasurable || m.Reason != "prod-main has no data on 23 days of the before window." {
		t.Fatalf("got %+v", m)
	}
	if s := ts.byRule(t, "anomaly.spike", "").Savings; s != nil {
		t.Fatalf("an anomaly got savings %+v", s)
	}
}

// An optimization rule did not examine a resource that it omitted, so the finding keeps its detection state.
func TestOmittedResourceKeepsItsFinding(t *testing.T) {
	ts := newTestService(t)
	rule := fakeRule{id: "optimize.fake", kind: domain.RuleContinuous, version: "1.0"}
	ts.rules = []detection.Rule{rule}
	s := domain.Scope{
		Filters: []domain.Filter{
			{Dimension: domain.DimensionProvider, Values: []string{"AWS"}},
			{Dimension: domain.DimensionBillingAccount, Values: []string{"prod"}},
			{Dimension: domain.DimensionResource, Values: []string{"i-1"}},
		},
		Currencies: []domain.Currency{"USD"},
	}
	found := detection.Finding{
		Scope: s, Title: "Server i-1 may be idle", Impact: domain.MustMoney("10", "USD"), ImpactLabel: domain.ImpactPotentialSavings,
		Confidence: domain.ConfidenceHigh, Risk: domain.RiskMedium, MissingData: []string{},
	}
	ref := domain.MustDate("2026-10-08")
	save := func(res detection.Result) {
		t.Helper()
		ts.clock = ts.clock.Add(time.Hour)
		res.Status = domain.RuleEvaluated
		if _, err := ts.save(context.Background(), testRun(ref), []detection.Outcome{{Rule: rule, Params: detection.Params{}, Result: res}}); err != nil {
			t.Fatal(err)
		}
	}
	save(detection.Result{Findings: []detection.Finding{found}, Examined: []string{savings.ResourceKey(found.Scope)}})
	save(detection.Result{Examined: []string{savings.AnyAccountKey("i-2")}})
	if f := ts.only(t, domain.TabOpen); f.DetectionState != domain.DetectionActive {
		t.Fatalf("a resource that the rule did not examine: got %+v", f)
	}
	save(detection.Result{Examined: []string{savings.AnyAccountKey("i-1")}})
	if f := ts.only(t, domain.TabEnded); f.DetectionState != domain.DetectionNoLongerDetected {
		t.Fatalf("an examined resource: got %+v", f)
	}
}

func TestTotalsCountOnlyOpenActiveFindings(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	before := ts.list(t, domain.TabOpen).SavingsTotals
	f := ts.byRule(t, savings.RuleUnattachedStorage, "vol-orphan-1")
	if _, err := ts.Review(ctx, f.Key, ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissNotRelevant}); err != nil {
		t.Fatal(err)
	}
	after := ts.list(t, domain.TabOpen).SavingsTotals
	if before[0].Currency != "USD" || after[0].Counted != before[0].Counted-1 ||
		before[0].Low.Sub(after[0].Low).CmpTo(*f.Savings.Estimate.Low) != 0 {
		t.Fatalf("before %+v, after %+v", before, after)
	}
}

// A run that did not know a rule of this version asks for a new run. A workspace with no run does not.
func TestHasNewRules(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	if added, err := ts.HasNewRules(ctx); err != nil || added {
		t.Fatalf("after a run with all rules: got %t %v", added, err)
	}
	ts.rules = append(slices.Clone(ts.rules), newRule{})
	if added, err := ts.HasNewRules(ctx); err != nil || !added {
		t.Fatalf("with a new rule: got %t %v", added, err)
	}
	empty := newTestService(t)
	if added, err := empty.HasNewRules(ctx); err != nil || added {
		t.Fatalf("with no run: got %t %v", added, err)
	}
}

// newRule is a rule that no earlier run knew.
type newRule struct{ detection.Rule }

func (newRule) ID() string { return "anomaly.new_in_this_version" }

// oldVersion is a rule of an earlier tool version. It has no next steps that use the estimate.
type oldVersion struct{ detection.Rule }

func (oldVersion) Version() string { return "0.9" }

// After an upgrade that changes a rule version, one run fills the next steps of a finding with an override again.
func TestNewRuleVersionFillsTheStepsAgain(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	workload := "prod-eks/shop/deployment/checkout"
	current := ts.rules
	ts.rules = slices.Clone(current)
	i := slices.IndexFunc(ts.rules, func(r detection.Rule) bool { return r.ID() == savings.RuleK8sRequests })
	ts.rules[i] = oldVersion{ts.rules[i]}
	ts.analyze(t)
	f := ts.byRule(t, savings.RuleK8sRequests, workload)
	if _, err := ts.ChangeAssumption(ctx, f.Key, savings.Headroom, ptr("40")); err != nil {
		t.Fatal(err)
	}
	want := "Set the CPU request of each pod of checkout to about 35 % of its current value."
	if got := ts.byRule(t, savings.RuleK8sRequests, workload).NextSteps.Change[0]; got == want {
		t.Fatalf("the old version must keep the old step, got %q", got)
	}
	ts.rules = current
	if added, err := ts.HasNewRules(ctx); err != nil || !added {
		t.Fatalf("with a new rule version: got %t %v", added, err)
	}
	ts.analyze(t)
	if got := ts.byRule(t, savings.RuleK8sRequests, workload).NextSteps.Change[0]; got != want {
		t.Fatalf("got step %q, want %q", got, want)
	}
	if added, err := ts.HasNewRules(ctx); err != nil || added {
		t.Fatalf("after the run: got %t %v", added, err)
	}
}

// The savings total uses the filters of the list, so it matches the shown findings.
func TestTotalsUseTheFiltersOfTheList(t *testing.T) {
	ts := sampleService(t)
	all := ts.list(t, domain.TabOpen)
	high, err := ts.List(context.Background(), Filter{Tab: domain.TabOpen, MinConfidence: domain.ConfidenceHigh})
	if err != nil {
		t.Fatal(err)
	}
	increases, err := ts.List(context.Background(), Filter{Tab: domain.TabOpen, Type: domain.FindingAnomaly})
	if err != nil {
		t.Fatal(err)
	}
	want := Totals(slices.DeleteFunc(slices.Clone(all.Findings), func(f storage.Finding) bool { return f.Confidence != domain.ConfidenceHigh }))
	if !all.HasSavings || !increases.HasSavings || len(increases.SavingsTotals) != 0 {
		t.Fatalf("all %+v, increases %+v", all.SavingsTotals, increases.SavingsTotals)
	}
	usd := func(totals []savings.Total) savings.Total {
		i := slices.IndexFunc(totals, func(x savings.Total) bool { return x.Currency == "USD" })
		if i < 0 {
			t.Fatalf("no USD total in %+v", totals)
		}
		return totals[i]
	}
	if got := usd(high.SavingsTotals); got.Counted != usd(want).Counted || got.Low.CmpTo(usd(want).Low) != 0 || got.Counted >= usd(all.SavingsTotals).Counted {
		t.Fatalf("high %+v, want %+v, all %+v", high.SavingsTotals, want, all.SavingsTotals)
	}
}

// A resolved anomaly of the same resource is a caveat of the measured savings.
func TestResolvedAnomalyOfTheResourceIsACaveat(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	logs := ts.byRule(t, savings.RuleLogRetention, "logs-archive")
	growth := ts.byRule(t, "anomaly.sustained_growth", "logs-archive")
	ts.clock = time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	if _, err := ts.Review(ctx, logs.Key, ReviewRequest{Action: domain.ActionResolve}); err != nil {
		t.Fatal(err)
	}
	ts.clock = time.Date(2026, 8, 5, 10, 0, 0, 0, time.UTC)
	if _, err := ts.Review(ctx, growth.Key, ReviewRequest{Action: domain.ActionResolve}); err != nil {
		t.Fatal(err)
	}
	ts.clock = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	ts.analyze(t)
	m := ts.byRule(t, savings.RuleLogRetention, "logs-archive").Savings.Measured
	if m == nil || !strings.Contains(strings.Join(m.Caveats, " "), "Another finding of logs-archive was resolved on Aug 5, 2026.") {
		t.Fatalf("got %+v", m)
	}
}

// optimize.oversized omits the resources that the limits of optimize.idle_compute match, also when that rule is off.
func TestOversizedUsesTheIdleLimitsOfTheSettings(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	for _, enabled := range []bool{true, false} {
		set := detection.Setting{Enabled: enabled, Params: detection.Params{
			"cpu_p95_limit": domain.DecimalOf(25), "cpu_max_limit": domain.DecimalOf(50), "memory_p95_limit": domain.DecimalOf(40),
		}}
		if _, err := ts.UpdateRule(ctx, savings.RuleIdleCompute, set); err != nil {
			t.Fatal(err)
		}
		ts.analyze(t)
		all, err := ts.store.Findings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var active []string
		for _, f := range all {
			if scopeValue(f.Scope, domain.DimensionResource) == "i-web-2" && f.DetectionState == domain.DetectionActive {
				active = append(active, f.RuleID)
			}
		}
		// With the idle rule off, its finding keeps its state, and the oversized rule still omits i-web-2.
		if len(active) != 1 || active[0] != savings.RuleIdleCompute {
			t.Fatalf("enabled %v: got active findings %v on i-web-2", enabled, active)
		}
	}
}

// A resource whose metrics lost their link to the bill cannot be examined, so its finding keeps its state.
func TestUnlinkedAliasKeepsTheFinding(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	if _, err := ts.store.DB().ExecContext(ctx, `UPDATE resource_identity SET billing_resource_id = NULL, match_method = 'none_manual'
		WHERE alias = 'i-web-2:9100'`); err != nil {
		t.Fatal(err)
	}
	ts.analyze(t)
	if f := ts.byRule(t, savings.RuleOversized, "i-web-2"); f.DetectionState != domain.DetectionActive {
		t.Fatalf("got %+v", f)
	}
	runs, err := ts.Runs(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs[0].Rules {
		if r.RuleID == savings.RuleOversized && !slices.Contains(r.Notes, "The rule could not examine i-web-2, so its finding keeps its state.") {
			t.Fatalf("got notes %v", r.Notes)
		}
	}
}

// A change of the idle limits that ends an oversized finding ends it with the flag ended_by_limits.
func TestIdleLimitsEndOversizedFindingsByLimits(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	set := detection.Setting{Enabled: true, Params: detection.Params{
		"cpu_p95_limit": domain.DecimalOf(25), "cpu_max_limit": domain.DecimalOf(50), "memory_p95_limit": domain.DecimalOf(40),
	}}
	if _, err := ts.UpdateRule(ctx, savings.RuleIdleCompute, set); err != nil {
		t.Fatal(err)
	}
	ts.analyze(t)
	f := ts.byRule(t, savings.RuleOversized, "i-web-2")
	if f.DetectionState != domain.DetectionNoLongerDetected || !f.EndedByLimits {
		t.Fatalf("got %s, ended by limits %v", f.DetectionState, f.EndedByLimits)
	}
}

// Only the idle limits that decide the omission are limits of optimize.oversized. A change of the idle minimum savings ends nothing.
func TestIdleMinimumSavingsDoesNotChangeOversized(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	if _, err := ts.UpdateRule(ctx, savings.RuleIdleCompute, detection.Setting{Enabled: true, Params: detection.Params{"min_savings": domain.DecimalOf(1)}}); err != nil {
		t.Fatal(err)
	}
	ts.analyze(t)
	f := ts.byRule(t, savings.RuleOversized, "i-web-2")
	if f.DetectionState != domain.DetectionActive || f.EndedByLimits {
		t.Fatalf("got %+v", f)
	}
	if _, ok := f.Params["optimize.idle_compute.min_savings"]; ok {
		t.Fatalf("got params %v", f.Params)
	}
	if _, ok := f.Params["optimize.idle_compute.cpu_p95_limit"]; !ok {
		t.Fatalf("got params %v", f.Params)
	}
}

// The omission of a resource in one account does not hold the finding of the same resource in another account.
func TestOmissionIsForOneAccount(t *testing.T) {
	ts := newTestService(t)
	rule := fakeRule{id: "optimize.fake", kind: domain.RuleContinuous, version: "1.0"}
	ts.rules = []detection.Rule{rule}
	inAccount := func(account string) detection.Finding {
		return detection.Finding{
			Scope: domain.Scope{Filters: []domain.Filter{
				{Dimension: domain.DimensionProvider, Values: []string{"AWS"}},
				{Dimension: domain.DimensionBillingAccount, Values: []string{account}},
				{Dimension: domain.DimensionResource, Values: []string{"i-1"}},
			}, Currencies: []domain.Currency{"USD"}},
			Title: "Server i-1 may be idle in " + account, Impact: domain.MustMoney("10", "USD"), ImpactLabel: domain.ImpactPotentialSavings,
			Confidence: domain.ConfidenceHigh, Risk: domain.RiskMedium, MissingData: []string{},
		}
	}
	a, b := inAccount("a"), inAccount("b")
	ref := domain.MustDate("2026-10-08")
	save := func(res detection.Result) storage.AnalysisRun {
		t.Helper()
		ts.clock = ts.clock.Add(time.Hour)
		res.Status = domain.RuleEvaluated
		run, err := ts.save(context.Background(), testRun(ref), []detection.Outcome{{Rule: rule, Params: detection.Params{}, Result: res}})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	save(detection.Result{Findings: []detection.Finding{a, b}, Examined: []string{savings.ResourceKey(a.Scope), savings.ResourceKey(b.Scope)}})
	// Account a has no cost now, so the rule examined it. The rule omitted account b.
	run := save(detection.Result{Examined: []string{savings.ResourceKey(a.Scope)}})
	states := map[string]domain.DetectionState{}
	all, err := ts.store.Findings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		states[f.Title] = f.DetectionState
	}
	if states[a.Title] != domain.DetectionNoLongerDetected || states[b.Title] != domain.DetectionActive {
		t.Fatalf("got %v", states)
	}
	if notes := run.Rules[0].Notes; len(notes) != 1 || notes[0] != "The rule could not examine i-1, so its finding keeps its state." {
		t.Fatalf("got notes %v", notes)
	}
}

// The note about a resource that the rule could not examine uses its short name, the same as the other notes.
func TestKeptNoteUsesTheShortName(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	workload := "prod-eks/shop/deployment/checkout"
	if f := ts.byRule(t, savings.RuleK8sRequests, workload); f.DetectionState != domain.DetectionActive {
		t.Fatalf("got %+v", f)
	}
	if _, err := ts.store.DB().ExecContext(ctx, `UPDATE resource_identity SET billing_resource_id = NULL, match_method = 'none_manual'
		WHERE billing_resource_id = ?`, workload); err != nil {
		t.Fatal(err)
	}
	ts.analyze(t)
	runs, err := ts.Runs(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs[0].Rules {
		if r.RuleID == savings.RuleK8sRequests && !slices.Contains(r.Notes, "The rule could not examine checkout, so its finding keeps its state.") {
			t.Fatalf("got notes %v", r.Notes)
		}
	}
}

// The steps "Set the request" use the headroom of the estimate, also after an override and a later run.
func TestHeadroomOverrideChangesTheSteps(t *testing.T) {
	ts := sampleService(t)
	ctx := context.Background()
	workload := "prod-eks/shop/deployment/checkout"
	f := ts.byRule(t, savings.RuleK8sRequests, workload)
	check := func(cpu, memory string) {
		t.Helper()
		want := []string{
			"Set the CPU request of each pod of checkout to about " + cpu + " of its current value.",
			"Set the memory request of each pod of checkout to about " + memory + " of its current value.",
		}
		if got := ts.byRule(t, savings.RuleK8sRequests, workload).NextSteps.Change; !slices.Equal(got[:2], want) {
			t.Fatalf("got steps %q, want %q", got, want)
		}
	}
	check("33 %", "52 %")
	for _, c := range []struct{ headroom, cpu, memory string }{{"40", "35 %", "56 %"}, {"0", "25 %", "40 %"}, {"100", "50 %", "80 %"}} {
		if _, err := ts.ChangeAssumption(ctx, f.Key, savings.Headroom, ptr(c.headroom)); err != nil {
			t.Fatal(err)
		}
		check(c.cpu, c.memory)
	}
	ts.analyze(t)
	check("50 %", "80 %")
	if _, err := ts.ChangeAssumption(ctx, f.Key, savings.Headroom, nil); err != nil {
		t.Fatal(err)
	}
	check("33 %", "52 %")
}
