package sample

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

type expectedFinding struct {
	Scenario   string                     `yaml:"scenario"`
	Rule       string                     `yaml:"rule"`
	Scope      map[string]string          `yaml:"scope"`
	Currency   string                     `yaml:"currency"`
	Event      *struct{ From, To string } `yaml:"event"`
	Impact     string                     `yaml:"impact"`
	FirstDate  string                     `yaml:"first_date"`
	RateBefore string                     `yaml:"rate_before"`
	RateAfter  string                     `yaml:"rate_after"`
	Needs      []string                   `yaml:"needs"`
	Title      string                     `yaml:"title"`
	Confidence string                     `yaml:"confidence"`
	Savings    *struct {
		Low      string `yaml:"low"`
		Expected string `yaml:"expected"`
		High     string `yaml:"high"`
	} `yaml:"savings"`
}

type expectations struct {
	DataSet struct {
		ReferenceDate string `yaml:"reference_date"`
	} `yaml:"data_set"`
	Expected    []expectedFinding `yaml:"expected"`
	NotExpected []struct {
		Scenario string         `yaml:"scenario"`
		Date     string         `yaml:"date"`
		Dates    []string       `yaml:"dates"`
		Scope    map[string]any `yaml:"scope"`
	} `yaml:"not_expected"`
}

func readExpectations(t *testing.T) expectations {
	t.Helper()
	data, err := os.ReadFile("testdata/expected_findings.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var e expectations
	if err := yaml.Unmarshal(data, &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// analyze imports the sample and runs all rules.
func analyze(t *testing.T) (storage.AnalysisRun, []storage.Finding) {
	t.Helper()
	w := importSample(t)
	run, err := findings.New(w.store, w.an, rules.All(), "test").Analyze(context.Background(), "", func(int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	all, err := w.store.Findings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return run, all
}

// scopeValue returns the value of a dimension filter, or "" when the scope has no such filter.
func scopeValue(s domain.Scope, d domain.Dimension) string {
	for _, f := range s.Filters {
		if f.Dimension == d && len(f.Values) == 1 {
			return f.Values[0]
		}
	}
	return ""
}

// sameScope reports whether the finding has exactly the dimensions of the expected scope, besides the provider.
func sameScope(s domain.Scope, want map[string]string) bool {
	for _, f := range s.Filters {
		if f.Dimension == domain.DimensionProvider {
			continue
		}
		if v, ok := want[string(f.Dimension)]; !ok || len(f.Values) != 1 || f.Values[0] != v {
			return false
		}
	}
	return len(s.Filters) == len(want)+1
}

func TestSampleFindingsMatchTheExpectations(t *testing.T) {
	exp := readExpectations(t)
	run, all := analyze(t)
	if run.ReferenceDate.String() != exp.DataSet.ReferenceDate {
		t.Fatalf("got reference date %s, want %s", run.ReferenceDate, exp.DataSet.ReferenceDate)
	}
	status := map[string]domain.RuleStatus{}
	for _, r := range run.Rules {
		status[r.RuleID] = r.Status
	}
	matched := map[string]bool{}
	for _, e := range exp.Expected {
		if len(e.Needs) > 0 {
			if status[e.Rule] != domain.RuleMissingData {
				t.Errorf("%s: rule %s has status %s, want missing_data", e.Scenario, e.Rule, status[e.Rule])
			}
			continue
		}
		i := slices.IndexFunc(all, func(f storage.Finding) bool {
			return f.RuleID == e.Rule && sameScope(f.Scope, e.Scope) && string(f.Impact.Currency) == e.Currency
		})
		if i < 0 {
			t.Errorf("%s: no finding of %s for %v", e.Scenario, e.Rule, e.Scope)
			continue
		}
		f := all[i]
		matched[f.Key] = true
		checkExpected(t, e, f)
	}
	// Each planted scenario makes one finding, so an event never shows twice.
	for _, f := range all {
		if !matched[f.Key] {
			t.Errorf("unexpected finding: %s (%s)", f.Title, f.RuleID)
		}
	}
}

func checkExpected(t *testing.T, e expectedFinding, f storage.Finding) {
	t.Helper()
	if e.Event != nil && (f.EventStart.String() != e.Event.From || f.EventEnd.String() != e.Event.To) {
		t.Errorf("%s: got event %s to %s, want %s to %s", e.Scenario, f.EventStart, f.EventEnd, e.Event.From, e.Event.To)
	}
	if e.FirstDate != "" && f.EventStart.String() != e.FirstDate {
		t.Errorf("%s: got first date %s, want %s", e.Scenario, f.EventStart, e.FirstDate)
	}
	if e.Impact != "" && string(f.ImpactLabel) != e.Impact {
		t.Errorf("%s: got impact label %s, want %s", e.Scenario, f.ImpactLabel, e.Impact)
	}
	if e.RateBefore != "" && (f.Observation.Baseline.Number.Round(4).String() != e.RateBefore ||
		f.Observation.Observed.Number.Round(4).String() != e.RateAfter) {
		t.Errorf("%s: got rates %s and %s, want %s and %s", e.Scenario, f.Observation.Baseline.Number, f.Observation.Observed.Number,
			e.RateBefore, e.RateAfter)
	}
	if f.Status != domain.ReviewOpen || f.DetectionState != domain.DetectionActive || f.Impact.Amount.Sign() <= 0 {
		t.Errorf("%s: got %+v", e.Scenario, f)
	}
	// A title keeps a number and its percent sign together with a no-break space. The file uses spaces.
	if e.Title != "" && strings.ReplaceAll(f.Title, "\u00a0", " ") != e.Title {
		t.Errorf("%s: got title %q, want %q", e.Scenario, f.Title, e.Title)
	}
	if e.Confidence != "" && string(f.Confidence) != e.Confidence {
		t.Errorf("%s: got confidence %s, want %s: %v", e.Scenario, f.Confidence, e.Confidence, f.ConfidenceReasons)
	}
	checkSavings(t, e, f)
}

// checkSavings compares the savings range in the minor units of the currency.
// An optimization finding always has an estimate, and an anomaly never has one.
func checkSavings(t *testing.T, e expectedFinding, f storage.Finding) {
	t.Helper()
	optimize := strings.HasPrefix(e.Rule, "optimize.")
	if (f.Savings != nil) != optimize {
		t.Fatalf("%s: got savings %+v for rule %s", e.Scenario, f.Savings, e.Rule)
	}
	if e.Savings == nil {
		return
	}
	est := f.Savings.Estimate
	if !est.Estimated() {
		t.Fatalf("%s: no estimate: %s", e.Scenario, est.Formula)
	}
	units := f.Impact.Currency.MinorUnits()
	got := [3]string{est.Low.Round(units).String(), est.Expected.Round(units).String(), est.High.Round(units).String()}
	if got != [3]string{e.Savings.Low, e.Savings.Expected, e.Savings.High} || f.ImpactLabel != domain.ImpactPotentialSavings {
		t.Errorf("%s: got savings %v (%s), want %+v\n%s", e.Scenario, got, f.ImpactLabel, *e.Savings, est.Formula)
	}
	if f.Impact.Amount.CmpTo(*est.Expected) != 0 {
		t.Errorf("%s: impact %s is not the expected savings %s", e.Scenario, f.Impact.Amount, est.Expected)
	}
}

// covers reports whether the days of the finding include the date.
func covers(f storage.Finding, d domain.Date) bool {
	p := f.Observation.Period
	if f.EventStart != nil {
		p = domain.Period{From: *f.EventStart, To: *f.EventEnd}
	}
	return p.Contains(d)
}

func TestSampleNegativeScenariosMakeNoFinding(t *testing.T) {
	exp := readExpectations(t)
	run, all := analyze(t)
	for _, n := range exp.NotExpected {
		for _, f := range all {
			if n.Date != "" && covers(f, domain.MustDate(n.Date)) {
				t.Errorf("%s: finding %q covers %s", n.Scenario, f.Title, n.Date)
			}
			for _, d := range n.Dates {
				if covers(f, domain.MustDate(d)) || f.Observation.Period.To.Compare(*run.ReferenceDate) > 0 {
					t.Errorf("%s: finding %q uses the provisional day %s", n.Scenario, f.Title, d)
				}
			}
			service := scopeValue(f.Scope, domain.DimensionService)
			switch s := n.Scope["service"].(type) {
			case string:
				if service == s {
					t.Errorf("%s: got finding %q", n.Scenario, f.Title)
				}
			case []any:
				// The weekly pattern makes no finding. The planted spike of Data Transfer on Aug 26 is the only exception.
				if slices.Contains(s, any(service)) && !covers(f, SpikeDate) {
					t.Errorf("%s: got finding %q", n.Scenario, f.Title)
				}
			}
			if r, ok := n.Scope["resource"].(string); ok && scopeValue(f.Scope, domain.DimensionResource) == r {
				t.Errorf("%s: got finding %q", n.Scenario, f.Title)
			}
			if _, ok := n.Scope["billing_period_start"]; ok && service == "Data Transfer" && !covers(f, SpikeDate) {
				t.Errorf("%s: got finding %q", n.Scenario, f.Title)
			}
		}
	}
}

// The USD total has the node finding of i-web-2 and the workload finding of checkout, so it says that they can overlap.
func TestSampleSavingsTotalsSayThatNodeAndWorkloadSavingsOverlap(t *testing.T) {
	w := importSample(t)
	svc := findings.New(w.store, w.an, rules.All(), "test")
	if _, err := svc.Analyze(context.Background(), "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	l, err := svc.List(context.Background(), findings.Filter{Tab: domain.TabOpen})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.SavingsTotals) != 2 {
		t.Fatalf("got %+v", l.SavingsTotals)
	}
	for _, total := range l.SavingsTotals {
		if total.Overlap != (total.Currency == "USD") {
			t.Errorf("got %+v", total)
		}
	}
}

// A second run on the same data reproduces each finding with the same values.
func TestSampleAnalysisIsRepeatable(t *testing.T) {
	w := importSample(t)
	ctx := context.Background()
	keys := func() []string {
		svc := findings.New(w.store, w.an, rules.All(), "test")
		if _, err := svc.Analyze(ctx, "", func(int, string) {}); err != nil {
			t.Fatal(err)
		}
		all, err := w.store.Findings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range all {
			out = append(out, f.Key+" "+f.Title+" "+f.Impact.String()+" "+string(f.DetectionState))
		}
		return out
	}
	first, second := keys(), keys()
	if len(first) == 0 || !slices.Equal(first, second) {
		t.Fatalf("two runs differ:\n%v\n%v", first, second)
	}
}

// Each sentence of "Why it may matter" starts with a capital, so no sentence starts with a resource name.
func TestWhyItMattersSentencesStartWithACapital(t *testing.T) {
	_, all := analyze(t)
	for _, f := range all {
		for _, s := range strings.Split(f.WhyItMatters, ". ") {
			if r, _ := utf8.DecodeRuneInString(s); !unicode.IsUpper(r) {
				t.Errorf("%s: a sentence starts with %q: %q", f.RuleID, s, f.WhyItMatters)
			}
		}
	}
}
