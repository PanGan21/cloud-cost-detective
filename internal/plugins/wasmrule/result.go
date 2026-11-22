package wasmrule

import (
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/pluginrule"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
)

// Limits of a result (section 5.11.5).
const (
	maxFindings   = 1000
	maxItems      = 20
	maxErrorText  = 300
	invalidPrefix = detection.InvalidResult
	errorPrefix   = "The rule stopped with an error: "
)

// result is the result JSON of ccd_evaluate. It uses the JSON of the domain types.
type result struct {
	Error               *string           `json:"error"`
	Status              domain.RuleStatus `json:"status"`
	Reason              string            `json:"reason"`
	Notes               []string          `json:"notes"`
	HistoryDays         int               `json:"history_days"`
	RequiredHistoryDays int               `json:"required_history_days"`
	Findings            []finding         `json:"findings"`
}

type finding struct {
	Scope             domain.Scope          `json:"scope"`
	EventStart        *domain.Date          `json:"event_start"`
	EventEnd          *domain.Date          `json:"event_end"`
	Title             string                `json:"title"`
	Observation       domain.Observation    `json:"observation"`
	Why               string                `json:"why"`
	Evidence          []domain.EvidenceItem `json:"evidence"`
	Impact            domain.Money          `json:"impact"`
	ImpactLabel       domain.ImpactLabel    `json:"impact_label"`
	Confidence        domain.Confidence     `json:"confidence"`
	ConfidenceReasons []string              `json:"confidence_reasons"`
	Risk              domain.Risk           `json:"risk"`
	RiskReasons       []string              `json:"risk_reasons"`
	MissingData       []string              `json:"missing_data"`
	NextSteps         domain.NextSteps      `json:"next_steps"`
}

// invalid is the failure of a result that a check refuses. check is a lowercase text with no period.
func invalid(check string) *failure {
	return &failure{Reason: invalidPrefix + check + "."}
}

// parseResult checks the result JSON of a rule and returns its result for the runner.
func parseResult(b []byte, ruleID string, kind domain.RuleKind) (detection.Result, error) {
	var r result
	if err := decodeStrict(b, &r); err != nil {
		return detection.Result{}, &failure{Reason: invalidPrefix + "the JSON does not match ccd-rule/1.", Cause: err}
	}
	if r.Error != nil {
		text := []rune(*r.Error)
		if len(text) > maxErrorText {
			text = text[:maxErrorText]
		}
		return detection.Result{}, &failure{Reason: errorPrefix + redact.Clean(string(text)), Cause: errors.New("the module gave an error")}
	}
	clean(&r)
	if check := checkResult(r, ruleID, kind); check != "" {
		return detection.Result{}, invalid(check)
	}
	out := detection.Result{
		Status: r.Status, Reason: r.Reason, Notes: r.Notes, HistoryDays: r.HistoryDays, RequiredHistoryDays: r.RequiredHistoryDays,
	}
	for _, f := range r.Findings {
		roundValues(&f)
		out.Findings = append(out.Findings, detection.Finding{
			Scope: f.Scope, EventStart: f.EventStart, EventEnd: f.EventEnd, Title: f.Title, Observation: f.Observation,
			WhyItMatters: f.Why, Evidence: f.Evidence, Impact: f.Impact, ImpactLabel: f.ImpactLabel,
			Confidence: f.Confidence, ConfidenceReasons: f.ConfidenceReasons, Risk: f.Risk, RiskReasons: f.RiskReasons,
			MissingData: f.MissingData, NextSteps: f.NextSteps,
		})
	}
	return out, nil
}

// roundValues rounds the numbers of the evidence and the observed value as the UI shows them.
func roundValues(f *finding) {
	f.Observation.Observed = pluginrule.RoundValue(f.Observation.Observed)
	if f.Evidence == nil {
		return
	}
	evidence := make([]domain.EvidenceItem, len(f.Evidence))
	for i, e := range f.Evidence {
		e.Value = pluginrule.RoundValue(e.Value)
		if e.Previous != nil {
			p := pluginrule.RoundValue(*e.Previous)
			e.Previous = &p
		}
		evidence[i] = e
	}
	f.Evidence = evidence
}

// clean deletes the control and format characters (Unicode Cc and Cf) of each text of the result before the checks
// (section 5.11.5, result checks). Such a character can change the output of a terminal.
func clean(r *result) {
	r.Reason, r.Notes = redact.Clean(r.Reason), cleanAll(r.Notes)
	for i := range r.Findings {
		f := &r.Findings[i]
		f.Scope = pluginrule.CleanScope(f.Scope)
		f.Title, f.Why = redact.Clean(f.Title), redact.Clean(f.Why)
		f.Observation.Summary, f.Observation.Method = redact.Clean(f.Observation.Summary), redact.Clean(f.Observation.Method)
		f.Observation.Observed = cleanValue(f.Observation.Observed)
		for j := range f.Evidence {
			f.Evidence[j].Label = redact.Clean(f.Evidence[j].Label)
			f.Evidence[j].Value = cleanValue(f.Evidence[j].Value)
		}
		f.ConfidenceReasons, f.RiskReasons = cleanAll(f.ConfidenceReasons), cleanAll(f.RiskReasons)
		f.MissingData = cleanAll(f.MissingData)
		f.NextSteps.Investigate, f.NextSteps.Change = cleanAll(f.NextSteps.Investigate), cleanAll(f.NextSteps.Change)
	}
}

func cleanValue(v domain.ObservedValue) domain.ObservedValue {
	v.Unit, v.Text = redact.Clean(v.Unit), redact.Clean(v.Text)
	if v.Tags != nil {
		tags := make([]domain.Tag, len(v.Tags))
		for i, t := range v.Tags {
			tags[i] = domain.Tag{Key: redact.Clean(t.Key), Value: redact.Clean(t.Value)}
		}
		v.Tags = tags
	}
	return v
}

// cleanAll deletes the control and format characters of each text.
func cleanAll(texts []string) []string {
	if texts == nil {
		return nil
	}
	out := make([]string, len(texts))
	for i, t := range texts {
		out[i] = redact.Clean(t)
	}
	return out
}

// checkResult returns the first check that the result fails, or "".
func checkResult(r result, ruleID string, kind domain.RuleKind) string {
	switch r.Status {
	case domain.RuleEvaluated:
	case domain.RuleNotEnoughHistory, domain.RuleMissingData:
		if r.Reason == "" {
			return "the status " + string(r.Status) + " has no reason"
		}
		if len(r.Findings) > 0 {
			return "the status " + string(r.Status) + " cannot have findings"
		}
	default:
		return "the status must be evaluated, not_enough_history, or missing_data"
	}
	if len(r.Notes) > maxItems {
		return "the result has more than 20 notes"
	}
	if tooLong(append([]string{r.Reason}, r.Notes...)) {
		return "the result has a text longer than 500 characters"
	}
	if len(r.Findings) > maxFindings {
		return "the result has more than 1,000 findings"
	}
	keys := map[string]int{}
	for i, f := range r.Findings {
		n := i + 1
		if check := checkFinding(f, kind); check != "" {
			return fmt.Sprintf("finding %d %s", n, check)
		}
		scopeKey, err := domain.ScopeKey(f.Scope)
		if err != nil {
			return fmt.Sprintf("finding %d has a scope that is not valid", n)
		}
		var start domain.Date
		if f.EventStart != nil {
			start = *f.EventStart
		}
		key, err := domain.FindingKey(ruleID, kind, scopeKey, start)
		if err != nil {
			return fmt.Sprintf("finding %d has no finding key", n)
		}
		if first, ok := keys[key]; ok {
			return fmt.Sprintf("finding %d has the same scope as finding %d", n, first)
		}
		keys[key] = n
	}
	return ""
}

// checkFinding returns the check that a finding fails, as a text after "finding 3", or "".
func checkFinding(f finding, kind domain.RuleKind) string {
	if err := f.Scope.Validate(); err != nil {
		return "has a scope that is not valid"
	}
	if check := checkAccount(f.Scope); check != "" {
		return check
	}
	switch {
	case kind == domain.RuleEvent && (f.EventStart == nil || f.EventEnd == nil):
		return "has no event_start or event_end"
	case kind == domain.RuleEvent && f.EventStart.Compare(*f.EventEnd) > 0:
		return "has an event_end before its event_start"
	case kind == domain.RuleContinuous && (f.EventStart != nil || f.EventEnd != nil):
		return "has event dates, but the rule is continuous"
	case f.Title == "":
		return "has no title"
	case f.Impact.Amount.Sign() < 0:
		return "has an impact below 0"
	case len(f.Scope.Currencies) == 1 && f.Impact.Currency != f.Scope.Currencies[0]:
		return "has an impact in another currency than its scope"
	case f.ImpactLabel == domain.ImpactPotentialSavings || !f.ImpactLabel.Valid():
		return "has no valid impact_label"
	case !f.Confidence.Valid():
		return "has no valid confidence"
	case !f.Risk.Valid():
		return "has no valid risk"
	}
	if check := checkEvidence(f.Evidence); check != "" {
		return check
	}
	if !detection.FindingFits(detection.Finding{Observation: f.Observation, Evidence: f.Evidence, Impact: f.Impact}) {
		return "has a number that is too large"
	}
	if c := f.Observation.Chart; c != nil && !validQueryRef(*c) {
		return "has a chart with a query that is not valid"
	}
	lists := [][]string{f.ConfidenceReasons, f.RiskReasons, f.MissingData, f.NextSteps.Investigate, f.NextSteps.Change}
	texts := []string{f.Title, f.Why, f.Observation.Summary, f.Observation.Method}
	for _, e := range f.Evidence {
		texts = append(texts, e.Label)
	}
	for _, list := range lists {
		if len(list) > maxItems {
			return "has a list with more than 20 items"
		}
		texts = append(texts, list...)
	}
	if tooLong(texts) {
		return "has a text longer than 500 characters"
	}
	for _, filter := range f.Scope.Filters {
		if tooLong(filter.Values) {
			return "has a scope value longer than 500 characters"
		}
	}
	return ""
}

// checkAccount checks that a scope names exactly one provider, one billing account, and one currency.
func checkAccount(s domain.Scope) string {
	if _, ok := detection.AccountOf(s); ok {
		return ""
	}
	switch {
	case len(s.Currencies) == 0:
		return "has no currency"
	case len(s.Currencies) > 1:
		return "has more than one currency"
	}
	return "must have one provider and one billing account"
}

var evidenceID = regexp.MustCompile(`^E[1-9][0-9]*$`)

func checkEvidence(items []domain.EvidenceItem) string {
	if len(items) > maxItems {
		return "has more than 20 evidence items"
	}
	seen := map[string]bool{}
	for _, e := range items {
		if !evidenceID.MatchString(e.ID) || seen[e.ID] {
			return "has an evidence ID that is not E1, E2, and so on, or that is not unique"
		}
		seen[e.ID] = true
		if e.QueryRef != nil && !validQueryRef(*e.QueryRef) {
			return "has evidence with a query that is not valid"
		}
	}
	return ""
}

// validQueryRef reports whether a query reference names an analytics function and its params decode into the
// request type of the function.
func validQueryRef(q domain.QueryRef) bool {
	f, ok := functions[string(q.Function)]
	if !ok || q.Function == coverageFunction {
		return false
	}
	_, err := f.decode(q.Params)
	return err == nil
}

// tooLong reports whether a text has more than 500 characters.
func tooLong(texts []string) bool { return slices.ContainsFunc(texts, pluginrule.TooLong) }
