package detection

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Outcome is the result of one rule in one analysis run, with the parameter values that it used.
type Outcome struct {
	Rule   Rule
	Params Params
	Result Result
}

// Run evaluates the rules that are on, in rule ID order. A rule that is off
// gets the status turned_off. A rule whose data is not available gets the
// status missing_data and does not run. A finding that a finding of another
// rule already shows is left out. progress receives the number of rules
// done, the total, and the name of the next rule.
func Run(ctx context.Context, rules []Rule, settings map[string]Setting, rc RuleContext, progress func(done, total int, name string)) ([]Outcome, error) {
	sorted := slices.SortedFunc(slices.Values(rules), func(a, b Rule) int { return strings.Compare(a.ID(), b.ID()) })
	total := 0
	for _, r := range sorted {
		if settings[r.ID()].Enabled {
			total++
		}
	}
	out := make([]Outcome, 0, len(sorted))
	done := 0
	for _, r := range sorted {
		params := Values(r, settings[r.ID()])
		if !settings[r.ID()].Enabled {
			out = append(out, Outcome{Rule: r, Params: params, Result: Result{Status: domain.RuleTurnedOff, Reason: turnedOffText}})
			continue
		}
		progress(done, total, r.Name())
		done++
		res, err := evaluate(ctx, r, rc, params)
		if err != nil {
			return nil, err
		}
		out = append(out, Outcome{Rule: r, Params: params, Result: res})
	}
	if err := dropSameEvents(out); err != nil {
		return nil, err
	}
	return out, nil
}

func evaluate(ctx context.Context, r Rule, rc RuleContext, params Params) (Result, error) {
	var missing []domain.DataNeed
	for _, n := range r.Requires() {
		if !slices.Contains(rc.Available, n) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return Result{Status: domain.RuleMissingData, Needs: missing, Reason: needsText(missing)}, nil
	}
	rc.Params = params
	res, err := r.Evaluate(ctx, rc)
	if err != nil {
		return Result{}, fmt.Errorf("rule %s: %w", r.ID(), err)
	}
	if res.Status == domain.RuleEvaluated && r.Kind() == domain.RuleEvent {
		for _, f := range res.Findings {
			if f.EventStart == nil || f.EventEnd == nil {
				return Result{}, fmt.Errorf("rule %s made the finding %q with no event dates", r.ID(), f.Title)
			}
		}
	}
	return res, nil
}

// dropSameEvents leaves out each event finding that shares a day with a
// finding of its SameEventAs in the run.
func dropSameEvents(out []Outcome) error {
	events := map[string][]domain.Period{}
	for _, o := range out {
		for _, f := range o.Result.Findings {
			if f.EventStart == nil || f.EventEnd == nil {
				continue
			}
			k, err := refKey(Ref{RuleID: o.Rule.ID(), Scope: f.Scope})
			if err != nil {
				return err
			}
			events[k] = append(events[k], domain.Period{From: *f.EventStart, To: *f.EventEnd})
		}
	}
	for i := range out {
		var kept []Finding
		for _, f := range out[i].Result.Findings {
			same, err := sameEvent(f, events)
			if err != nil {
				return err
			}
			if !same {
				kept = append(kept, f)
			}
		}
		out[i].Result.Findings = kept
	}
	return nil
}

// sameEvent reports whether a finding of SameEventAs shares a day with the event of f.
func sameEvent(f Finding, events map[string][]domain.Period) (bool, error) {
	if f.EventStart == nil || f.EventEnd == nil {
		return false, nil
	}
	for _, r := range f.SameEventAs {
		k, err := refKey(r)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(events[k], func(p domain.Period) bool {
			return p.From.Compare(*f.EventEnd) <= 0 && f.EventStart.Compare(p.To) <= 0
		}) {
			return true, nil
		}
	}
	return false, nil
}

func refKey(r Ref) (string, error) {
	key, err := domain.ScopeKey(r.Scope)
	if err != nil {
		return "", fmt.Errorf("rule %s: %w", r.RuleID, err)
	}
	return r.RuleID + " " + key, nil
}

var needWords = map[domain.DataNeed]string{
	domain.NeedCostDaily:        "billing data",
	domain.NeedConsumedQuantity: "usage quantities (the ConsumedQuantity column)",
	domain.NeedHourlyCost:       "hourly cost data",
	domain.NeedSchedule:         "a schedule of working hours",
}

func needsText(needs []domain.DataNeed) string {
	words := make([]string, len(needs))
	for i, n := range needs {
		words[i] = needWords[n]
	}
	if len(words) == 1 {
		return "Needs " + words[0] + "."
	}
	return "Needs " + strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1] + "."
}

const turnedOffText = "Turned off in Settings."

func notEnoughHistoryText(have, need int) string {
	return fmt.Sprintf("Needs %d days of history. You have %d.", need, have)
}
