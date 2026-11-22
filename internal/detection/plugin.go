package detection

import (
	"fmt"
	"log/slog"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// InvalidResult starts the reason of a plugin rule whose result is not valid (section 5.11.7).
const InvalidResult = "The rule gave a result that is not valid: "

// maxNumber is 10^28. A number of DECIMAL(38, 10), the type of the money columns, has at most 28 digits before the
// decimal point.
var maxNumber = domain.MustDecimal("10000000000000000000000000000")

// Fits reports whether a number fits DECIMAL(38, 10).
func Fits(d domain.Decimal) bool { return d.AbsValue().CmpTo(maxNumber) < 0 }

// valueFits reports whether each number of an observed value fits DECIMAL(38, 10).
func valueFits(v domain.ObservedValue) bool {
	return (v.Money == nil || Fits(v.Money.Amount)) && (v.Number == nil || Fits(*v.Number))
}

// checkPluginResult is the last check of the result of a plugin rule before the save. The adapters of the plugin
// rules check each value with a text for the author. This check makes sure that a result that the save refuses
// gives the status failed and does not stop the analysis run (section 5.11.4, runner).
func checkPluginResult(r Rule, res Result) Result {
	check := pluginCheck(r, res.Findings)
	if check == "" {
		return res
	}
	slog.Warn("plugin rule failed", "rule", r.ID(), "version", r.Version(), "error", check)
	return Result{Status: domain.RuleFailed, Reason: InvalidResult + check + "."}
}

// pluginCheck returns the first check that the findings fail, as a lowercase text with no period, or "".
func pluginCheck(r Rule, findings []Finding) string {
	keys := map[string]bool{}
	for i, f := range findings {
		n := i + 1
		scopeKey, err := domain.ScopeKey(f.Scope)
		if err != nil {
			return fmt.Sprintf("finding %d has a scope that is not valid", n)
		}
		var start domain.Date
		if r.Kind() == domain.RuleEvent {
			if f.EventStart == nil || f.EventEnd == nil {
				return fmt.Sprintf("finding %d has no event_start or event_end", n)
			}
			start = *f.EventStart
		}
		key, err := domain.FindingKey(r.ID(), r.Kind(), scopeKey, start)
		if err != nil || keys[key] {
			return fmt.Sprintf("finding %d has the same scope as another finding", n)
		}
		keys[key] = true
		if !FindingFits(f) {
			return fmt.Sprintf("finding %d has a number that is too large", n)
		}
	}
	return ""
}

// FindingFits reports whether each number of a finding fits DECIMAL(38, 10).
func FindingFits(f Finding) bool {
	o := f.Observation
	values := []*domain.ObservedValue{&o.Observed, o.Baseline, o.Difference, o.ChartLimit, o.Limit}
	for i := range f.Evidence {
		values = append(values, &f.Evidence[i].Value, f.Evidence[i].Previous)
	}
	for _, v := range values {
		if v != nil && !valueFits(*v) {
			return false
		}
	}
	return Fits(f.Impact.Amount) && (o.ChangeRatio == nil || Fits(*o.ChangeRatio)) &&
		(o.ChartBaseline == nil || Fits(o.ChartBaseline.Amount))
}
