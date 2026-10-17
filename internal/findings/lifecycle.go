package findings

import (
	"fmt"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Priority factors of section 5.6.
var (
	confidenceFactors = map[domain.Confidence]domain.Decimal{
		domain.ConfidenceHigh: domain.MustDecimal("1.0"), domain.ConfidenceMedium: domain.MustDecimal("0.6"),
		domain.ConfidenceLow: domain.MustDecimal("0.3"),
	}
	riskFactors = map[domain.Risk]domain.Decimal{
		domain.RiskLow: domain.MustDecimal("1.0"), domain.RiskMedium: domain.MustDecimal("0.7"), domain.RiskHigh: domain.MustDecimal("0.4"),
	}
)

// Priority is impact × confidence factor × risk factor (section 5.6).
func Priority(impact domain.Decimal, c domain.Confidence, r domain.Risk) domain.Decimal {
	return impact.Mul(confidenceFactors[c]).Mul(riskFactors[r]).Round(10)
}

// hiddenNote is the history note of a new finding that a suppression hid.
const hiddenNote = "Hidden by suppression"

// reconcile compares the findings of a run with the stored findings
// (section 5.6, lifecycle). The review status belongs to the user, so it
// changes only for a new finding that an active suppression hides.
func reconcile(run storage.AnalysisRun, outcomes []detection.Outcome, current []storage.Finding, sups []storage.Suppression) (storage.AnalysisChanges, error) {
	byKey := make(map[string]storage.Finding, len(current))
	for _, f := range current {
		byKey[f.Key] = f
	}
	c := storage.AnalysisChanges{Run: run}
	c.Run.Rules = []storage.RuleRun{}
	seen := map[string]bool{}
	evaluated := map[string]bool{}
	for _, o := range outcomes {
		c.Run.Rules = append(c.Run.Rules, ruleRun(o))
		evaluated[o.Rule.ID()] = o.Result.Status == domain.RuleEvaluated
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
	}
	// A rule that did not run checked nothing, so its findings keep their
	// state. A run on a workspace with no cost data ends all findings.
	noData := run.ReferenceDate == nil
	for _, f := range current {
		checked := noData || evaluated[f.RuleID]
		if seen[f.Key] || f.DetectionState == domain.DetectionNoLongerDetected || !checked {
			continue
		}
		c.Ended = append(c.Ended, f.Key)
		c.Events = append(c.Events, event(run, f.Key, domain.EventNoLongerDetected, ""))
	}
	return c, nil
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
		Evidence: d.Evidence,
	}, nil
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
		parts = append(parts, fmt.Sprintf("The impact went from %s %s to %s %s.", a, old.Impact.Currency, b, f.Impact.Currency))
	}
	if old.EventEnd != nil && f.EventEnd != nil && old.EventEnd.Compare(*f.EventEnd) != 0 {
		parts = append(parts, fmt.Sprintf("The event now ends on %s.", f.EventEnd))
	}
	return strings.Join(parts, " ")
}

func event(run storage.AnalysisRun, key string, kind domain.FindingEventKind, note string) storage.FindingEvent {
	return storage.FindingEvent{FindingKey: key, RunID: run.ID, At: run.FinishedAt, Kind: kind, Note: note}
}
