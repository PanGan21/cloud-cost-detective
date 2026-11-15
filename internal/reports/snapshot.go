package reports

import (
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// snapshotVersion changes when the form of Snapshot changes, so that a
// renderer can read stored snapshots of each version.
const snapshotVersion = 2

// savingsVersion is the first snapshot version with a savings section (milestone M5).
const savingsVersion = 2

// Snapshot holds all numbers and texts of a report at the time of export
// (section 5.7). Each format renders it, and the JSON format is the snapshot itself.
type Snapshot struct {
	Version       int                   `json:"version"`
	Title         string                `json:"title"`
	CreatedAt     time.Time             `json:"created_at"`
	Period        domain.Period         `json:"period"`
	ComparePeriod domain.Period         `json:"compare_period"`
	Statuses      []domain.ReviewStatus `json:"statuses"`
	Redacted      bool                  `json:"redacted"`
	// Scope is always all accounts of the workspace, the measure is always effective cost.
	Measure       domain.Measure `json:"measure"`
	ReferenceDate domain.Date    `json:"reference_date"`
	// TimeZone is the reporting time zone that shows the export time. Empty means UTC.
	TimeZone  string                        `json:"time_zone,omitempty"`
	Coverage  Coverage                      `json:"coverage"`
	Spend     []SpendGroup                  `json:"spend"`
	Daily     []analytics.TrendGroup        `json:"daily"`
	Changes   []analytics.ContributorsGroup `json:"changes"`
	ChangesBy domain.Dimension              `json:"changes_by"`
	// ChangesPeriods holds the periods of the changes, earlier first, when they are not the whole periods. They are
	// then the settled days of a period that is not complete and the same days of the comparison period (section 13.5.3).
	ChangesPeriods []analytics.PeriodStatus `json:"changes_periods,omitempty"`
	// ChangesTotals are the accounts whose changes show only their total, because one period has only the totals of
	// a quick start (section 5.4.2, "Origin kind").
	ChangesTotals []analytics.TotalsAccount `json:"changes_totals,omitempty"`
	AnalysisRun   *AnalysisRun              `json:"analysis_run,omitempty"`
	Findings      []Finding                 `json:"findings"`
	// FindingsOutside counts the findings with the selected statuses that the report does not include, because they are outside the period.
	FindingsOutside int `json:"findings_outside_period"`
	// SavingsTotals are the potential savings totals of the findings of the report. A snapshot of an earlier version
	// has none, so the download calculates them (savingsTotals).
	SavingsTotals []SavingsTotal `json:"savings_totals"`
	RulesNotRun   []RuleNote     `json:"rules_not_run"`
	Method        []string       `json:"method"`
	// AI holds one AI paragraph for each currency, when the user selected AI explanations.
	AI []AIParagraph `json:"ai,omitempty"`
	// AIAtExport is true in a preview with AI explanations. The preview never calls the model, so it says that export makes them.
	AIAtExport bool `json:"-"`
}

// Coverage is the data that the report reads.
type Coverage struct {
	FirstDate   domain.Date `json:"first_date"`
	DataEndDate domain.Date `json:"data_end_date"`
	// MissingDays are the days from FirstDate to DataEndDate with no data in any account.
	MissingDays          []domain.Date                `json:"missing_days,omitempty"`
	SettleWindowDays     int                          `json:"settle_window_days"`
	Period               analytics.PeriodStatus       `json:"period"`
	ComparePeriod        analytics.PeriodStatus       `json:"compare_period"`
	Accounts             []Account                    `json:"accounts"`
	Currencies           []analytics.CurrencyCoverage `json:"currencies"`
	TimeZones            []string                     `json:"time_zones"`
	PurchasesNotSpread   bool                         `json:"purchases_not_spread"`
	EffectiveCostMissing bool                         `json:"effective_cost_missing"`
}

// Account is one billing account of the workspace.
type Account struct {
	Provider         string      `json:"provider"`
	BillingAccountID string      `json:"billing_account_id"`
	FirstDate        domain.Date `json:"first_date"`
	LastDate         domain.Date `json:"last_date"`
}

// SpendGroup is the spend of one currency and one cost kind.
type SpendGroup struct {
	analytics.CostGroup
	Gross   domain.Money `json:"gross"`
	Credits domain.Money `json:"credits"`
	Refunds domain.Money `json:"refunds"`
	Net     domain.Money `json:"net"`
	// Compare has the net cost of the comparison period as A and of the period as B.
	Compare analytics.CompareValues `json:"compare"`
	// DataDayAverages compares the daily averages over the days with data. A
	// period with missing days compares only with these.
	DataDayAverages *analytics.DataDayAverages `json:"data_day_averages,omitempty"`
}

// AnalysisRun is the analysis run that last updated the findings.
type AnalysisRun struct {
	ID            int64        `json:"id"`
	FinishedAt    time.Time    `json:"finished_at"`
	ReferenceDate *domain.Date `json:"reference_date,omitempty"`
}

// Finding is one finding with its evidence, in the order of the Findings screen.
type Finding struct {
	Rank int `json:"rank"`
	// Key is empty in a redacted report, because it is a hash of the real scope.
	Key                string                `json:"key,omitempty"`
	RuleID             string                `json:"rule_id"`
	RuleName           string                `json:"rule_name"`
	Title              string                `json:"title"`
	Scope              domain.Scope          `json:"scope"`
	EventStart         *domain.Date          `json:"event_start,omitempty"`
	EventEnd           *domain.Date          `json:"event_end,omitempty"`
	FirstSeenAt        time.Time             `json:"first_seen_at"`
	Status             domain.ReviewStatus   `json:"status"`
	DetectionState     domain.DetectionState `json:"detection_state"`
	NoLongerDetectedAt *time.Time            `json:"no_longer_detected_at,omitempty"`
	EndedByLimits      bool                  `json:"ended_by_limits,omitempty"`
	Impact             domain.Money          `json:"impact"`
	ImpactLabel        domain.ImpactLabel    `json:"impact_label"`
	Priority           domain.Decimal        `json:"priority"`
	Confidence         domain.Confidence     `json:"confidence"`
	ConfidenceReasons  []string              `json:"confidence_reasons"`
	Risk               domain.Risk           `json:"risk"`
	RiskReasons        []string              `json:"risk_reasons"`
	Observation        domain.Observation    `json:"observation"`
	WhyItMatters       string                `json:"why_it_matters"`
	Evidence           []domain.EvidenceItem `json:"evidence"`
	MissingData        []string              `json:"missing_data"`
	NextSteps          domain.NextSteps      `json:"next_steps"`
	// Review is the latest review action that is not undone. Absent for a finding with none.
	Review *Review `json:"review,omitempty"`
	// Savings is the full savings estimate of an optimization finding. Absent for anomalies.
	Savings *Savings `json:"savings,omitempty"`
}

// Review is a review action of the user.
type Review struct {
	Action domain.ReviewAction  `json:"action"`
	Reason domain.DismissReason `json:"reason,omitempty"`
	// Note is the reason in the words of the user, for the reason other.
	Note string    `json:"note,omitempty"`
	At   time.Time `json:"at"`
}

// RuleNote is a rule that did not run, or that omitted some data, with the reasons.
type RuleNote struct {
	RuleID string `json:"rule_id"`
	Name   string `json:"name"`
	// Status is turned_off, missing_data, or not_enough_history, or evaluated when the rule only has notes.
	Status domain.RuleStatus `json:"status"`
	Reason string            `json:"reason,omitempty"`
	Notes  []string          `json:"notes,omitempty"`
}

// method is the text of the method appendix. The snapshot stores it, so that
// a later change of the text does not change a stored report.
var method = []string{
	"All amounts are effective cost: purchases such as reserved instances are spread over the months that they cover.",
	"The report covers all accounts of the workspace. It shows each currency separately and never converts or adds amounts in different currencies.",
	"Actual, estimated, and allocated costs stay separate. Estimated amounts have the mark \"est.\" and allocated amounts have the mark \"alloc.\".",
	"The tool calculates all money with exact decimals. It rounds a value only to show it, with the round-half-even method, to the minor units of its currency. A shown total can thus differ from the sum of its shown parts by one minor unit.",
	"The reference date is the data end date minus the settle window. If the data end date is the last day of a month, the reference date is the data end date. Days after the reference date are provisional, because cloud providers often add charges to them later. Rules do not use provisional days.",
	"The top changes compare the period with the comparison period by service. The price and volume split separates a change into more or less usage and a different price for each unit. It does this for each SKU that has a consumed quantity in the same unit in both periods. SKUs that exist in only one period are new or removed items.",
	"The report covers its period. It shows the findings whose event days overlap the period. A continuous finding has no event days. The report shows it when its detection span overlaps the period. The detection span starts at the lookback window of the analysis run that first found the finding. It ends at the reference date of the run that last found it.",
	"The report sorts findings by currency and then by priority: monthly impact × confidence factor (high 1.0, medium 0.6, low 0.3) × risk factor (low 1.0, medium 0.9, high 0.8). A month is 30.44 days. A one-time event counts at half its impact from 30 days after it ended, so costs that continue rank higher.",
	"The numbers in this report are a snapshot from the time of export. A later import does not change them.",
	"Next steps marked generic are general steps, because the tool has no steps for the cloud provider of the finding.",
	"This tool does not change your infrastructure. You decide on each next step.",
}
