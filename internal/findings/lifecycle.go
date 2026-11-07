package findings

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Priority factors of section 5.6.
var (
	confidenceFactors = map[domain.Confidence]domain.Decimal{
		domain.ConfidenceHigh: domain.MustDecimal("1.0"), domain.ConfidenceMedium: domain.MustDecimal("0.6"),
		domain.ConfidenceLow: domain.MustDecimal("0.3"),
	}
	riskFactors = map[domain.Risk]domain.Decimal{
		domain.RiskLow: domain.MustDecimal("1.0"), domain.RiskMedium: domain.MustDecimal("0.9"), domain.RiskHigh: domain.MustDecimal("0.8"),
	}
)

// recentDays is the number of days after its last day that an event still ranks with the costs that continue.
const recentDays = 30

// Priority is impact × confidence factor × risk factor (section 5.6). The
// risk is the risk of the change, so it lowers the priority less than a low
// confidence does.
func Priority(impact domain.Decimal, c domain.Confidence, r domain.Risk) domain.Decimal {
	return impact.Mul(confidenceFactors[c]).Mul(riskFactors[r]).Round(10)
}

// pastEvent reports whether the event of a finding ended more than 30 days
// before the reference date of its account in the run. Such an event ranks
// after the findings whose cost continues (section 5.6).
func pastEvent(run storage.AnalysisRun, f storage.Finding) bool {
	a, ok := runAccount(run, f.Scope)
	return ok && f.EventEnd != nil && f.EventEnd.DaysUntil(a.ReferenceDate) > recentDays
}

// hiddenNote is the history note of a new finding that a suppression hid.
const hiddenNote = "Hidden by suppression"

// reconcile compares the findings of a run with the stored findings
// (section 5.6, lifecycle). The review status belongs to the user, so it
// changes only for a new finding that an active suppression hides.
// reviewed holds the keys of the findings with review actions. names holds the short name of each resource ID for the
// rule notes. An ID with no name shows as it is.
func reconcile(run storage.AnalysisRun, outcomes []detection.Outcome, current []storage.Finding, sups []storage.Suppression,
	reviewed map[string]bool, names map[string]string) (storage.AnalysisChanges, error) {
	byKey := make(map[string]storage.Finding, len(current))
	for _, f := range current {
		byKey[f.Key] = f
	}
	evaluated := map[string]bool{}
	params := map[string]detection.Params{}
	versions := map[string]string{}
	examined := map[string][]string{}
	for _, o := range outcomes {
		evaluated[o.Rule.ID()] = o.Result.Status == domain.RuleEvaluated
		params[o.Rule.ID()] = o.Params
		versions[o.Rule.ID()] = o.Rule.Version()
		examined[o.Rule.ID()] = o.Result.Examined
	}
	outcomes, err := leaveOutKeptEvents(outcomes, current, evaluated)
	if err != nil {
		return storage.AnalysisChanges{}, err
	}
	c := storage.AnalysisChanges{Run: run}
	c.Run.Rules = []storage.RuleRun{}
	seen := map[string]bool{}
	for _, o := range outcomes {
		c.Run.Rules = append(c.Run.Rules, ruleRun(o))
		for _, d := range o.Result.Findings {
			f, err := stored(run, o, d)
			if err != nil {
				return storage.AnalysisChanges{}, err
			}
			if seen[f.Key] {
				return storage.AnalysisChanges{}, fmt.Errorf("rule %s made two findings with the key %s", o.Rule.ID(), f.Key)
			}
			seen[f.Key] = true
			old, exists := byKey[f.Key]
			var events []storage.FindingEvent
			if exists {
				f, events = reproduce(run, old, f)
			} else {
				f, events = found(run, f, sups)
			}
			c.Upsert = append(c.Upsert, f)
			c.Events = append(c.Events, events...)
		}
		// One event, one finding: a stored finding that a finding of another
		// rule now shows did not end. An open one with no review actions goes.
		// Any other one stays as it is, so that its review history stays.
		for _, d := range o.SameEvent {
			f, err := stored(run, o, d)
			if err != nil {
				return storage.AnalysisChanges{}, err
			}
			old, exists := byKey[f.Key]
			if !exists {
				continue
			}
			seen[f.Key] = true
			if old.Status == domain.ReviewOpen && !reviewed[f.Key] {
				c.Deleted = append(c.Deleted, f.Key)
			}
		}
	}
	// A rule that did not run checked nothing, so its findings keep their
	// state. A run on a workspace with no cost data ends all findings.
	noData := run.ReferenceDate == nil
	kept := map[string][]string{}
	for _, f := range current {
		unchanged := f.RuleVersion == versions[f.RuleID] && sameParams(f.Params, params[f.RuleID])
		// An optimization rule examines only the resources with data that it can read, for example linked metrics.
		// The findings of the other resources keep their state.
		t, _ := domain.FindingTypeOf(f.RuleID)
		resource := scopeValue(f.Scope, domain.DimensionResource)
		skipped := t == domain.FindingOptimize && !slices.Contains(examined[f.RuleID], savings.ResourceKey(f.Scope)) &&
			!slices.Contains(examined[f.RuleID], savings.AnyAccountKey(resource))
		if skipped && evaluated[f.RuleID] && !seen[f.Key] && !slices.Contains(kept[f.RuleID], resource) {
			kept[f.RuleID] = append(kept[f.RuleID], resource)
		}
		checked := noData || (evaluated[f.RuleID] && !skipped && !(unchanged && outsideWindow(run, f)))
		if seen[f.Key] || f.DetectionState == domain.DetectionNoLongerDetected || !checked {
			continue
		}
		byLimits := !noData && !sameParams(f.Params, params[f.RuleID])
		c.Ended = append(c.Ended, storage.EndedFinding{Key: f.Key, ByLimits: byLimits})
		note := ""
		if byLimits {
			note = limitsNote
		}
		c.Events = append(c.Events, event(run, f.Key, domain.EventNoLongerDetected, note))
	}
	for i, r := range c.Run.Rules {
		if ids := kept[r.RuleID]; len(ids) > 0 {
			shown := make([]string, len(ids))
			for j, id := range ids {
				shown[j] = cmp.Or(names[id], id)
			}
			slices.Sort(shown)
			c.Run.Rules[i].Notes = append(c.Run.Rules[i].Notes, keptNote(shown))
		}
	}
	return c, nil
}

// keptNote names the resources whose findings keep their state, because the rule could not examine them,
// for example after their metrics lost the link to the bill (section 5.4.3, rule 5).
func keptNote(names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf("The rule could not examine %s, so its finding keeps its state.", names[0])
	}
	return fmt.Sprintf("The rule could not examine %d resources, so their findings keep their state: %s.", len(names), strings.Join(names, ", "))
}

// limitsNote is the history note of a finding that ended in a run with other limits.
const limitsNote = "It no longer passes the limits you set."

// outsideWindow reports whether the event of a finding is on days that the
// account still covers but that the rule did not examine. Such an event ends
// before the lookback window of its account in the run.
func outsideWindow(run storage.AnalysisRun, f storage.Finding) bool {
	a, ok := runAccount(run, f.Scope)
	if f.EventStart == nil || f.EventEnd == nil || !ok {
		return false
	}
	return f.EventEnd.Compare(a.ReferenceDate.AddDays(1-run.LookbackDays)) < 0 && f.EventStart.Compare(a.FirstDate) >= 0
}

// runAccount returns the coverage of the account of a scope in the run.
func runAccount(run storage.AnalysisRun, s domain.Scope) (storage.RunAccount, bool) {
	acc, ok := detection.AccountOf(s)
	if !ok {
		return storage.RunAccount{}, false
	}
	for _, a := range run.Coverage.Accounts {
		if a.Provider == acc.Provider && a.BillingAccountID == acc.ID && a.Currency == acc.Currency {
			return a, true
		}
	}
	return storage.RunAccount{}, false
}

// sameParams reports whether the parameters that both sets have are equal. A
// parameter that a new rule version adds does not count as a change of the limits.
func sameParams(a map[string]domain.Decimal, b detection.Params) bool {
	for name, v := range a {
		if w, ok := b[name]; ok && v.CmpTo(w) != 0 {
			return false
		}
	}
	return true
}

// leaveOutKeptEvents removes each finding of the run whose event an
// active finding of a rule that did not run already shows. That rule keeps
// its findings, so the event keeps one finding (section 5.4.2).
func leaveOutKeptEvents(outcomes []detection.Outcome, current []storage.Finding, evaluated map[string]bool) ([]detection.Outcome, error) {
	kept := detection.Events{}
	for _, f := range current {
		if evaluated[f.RuleID] || f.DetectionState != domain.DetectionActive || f.EventStart == nil || f.EventEnd == nil {
			continue
		}
		kept.Add(f.RuleID, f.ScopeKey, domain.Period{From: *f.EventStart, To: *f.EventEnd})
	}
	out := slices.Clone(outcomes)
	for i := range out {
		if err := out[i].LeaveOut(kept); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func ruleRun(o detection.Outcome) storage.RuleRun {
	r := storage.RuleRun{
		RuleID: o.Rule.ID(), Version: o.Rule.Version(), Status: o.Result.Status, Reason: o.Result.Reason, Notes: o.Result.Notes,
		Needs: o.Result.Needs, Params: o.Params, FindingCount: len(o.Result.Findings),
	}
	if r.Needs == nil {
		r.Needs = []domain.DataNeed{}
	}
	if r.Status == domain.RuleNotEnoughHistory {
		have, need := o.Result.HistoryDays, o.Result.RequiredHistoryDays
		r.HistoryDays, r.RequiredHistoryDays = &have, &need
	}
	return r
}

// stored makes the stored form of a finding of the run, as a new active finding.
func stored(run storage.AnalysisRun, o detection.Outcome, d detection.Finding) (storage.Finding, error) {
	scopeKey, err := domain.ScopeKey(d.Scope)
	if err != nil {
		return storage.Finding{}, fmt.Errorf("rule %s: %w", o.Rule.ID(), err)
	}
	var start domain.Date
	if d.EventStart != nil {
		start = *d.EventStart
	}
	key, err := domain.FindingKey(o.Rule.ID(), o.Rule.Kind(), scopeKey, start)
	if err != nil {
		return storage.Finding{}, err
	}
	return storage.Finding{
		Key: key, RuleID: o.Rule.ID(), RuleVersion: o.Rule.Version(), Scope: d.Scope, ScopeKey: scopeKey,
		EventStart: d.EventStart, EventEnd: d.EventEnd, Title: d.Title, Observation: d.Observation,
		WhyItMatters: d.WhyItMatters, Params: o.Params, Confidence: d.Confidence, ConfidenceReasons: d.ConfidenceReasons,
		Risk: d.Risk, RiskReasons: d.RiskReasons, MissingData: d.MissingData, NextSteps: d.NextSteps,
		Impact: d.Impact, ImpactLabel: d.ImpactLabel, Priority: Priority(d.Impact.Amount, d.Confidence, d.Risk),
		Status: domain.ReviewOpen, DetectionState: domain.DetectionActive,
		FirstSeenRun: run.ID, LastSeenRun: run.ID, FirstSeenAt: run.FinishedAt, UpdatedAt: run.FinishedAt,
		Evidence: d.Evidence, Savings: savingsOf(d),
	}, nil
}

func savingsOf(d detection.Finding) *storage.Savings {
	if d.Savings == nil {
		return nil
	}
	return &storage.Savings{Estimate: *d.Savings}
}

// scopeValue returns the value of a dimension filter with one value, or "".
func scopeValue(s domain.Scope, d domain.Dimension) string {
	for _, f := range s.Filters {
		if f.Dimension == d && len(f.Values) == 1 {
			return f.Values[0]
		}
	}
	return ""
}

// found adds a new finding. A matching active suppression hides it as dismissed.
func found(run storage.AnalysisRun, f storage.Finding, sups []storage.Suppression) (storage.Finding, []storage.FindingEvent) {
	events := []storage.FindingEvent{event(run, f.Key, domain.EventFound, "")}
	for _, s := range sups {
		if s.RuleID == f.RuleID && s.ScopeKey == f.ScopeKey && s.Active(run.FinishedAt) {
			f.Status, f.SuppressionID = domain.ReviewDismissed, s.ID
			events = append(events, event(run, f.Key, domain.EventSuppressed, hiddenNote))
			break
		}
	}
	return f, events
}

// reproduce updates a stored finding with the values of the run and keeps
// its review status and its first sighting.
func reproduce(run storage.AnalysisRun, old, f storage.Finding) (storage.Finding, []storage.FindingEvent) {
	f.Status, f.SuppressionID = old.Status, old.SuppressionID
	f.FirstSeenRun, f.FirstSeenAt = old.FirstSeenRun, old.FirstSeenAt
	if f.Savings != nil && old.Savings != nil {
		f.Savings.Measured = old.Savings.Measured
	}
	var events []storage.FindingEvent
	if old.DetectionState == domain.DetectionNoLongerDetected {
		events = append(events, event(run, f.Key, domain.EventDetectedAgain, ""))
	}
	if old.RuleVersion != f.RuleVersion {
		e := event(run, f.Key, domain.EventRuleUpdated, "")
		e.FromVersion, e.ToVersion = old.RuleVersion, f.RuleVersion
		events = append(events, e)
	}
	if note := changeNote(old, f); note != "" {
		events = append(events, event(run, f.Key, domain.EventUpdated, note))
	}
	if len(events) == 0 {
		f.UpdatedAt = old.UpdatedAt
	}
	return f, events
}

// changeNote says in plain words how the impact and the event end changed.
func changeNote(old, f storage.Finding) string {
	var parts []string
	if a, b := old.Impact.Rounded(), f.Impact.Rounded(); a.CmpTo(b) != 0 || old.Impact.Currency != f.Impact.Currency {
		what := "The impact"
		if f.ImpactLabel == domain.ImpactPotentialSavings {
			what = "The expected savings"
		}
		parts = append(parts, fmt.Sprintf("%s went from %s %s to %s %s.", what,
			domain.Grouped(a.String(), "-"), old.Impact.Currency, domain.Grouped(b.String(), "-"), f.Impact.Currency))
	}
	if old.EventEnd != nil && f.EventEnd != nil && old.EventEnd.Compare(*f.EventEnd) != 0 {
		parts = append(parts, fmt.Sprintf("The event now ends on %s.", f.EventEnd.Time().Format("Jan 2, 2006")))
	}
	return strings.Join(parts, " ")
}

func event(run storage.AnalysisRun, key string, kind domain.FindingEventKind, note string) storage.FindingEvent {
	return storage.FindingEvent{FindingKey: key, RunID: run.ID, At: run.FinishedAt, Kind: kind, Note: note}
}
