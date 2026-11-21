package domain

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// RuleKind tells how a rule identifies its findings (sections 5.4.1 and 5.6).
type RuleKind string

const (
	// RuleEvent reports conditions with a start and an end, for example a spike.
	RuleEvent RuleKind = "event"
	// RuleContinuous reports a condition that continues, for example steady growth.
	RuleContinuous RuleKind = "continuous"
)

func (RuleKind) Values() []RuleKind { return []RuleKind{RuleEvent, RuleContinuous} }
func (k RuleKind) Valid() bool      { return slices.Contains(k.Values(), k) }

// RuleStatus is the result of one rule in one analysis run.
type RuleStatus string

const (
	RuleEvaluated        RuleStatus = "evaluated"
	RuleNotEnoughHistory RuleStatus = "not_enough_history"
	RuleMissingData      RuleStatus = "missing_data"
	RuleTurnedOff        RuleStatus = "turned_off"
	// RuleFailed is a plugin rule whose query or module stopped with an error (section 5.11.7). It examined nothing.
	RuleFailed RuleStatus = "failed"
)

func (RuleStatus) Values() []RuleStatus {
	return []RuleStatus{RuleEvaluated, RuleNotEnoughHistory, RuleMissingData, RuleTurnedOff, RuleFailed}
}
func (s RuleStatus) Valid() bool { return slices.Contains(s.Values(), s) }

// DataNeed is data that a rule needs before it can run.
type DataNeed string

const (
	NeedCostDaily        DataNeed = "cost_daily"
	NeedConsumedQuantity DataNeed = "consumed_quantity"
	NeedHourlyCost       DataNeed = "hourly_cost"
	NeedSchedule         DataNeed = "schedule"
	// The needs of the optimization rules (section 5.4.3), in the order that picks the line of a rule that did not run.
	NeedResourceID      DataNeed = "resource_id"
	NeedInventory       DataNeed = "inventory"
	NeedMetricCPU       DataNeed = "metric_cpu"
	NeedMetricStorage   DataNeed = "metric_storage"
	NeedMetricGPU       DataNeed = "metric_gpu"
	NeedMetricInference DataNeed = "metric_inference"
	NeedIdentityLinks   DataNeed = "identity_links"
	NeedKubernetes      DataNeed = "kubernetes"
)

func (DataNeed) Values() []DataNeed {
	return []DataNeed{
		NeedCostDaily, NeedConsumedQuantity, NeedHourlyCost, NeedSchedule, NeedResourceID, NeedInventory, NeedMetricCPU,
		NeedMetricStorage, NeedMetricGPU, NeedMetricInference, NeedIdentityLinks, NeedKubernetes,
	}
}
func (n DataNeed) Valid() bool { return slices.Contains(n.Values(), n) }

// ParamUnit tells how to read and show the value of a rule parameter.
type ParamUnit string

const (
	// ParamNumber is a plain number, for example a z-score of 3.5.
	ParamNumber ParamUnit = "number"
	// ParamPercent is a percentage: 20 means 20 %.
	ParamPercent ParamUnit = "percent"
	// ParamTimes is a multiple of the normal ups and downs of a series, for example 3.5.
	ParamTimes ParamUnit = "times"
	// ParamCurrencyUnits is an amount in the currency of the data, for example 5.
	ParamCurrencyUnits ParamUnit = "currency_units"
	ParamDays          ParamUnit = "days"
	ParamWeeks         ParamUnit = "weeks"
)

func (ParamUnit) Values() []ParamUnit {
	return []ParamUnit{ParamNumber, ParamPercent, ParamTimes, ParamCurrencyUnits, ParamDays, ParamWeeks}
}
func (u ParamUnit) Valid() bool { return slices.Contains(u.Values(), u) }

// FindingType is the family of the rule that made a finding. An anomaly is a
// cost increase. An optimization finding is a potential saving with a savings estimate.
type FindingType string

const (
	FindingAnomaly  FindingType = "anomaly"
	FindingOptimize FindingType = "optimize"
)

func (FindingType) Values() []FindingType { return []FindingType{FindingAnomaly, FindingOptimize} }
func (t FindingType) Valid() bool         { return slices.Contains(t.Values(), t) }

// CustomRuleFamily is the first part of the ID of a plugin rule, for example "custom.nat_gateway_cost".
const CustomRuleFamily = "custom"

// FindingTypeOf returns the type of the findings of a rule, from the first part of its ID. A plugin rule makes no
// savings estimate, so its findings are anomaly findings (section 5.11.4).
func FindingTypeOf(ruleID string) (FindingType, error) {
	family, _, _ := strings.Cut(ruleID, ".")
	if family == CustomRuleFamily {
		return FindingAnomaly, nil
	}
	t := FindingType(family)
	if !t.Valid() {
		return "", fmt.Errorf("rule %q has no finding type: the rule ID must start with one of %v", ruleID, t.Values())
	}
	return t, nil
}

// Confidence tells how sure a rule is about a finding.
type Confidence string

const (
	ConfidenceHigh   Confidence = "high"
	ConfidenceMedium Confidence = "medium"
	ConfidenceLow    Confidence = "low"
)

func (Confidence) Values() []Confidence {
	return []Confidence{ConfidenceHigh, ConfidenceMedium, ConfidenceLow}
}
func (c Confidence) Valid() bool { return slices.Contains(c.Values(), c) }

// Risk is the risk of the change that a finding suggests.
type Risk string

const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

func (Risk) Values() []Risk { return []Risk{RiskLow, RiskMedium, RiskHigh} }
func (r Risk) Valid() bool  { return slices.Contains(r.Values(), r) }

// ReviewStatus belongs to the user (section 5.6, lifecycle).
type ReviewStatus string

const (
	ReviewOpen         ReviewStatus = "open"
	ReviewAcknowledged ReviewStatus = "acknowledged"
	ReviewDismissed    ReviewStatus = "dismissed"
	ReviewResolved     ReviewStatus = "resolved"
)

func (ReviewStatus) Values() []ReviewStatus {
	return []ReviewStatus{ReviewOpen, ReviewAcknowledged, ReviewDismissed, ReviewResolved}
}
func (s ReviewStatus) Valid() bool { return slices.Contains(s.Values(), s) }

// DetectionState belongs to the tool: the latest analysis run did or did not reproduce the finding.
type DetectionState string

const (
	DetectionActive           DetectionState = "active"
	DetectionNoLongerDetected DetectionState = "no_longer_detected"
)

func (DetectionState) Values() []DetectionState {
	return []DetectionState{DetectionActive, DetectionNoLongerDetected}
}
func (s DetectionState) Valid() bool { return slices.Contains(s.Values(), s) }

// FindingTab is one list of the Findings screen. Ended holds the open
// findings that the latest run did not reproduce, so open holds only active ones.
type FindingTab string

const (
	TabOpen         FindingTab = "open"
	TabAcknowledged FindingTab = "acknowledged"
	TabDismissed    FindingTab = "dismissed"
	TabResolved     FindingTab = "resolved"
	TabEnded        FindingTab = "ended"
)

func (FindingTab) Values() []FindingTab {
	return []FindingTab{TabOpen, TabAcknowledged, TabDismissed, TabResolved, TabEnded}
}
func (t FindingTab) Valid() bool { return slices.Contains(t.Values(), t) }

// ReviewAction is one review action of the user.
type ReviewAction string

const (
	ActionAcknowledge ReviewAction = "acknowledge"
	ActionDismiss     ReviewAction = "dismiss"
	ActionResolve     ReviewAction = "resolve"
)

func (ReviewAction) Values() []ReviewAction {
	return []ReviewAction{ActionAcknowledge, ActionDismiss, ActionResolve}
}
func (a ReviewAction) Valid() bool { return slices.Contains(a.Values(), a) }

// DismissReason is why the user dismissed a finding.
type DismissReason string

const (
	DismissExpected      DismissReason = "expected"
	DismissNotRelevant   DismissReason = "not_relevant"
	DismissFalsePositive DismissReason = "false_positive"
	// DismissOther needs a note with the reason in the words of the user.
	DismissOther DismissReason = "other"
)

func (DismissReason) Values() []DismissReason {
	return []DismissReason{DismissExpected, DismissNotRelevant, DismissFalsePositive, DismissOther}
}
func (r DismissReason) Valid() bool { return slices.Contains(r.Values(), r) }

// SuppressionDuration is how long a suppression hides new findings.
type SuppressionDuration string

const (
	Suppress30Days   SuppressionDuration = "30_days"
	Suppress90Days   SuppressionDuration = "90_days"
	SuppressNoExpiry SuppressionDuration = "no_expiry"
)

func (SuppressionDuration) Values() []SuppressionDuration {
	return []SuppressionDuration{Suppress30Days, Suppress90Days, SuppressNoExpiry}
}
func (d SuppressionDuration) Valid() bool { return slices.Contains(d.Values(), d) }

// Days returns the length of the suppression, and false when it has no expiry.
func (d SuppressionDuration) Days() (int, bool) {
	switch d {
	case Suppress30Days:
		return 30, true
	case Suppress90Days:
		return 90, true
	}
	return 0, false
}

// ImpactLabel tells how to read the impact of a finding (section 5.4.4).
type ImpactLabel string

const (
	ImpactIfItContinues  ImpactLabel = "if_it_continues"
	ImpactOneTime        ImpactLabel = "one_time"
	ImpactAddedEachMonth ImpactLabel = "added_each_month"
	ImpactEachMonth      ImpactLabel = "each_month"
	// ImpactPotentialSavings is the expected value of the savings estimate of an optimization finding.
	ImpactPotentialSavings ImpactLabel = "potential_savings"
)

func (ImpactLabel) Values() []ImpactLabel {
	return []ImpactLabel{ImpactIfItContinues, ImpactOneTime, ImpactAddedEachMonth, ImpactEachMonth, ImpactPotentialSavings}
}
func (l ImpactLabel) Valid() bool { return slices.Contains(l.Values(), l) }

// FindingEventKind is a change that an analysis run made to a finding.
type FindingEventKind string

const (
	EventFound            FindingEventKind = "found"
	EventUpdated          FindingEventKind = "updated"
	EventRuleUpdated      FindingEventKind = "rule_updated"
	EventNoLongerDetected FindingEventKind = "no_longer_detected"
	EventDetectedAgain    FindingEventKind = "detected_again"
	EventSuppressed       FindingEventKind = "suppressed"
	// EventAssumptionChanged is a change of an assumption of a savings estimate by the user. It has the run that last found the finding.
	EventAssumptionChanged FindingEventKind = "assumption_changed"
	// EventMeasured is a new result of the measured savings of a resolved finding.
	EventMeasured FindingEventKind = "measured"
)

func (FindingEventKind) Values() []FindingEventKind {
	return []FindingEventKind{
		EventFound, EventUpdated, EventRuleUpdated, EventNoLongerDetected, EventDetectedAgain, EventSuppressed,
		EventAssumptionChanged, EventMeasured,
	}
}
func (k FindingEventKind) Valid() bool { return slices.Contains(k.Values(), k) }

// ObservedValue is one value of a finding. Exactly one of Money, Number,
// Text, and Tags is set. Number is for values that are not money, with Unit,
// for example a quantity in GB or a cost for each unit.
type ObservedValue struct {
	Money  *Money   `json:"money,omitempty" doc:"Set when the value is an amount of money."`
	Number *Decimal `json:"number,omitempty" doc:"Set when the value is a number that is not money, for example a quantity."`
	Unit   string   `json:"unit,omitempty" doc:"The unit of number, shown after it, for example \"GB\", \"%\", or \"USD per GB\". With money: the time that the amount covers, shown after it, for example \"a week\"."`
	Text   string   `json:"text,omitempty" doc:"Set when the value is a name, for example a resource ID."`
	Tags   []Tag    `json:"tags,omitempty" doc:"Set when the value is the tags of a resource, sorted by key and value."`
}

// Tag is one tag of a resource. The key and the value stay apart, so that a key or a value that contains "=" or ","
// can never become another tag (section 5.8.3).
type Tag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// NoTagsText is the value of the evidence item "Tags" of a resource with no tags.
const NoTagsText = "No tags"

// TagsText shows tags as "key=value, key=value". It is only for display, and nothing reads it back.
func TagsText(tags []Tag) string {
	parts := make([]string, len(tags))
	for i, t := range tags {
		parts[i] = t.Key + "=" + t.Value
	}
	return strings.Join(parts, ", ")
}

// Observation is what a rule saw: the observed value, the baseline, and the difference.
type Observation struct {
	Summary        string         `json:"summary" doc:"The \"What we saw\" text: one or two plain sentences with the numbers in them."`
	Observed       ObservedValue  `json:"observed" doc:"The value in the period of the finding."`
	Baseline       *ObservedValue `json:"baseline,omitempty" doc:"The value that the rule expected. Absent when the observation has no usual level to compare with, for example an unattached volume."`
	Difference     *ObservedValue `json:"difference,omitempty" doc:"Observed minus baseline. Absent when baseline is absent."`
	ChangeRatio    *Decimal       `json:"change_ratio,omitempty" doc:"Difference divided by baseline, for example \"0.42\" for +42 %. Absent when the baseline is zero."`
	Period         Period         `json:"period" doc:"The days that the observed value covers."`
	BaselinePeriod *Period        `json:"baseline_period,omitempty" doc:"The days that the baseline covers."`
	Method         string         `json:"method" doc:"The detection method in plain words, for example \"Daily cost compared with the 28 days before\"."`
	Chart          *QueryRef      `json:"chart,omitempty" doc:"The trend query of the chart. The chart marks the period of the finding."`
	ChartBaseline  *Money         `json:"chart_baseline,omitempty" doc:"The usual cost of one bucket of the chart, for a reference line. Absent when the chart has no usual level."`
	ChartLimit     *ObservedValue `json:"chart_limit,omitempty" doc:"The limit of an optimization rule, for a dashed line on a metric chart, for example 5 %. Absent when the chart has no limit."`
	Limit          *ObservedValue `json:"limit,omitempty" doc:"The limit of the rule in the unit of observed, when chart_limit has a different unit. For example 50 % of the request, while the dashed line is at 2 cores. Absent when chart_limit is also the limit of the rule."`
}

// EvidenceItem is one fact that supports a finding.
type EvidenceItem struct {
	ID                string         `json:"id" doc:"The evidence mark, for example \"E1\". The chart and the text use the same mark."`
	Label             string         `json:"label" doc:"What the value is, for example \"Weekly cost, last 6 weeks\"."`
	Value             ObservedValue  `json:"value"`
	Previous          *ObservedValue `json:"previous,omitempty" doc:"An earlier value to show before the value, as in \"291.00 → 413.20 USD\"."`
	QueryRef          *QueryRef      `json:"query_ref,omitempty" doc:"The query that selects the records used for the value."`
	ValueIsTotal      bool           `json:"value_is_total,omitempty" doc:"True when the sum of the records of query_ref is equal to the value. With two periods, the sum of the records of the later period is the value, and the sum of the records of the earlier period is previous. False or absent for a value that the rule calculated from the records, for example an average, a count, or a score."`
	NoRecordsExpected bool           `json:"no_records_expected,omitempty" doc:"True when the evidence shows that the scope had no cost in the period of query_ref, so its records are empty on purpose."`
}

// NextSteps are the steps to investigate a finding and then to make the change.
type NextSteps struct {
	Investigate []string `json:"investigate"`
	Change      []string `json:"change"`
	Generic     bool     `json:"generic" doc:"True when the rule has steps for other cloud providers but not for this one, so the steps are generic. The page then says so."`
}

// Settings of milestone M2 in the setting table.
const (
	// LookbackSetting holds the days that event rules examine, ending at the reference date.
	LookbackSetting = "lookback_window_days"
	// DefaultLookbackDays is the lookback window when the setting has no value.
	DefaultLookbackDays = 90
)

// RuleIDPattern is the form of a rule ID, for example "anomaly.spike".
const RuleIDPattern = `^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`

// FindingKeyPattern is the form of a finding key: the rule ID, a point, and 16 hexadecimal digits.
const FindingKeyPattern = `^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+\.[0-9a-f]{16}$`

var ruleIDText = regexp.MustCompile(RuleIDPattern)

// ScopeKey returns the canonical text of a scope. Two scopes that select the
// same records have the same key, whatever the order of their filters and values.
func ScopeKey(s Scope) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	c := Scope{
		Filters:    make([]Filter, len(s.Filters)),
		CostKinds:  sortedUnique(s.CostKinds),
		Currencies: sortedUnique(s.Currencies),
	}
	for i, f := range s.Filters {
		c.Filters[i] = Filter{Dimension: f.Dimension, Values: sortedUnique(f.Values), Missing: f.Missing, Exclude: f.Exclude}
	}
	slices.SortFunc(c.Filters, func(a, b Filter) int { return cmp.Compare(a.Dimension, b.Dimension) })
	b, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("make scope key: %w", err)
	}
	return string(b), nil
}

func sortedUnique[T cmp.Ordered](values []T) []T {
	if len(values) == 0 {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(values)))
}

// FindingKey returns the stable identity of a finding (section 5.6). An event
// finding is rule ID, scope key, and event start, so each new event makes a new
// finding. A continuous finding is rule ID and scope key, so a new run updates
// it. The key is the rule ID and a hash, so that it is safe in a URL path.
func FindingKey(ruleID string, kind RuleKind, scopeKey string, eventStart Date) (string, error) {
	if !ruleIDText.MatchString(ruleID) {
		return "", fmt.Errorf("%q is not a rule ID: use lowercase words joined by points, for example \"anomaly.spike\"", ruleID)
	}
	identity := scopeKey
	switch kind {
	case RuleEvent:
		if eventStart.IsZero() {
			return "", fmt.Errorf("finding of event rule %s has no event start: give the first day of the event", ruleID)
		}
		identity += "\x00" + eventStart.String()
	case RuleContinuous:
	default:
		return "", fmt.Errorf("rule %s has kind %q: use one of %v", ruleID, kind, kind.Values())
	}
	sum := sha256.Sum256([]byte(ruleID + "\x00" + identity))
	return ruleID + "." + hex.EncodeToString(sum[:8]), nil
}
