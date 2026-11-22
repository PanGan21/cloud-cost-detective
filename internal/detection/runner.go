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
	// SameEvent holds the findings that the run omitted, because a finding
	// of another rule shows the same event (section 5.4.2).
	SameEvent []Finding
}

// Run evaluates the rules that are on, in rule ID order. A rule that is off
// gets the status turned_off. A rule whose data is not available gets the
// status missing_data and does not run. Run omits a finding when a finding of
// another rule already shows it. progress receives the number of rules done,
// the total, and the name of the next rule.
func Run(ctx context.Context, rules []Rule, settings map[string]Setting, rc RuleContext, progress func(done, total int, name string)) ([]Outcome, error) {
	sorted := slices.SortedFunc(slices.Values(rules), func(a, b Rule) int { return strings.Compare(a.ID(), b.ID()) })
	total := 0
	for _, r := range sorted {
		if _, off := pluginOff(r); !off && settings[r.ID()].Enabled {
			total++
		}
	}
	rc.RuleParams = make(map[string]Params, len(sorted))
	for _, r := range sorted {
		rc.RuleParams[r.ID()] = Values(r, settings[r.ID()])
	}
	out := make([]Outcome, 0, len(sorted))
	done := 0
	for _, r := range sorted {
		params := withReadLimits(r, Values(r, settings[r.ID()]), rc.RuleParams)
		if reason, off := pluginOff(r); off {
			out = append(out, Outcome{Rule: r, Params: params, Result: Result{Status: domain.RuleTurnedOff, Reason: reason}})
			continue
		}
		if !settings[r.ID()].Enabled {
			out = append(out, Outcome{Rule: r, Params: params, Result: Result{Status: domain.RuleTurnedOff, Reason: TurnedOffText}})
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

// PluginRule is a rule of a plugin (section 5.11). A plugin that is not on turns its rule off, with a reason that
// tells the user how to enable it.
type PluginRule interface {
	// PluginOff returns the reason, and false when the plugin is on.
	PluginOff() (string, bool)
}

func pluginOff(r Rule) (string, bool) {
	if p, ok := r.(PluginRule); ok {
		return p.PluginOff()
	}
	return "", false
}

// LimitsReader is a rule that also reads limits of other rules: the parameter names by rule ID. Those limits
// are part of its own limits, so that a change of them ends its findings with the flag ended_by_limits (section 5.6).
type LimitsReader interface {
	ReadsLimitsOf() map[string][]string
}

// withReadLimits adds the limits of the other rules that r reads, as "<rule ID>.<name>".
func withReadLimits(r Rule, params Params, all map[string]Params) Params {
	lr, ok := r.(LimitsReader)
	if !ok {
		return params
	}
	for id, names := range lr.ReadsLimitsOf() {
		for _, name := range names {
			if v, ok := all[id][name]; ok {
				params[id+"."+name] = v
			}
		}
	}
	return params
}

func evaluate(ctx context.Context, r Rule, rc RuleContext, params Params) (Result, error) {
	var missing []domain.DataNeed
	for _, n := range r.Requires() {
		if !slices.Contains(rc.Available, n) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return MissingData(r, missing), nil
	}
	rc.Params = params
	res, err := r.Evaluate(ctx, rc)
	if err != nil {
		return Result{}, fmt.Errorf("rule %s: %w", r.ID(), err)
	}
	if _, ok := r.(PluginRule); ok {
		res = checkPluginResult(r, res)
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

// dropSameEvents omits each event finding that shares a day with a
// finding of its SameEventAs in the run, and keeps it in SameEvent.
func dropSameEvents(out []Outcome) error {
	events := Events{}
	for _, o := range out {
		for _, f := range o.Result.Findings {
			if f.EventStart == nil || f.EventEnd == nil {
				continue
			}
			key, err := domain.ScopeKey(f.Scope)
			if err != nil {
				return fmt.Errorf("rule %s: %w", o.Rule.ID(), err)
			}
			events.Add(o.Rule.ID(), key, domain.Period{From: *f.EventStart, To: *f.EventEnd})
		}
	}
	for i := range out {
		if err := out[i].LeaveOut(events); err != nil {
			return err
		}
	}
	return nil
}

// LeaveOut moves each finding that an event in events already shows from
// the result to SameEvent.
func (o *Outcome) LeaveOut(events Events) error {
	var kept []Finding
	for _, f := range o.Result.Findings {
		same, err := events.Shows(f)
		if err != nil {
			return err
		}
		if same {
			o.SameEvent = append(o.SameEvent, f)
			continue
		}
		kept = append(kept, f)
	}
	o.Result.Findings = kept
	return nil
}

// Events holds the days of the event findings, by rule ID and scope key.
type Events map[string][]domain.Period

// Add adds the event of a finding of a rule.
func (e Events) Add(ruleID, scopeKey string, p domain.Period) {
	k := ruleID + " " + scopeKey
	e[k] = append(e[k], p)
}

// Shows reports whether an event of a finding of SameEventAs shares a day with the event of f.
func (e Events) Shows(f Finding) (bool, error) {
	if f.EventStart == nil || f.EventEnd == nil {
		return false, nil
	}
	for _, r := range f.SameEventAs {
		key, err := domain.ScopeKey(r.Scope)
		if err != nil {
			return false, fmt.Errorf("rule %s: %w", r.RuleID, err)
		}
		if slices.ContainsFunc(e[r.RuleID+" "+key], func(p domain.Period) bool {
			return p.From.Compare(*f.EventEnd) <= 0 && f.EventStart.Compare(p.To) <= 0
		}) {
			return true, nil
		}
	}
	return false, nil
}

var needWords = map[domain.DataNeed]string{
	domain.NeedCostDaily:        "billing data",
	domain.NeedConsumedQuantity: "usage quantities (the ConsumedQuantity column)",
	domain.NeedHourlyCost:       "hourly cost data",
	domain.NeedSchedule:         "a schedule of working hours",
	// The words of section 5.4.3, for plugin rules that need them.
	domain.NeedResourceID:      "billing data with resource IDs",
	domain.NeedInventory:       "an inventory file",
	domain.NeedMetricCPU:       "CPU metrics",
	domain.NeedMetricStorage:   "storage size metrics",
	domain.NeedMetricGPU:       "GPU metrics",
	domain.NeedMetricInference: "request or token metrics",
	domain.NeedIdentityLinks:   "metrics or inventory with a link to the bill",
	domain.NeedKubernetes:      "Kubernetes requests, usage, and allocated cost",
}

// optimizeNeedTexts are the reasons of the needs of the optimization rules (section 5.4.3, data needs).
var optimizeNeedTexts = map[domain.DataNeed]string{
	domain.NeedResourceID:      "Needs billing data with resource IDs.",
	domain.NeedInventory:       "Needs an inventory file.",
	domain.NeedMetricCPU:       "Needs CPU metrics.",
	domain.NeedMetricStorage:   "Needs storage size metrics.",
	domain.NeedMetricGPU:       "Needs GPU metrics.",
	domain.NeedMetricInference: "Needs request or token metrics.",
	domain.NeedIdentityLinks:   "Needs metrics or inventory with a link to the bill.",
	domain.NeedKubernetes:      "Needs Kubernetes requests, usage, and allocated cost.",
}

// MissingData is the result of a rule whose data is not available. An
// optimization rule names only its first missing need, in the order of its
// needs. Other rules name all missing needs.
func MissingData(r Rule, missing []domain.DataNeed) Result {
	if t, err := domain.FindingTypeOf(r.ID()); err == nil && t == domain.FindingOptimize {
		return Result{Status: domain.RuleMissingData, Needs: missing[:1], Reason: optimizeNeedTexts[missing[0]]}
	}
	return Result{Status: domain.RuleMissingData, Needs: missing, Reason: needsText(missing)}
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

// TurnedOffText is the reason of a rule that the user disabled.
const TurnedOffText = "Off in Settings."

func notEnoughHistoryText(have, need int) string {
	return fmt.Sprintf("Needs %d days of history. You have %d.", need, have)
}
