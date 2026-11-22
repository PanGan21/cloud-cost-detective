package detection

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// fakeRule finds one event, or evaluates with no event dates when broken is true.
type fakeRule struct {
	id     string
	needs  []domain.DataNeed
	broken bool
}

func (r fakeRule) ID() string                  { return r.id }
func (fakeRule) Version() string               { return "1.0" }
func (fakeRule) Kind() domain.RuleKind         { return domain.RuleEvent }
func (fakeRule) Name() string                  { return "Fake" }
func (fakeRule) Description() string           { return "A rule for tests." }
func (r fakeRule) Requires() []domain.DataNeed { return r.needs }
func (fakeRule) DefaultParams() []Param {
	lo, hi := domain.MustDecimal("1"), domain.MustDecimal("10")
	return []Param{
		{Name: "min_z", Label: "Minimum score", Unit: domain.ParamNumber, Default: domain.MustDecimal("3.5"), Min: &lo, Max: &hi},
		{Name: "min_history_days", Label: "Minimum history", Unit: domain.ParamDays, Default: domain.MustDecimal("14"), Min: &lo},
	}
}

func (r fakeRule) Evaluate(_ context.Context, rc RuleContext) (Result, error) {
	f := Finding{Title: "Found with min_z " + rc.Params["min_z"].String()}
	if !r.broken {
		d := domain.MustDate("2026-09-01")
		f.EventStart, f.EventEnd = &d, &d
	}
	return Result{Status: domain.RuleEvaluated, Findings: []Finding{f}}, nil
}

func TestSettingsUseDefaultsAndUserValues(t *testing.T) {
	r := fakeRule{id: "anomaly.fake"}
	stored := map[string]json.RawMessage{SettingKey(r.id): json.RawMessage(`{"enabled":false,"params":{"min_z":"5","gone":"1"}}`)}
	settings, err := LoadSettings([]Rule{r, fakeRule{id: "anomaly.other"}}, stored)
	if err != nil {
		t.Fatal(err)
	}
	if settings["anomaly.fake"].Enabled || !settings["anomaly.other"].Enabled {
		t.Fatalf("got %+v", settings)
	}
	v := Values(r, settings["anomaly.fake"])
	if len(v) != 2 || v["min_z"].String() != "5" || v["min_history_days"].String() != "14" {
		t.Fatalf("got %v", v)
	}
	if _, err := LoadSettings([]Rule{r}, map[string]json.RawMessage{SettingKey(r.id): json.RawMessage(`[]`)}); err == nil {
		t.Fatal("a setting that is not an object must fail")
	}
}

// A stored value from an earlier version can be outside the current range.
func TestSettingsLeaveOutStoredValuesThatAreNoLongerValid(t *testing.T) {
	r := fakeRule{id: "anomaly.fake"}
	stored := map[string]json.RawMessage{SettingKey(r.id): json.RawMessage(`{"enabled":true,"params":{"min_z":"0.5","min_history_days":"2.5"}}`)}
	settings, err := LoadSettings([]Rule{r}, stored)
	if err != nil {
		t.Fatal(err)
	}
	if s := settings[r.id]; len(s.Params) != 0 || ValidateParams(r, s.Params) != nil {
		t.Fatalf("got %+v", s)
	}
	if v := Values(r, settings[r.id]); v["min_z"].String() != "3.5" || v["min_history_days"].String() != "14" {
		t.Fatalf("got %v", v)
	}
}

func TestValidateParams(t *testing.T) {
	r := fakeRule{id: "anomaly.fake"}
	if err := ValidateParams(r, Params{"min_z": domain.MustDecimal("10"), "min_history_days": domain.MustDecimal("30")}); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]Params{
		"unknown":        {"nope": domain.MustDecimal("1")},
		"below min":      {"min_z": domain.MustDecimal("0.5")},
		"above max":      {"min_z": domain.MustDecimal("10.1")},
		"days not whole": {"min_history_days": domain.MustDecimal("14.5")},
	} {
		err := ValidateParams(r, p)
		e, ok := domain.AsError(err)
		if !ok || e.Kind != domain.KindInvalid || e.Fix == "" {
			t.Errorf("%s: got %v", name, err)
			continue
		}
		for _, v := range p {
			if strings.Contains(e.Detail, v.String()) {
				t.Errorf("%s: the error %q repeats the value", name, e.Detail)
			}
		}
	}
}

func TestRunSkipsRulesThatAreOffAndChecksTheData(t *testing.T) {
	rules := []Rule{
		fakeRule{id: "anomaly.b", needs: []domain.DataNeed{domain.NeedCostDaily}},
		fakeRule{id: "anomaly.a", needs: []domain.DataNeed{domain.NeedCostDaily, domain.NeedHourlyCost, domain.NeedSchedule}},
		fakeRule{id: "anomaly.c"},
	}
	settings := map[string]Setting{
		"anomaly.a": {Enabled: true}, "anomaly.b": {Enabled: true, Params: Params{"min_z": domain.MustDecimal("4")}}, "anomaly.c": {},
	}
	var steps []string
	out, err := Run(context.Background(), rules, settings, RuleContext{Available: []domain.DataNeed{domain.NeedCostDaily}},
		func(done, total int, name string) { steps = append(steps, name) })
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 || out[0].Rule.ID() != "anomaly.a" || out[1].Rule.ID() != "anomaly.b" || len(steps) != 2 {
		t.Fatalf("got %+v", out)
	}
	if c := out[2]; c.Rule.ID() != "anomaly.c" || c.Result.Status != domain.RuleTurnedOff || c.Result.Reason != "Off in Settings." {
		t.Fatalf("got %+v", c)
	}
	a := out[0].Result
	if a.Status != domain.RuleMissingData || len(a.Needs) != 2 || a.Reason != "Needs hourly cost data and a schedule of working hours." {
		t.Fatalf("got %+v", a)
	}
	b := out[1]
	if b.Result.Status != domain.RuleEvaluated || b.Params["min_z"].String() != "4" || b.Result.Findings[0].Title != "Found with min_z 4" {
		t.Fatalf("got %+v", b)
	}
}

func TestRunRejectsAnEventWithNoDates(t *testing.T) {
	_, err := Run(context.Background(), []Rule{fakeRule{id: "anomaly.a", broken: true}}, map[string]Setting{"anomaly.a": {Enabled: true}},
		RuleContext{}, func(int, int, string) {})
	if err == nil {
		t.Fatal("an event finding with no dates must fail")
	}
}

func TestNotEnoughHistory(t *testing.T) {
	r := NotEnoughHistory(9, 14)
	if r.Status != domain.RuleNotEnoughHistory || r.Reason != "Needs 14 days of history. You have 9." {
		t.Fatalf("got %+v", r)
	}
	rc := RuleContext{Accounts: []AccountCoverage{
		{FirstDate: domain.MustDate("2026-09-01"), ReferenceDate: domain.MustDate("2026-09-09")},
		{FirstDate: domain.MustDate("2026-08-01"), ReferenceDate: domain.MustDate("2026-08-05")},
	}}
	if rc.HistoryDays() != 9 {
		t.Fatalf("got %d history days", rc.HistoryDays())
	}
}

// The run omits a finding when its SameEventAs is in the run, whatever the order of the rules.
func TestDropSameEventsDoesNotDependOnTheOrder(t *testing.T) {
	day, later := domain.MustDate("2026-09-01"), domain.MustDate("2026-09-05")
	scope := func(service string) domain.Scope {
		return domain.Scope{Filters: []domain.Filter{{Dimension: domain.DimensionService, Values: []string{service}}}}
	}
	finding := func(service string, d *domain.Date, same ...Ref) Finding {
		return Finding{Title: service + " " + d.String(), Scope: scope(service), EventStart: d, EventEnd: d, SameEventAs: same}
	}
	spike := Outcome{Rule: fakeRule{id: "anomaly.spike"}, Result: Result{Findings: []Finding{finding("Compute", &day)}}}
	ref := Ref{RuleID: "anomaly.spike", Scope: scope("Compute")}
	usage := Outcome{Rule: fakeRule{id: "anomaly.usage"}, Result: Result{Findings: []Finding{
		finding("vm-4", &day, ref), finding("vm-4", &later, ref),
	}}}
	for name, out := range map[string][]Outcome{
		"spike first": {spike, usage},
		"usage first": {usage, spike},
	} {
		out = slices.Clone(out)
		if err := dropSameEvents(out); err != nil {
			t.Fatal(err)
		}
		var titles, same []string
		for _, o := range out {
			for _, f := range o.Result.Findings {
				titles = append(titles, f.Title)
			}
			for _, f := range o.SameEvent {
				same = append(same, f.Title)
			}
		}
		slices.Sort(titles)
		if want := []string{"Compute 2026-09-01", "vm-4 2026-09-05"}; !slices.Equal(titles, want) {
			t.Errorf("%s: got %v, want %v", name, titles, want)
		}
		if want := []string{"vm-4 2026-09-01"}; !slices.Equal(same, want) {
			t.Errorf("%s: got left out %v, want %v", name, same, want)
		}
	}
}
