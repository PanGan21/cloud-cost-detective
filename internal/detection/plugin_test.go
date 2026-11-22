package detection

import (
	"context"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// pluginFake is a plugin rule that gives one finding with the impact.
type pluginFake struct {
	fakeRule
	impact string
}

func (pluginFake) PluginOff() (string, bool) { return "", false }

func (r pluginFake) Evaluate(_ context.Context, _ RuleContext) (Result, error) {
	d := domain.MustDate("2026-09-01")
	scope := domain.Scope{Filters: []domain.Filter{{Dimension: domain.DimensionProvider, Values: []string{"AWS"}}}}
	f := Finding{Scope: scope, Title: "Big", EventStart: &d, EventEnd: &d, Impact: domain.Money{Amount: domain.MustDecimal(r.impact), Currency: "USD"}}
	return Result{Status: domain.RuleEvaluated, Findings: []Finding{f}}, nil
}

// A plugin rule whose number does not fit DECIMAL(38, 10) fails alone. The other rules of the run continue.
func TestPluginRuleWithATooLargeNumberFailsAlone(t *testing.T) {
	big := pluginFake{fakeRule: fakeRule{id: "custom.big"}, impact: "1000000000000000000000000000000"}
	small := pluginFake{fakeRule: fakeRule{id: "custom.small"}, impact: "9999999999999999999999999999.9"}
	settings := map[string]Setting{big.id: {Enabled: true}, small.id: {Enabled: true}}
	out, err := Run(context.Background(), []Rule{big, small}, settings, RuleContext{}, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if r := out[0].Result; r.Status != domain.RuleFailed || r.Reason != "The rule gave a result that is not valid: finding 1 has a number that is too large." {
		t.Errorf("custom.big: got %s %q", r.Status, r.Reason)
	}
	if r := out[1].Result; r.Status != domain.RuleEvaluated || len(r.Findings) != 1 {
		t.Errorf("custom.small: got %s %q", r.Status, r.Reason)
	}
}
