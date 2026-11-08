// Package detection runs rules (section 5.4): the rule interface, the rule
// settings, and the runner that evaluates the rules of one analysis run.
package detection

import (
	"context"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// Rule is a deterministic function that reads data and makes zero or more findings.
type Rule interface {
	// ID is for example "anomaly.spike". A change to the finding key format needs a new ID.
	ID() string
	// Version changes when the logic changes.
	Version() string
	Kind() domain.RuleKind
	// Name is a short name in sentence case, for example "Spikes".
	Name() string
	// Description is one line that says what the rule detects.
	Description() string
	Requires() []domain.DataNeed
	// DefaultParams are the limits of the rule, in the order that the settings show them.
	DefaultParams() []Param
	Evaluate(ctx context.Context, rc RuleContext) (Result, error)
}

// EstimateSteps is a rule whose next steps use values of the savings estimate. After an assumption override, the
// findings component fills the steps again with the new estimate (section 5.6).
type EstimateSteps interface {
	// StepsOf returns the next steps of a finding on the scope. name is the short name of its resource.
	StepsOf(scope domain.Scope, name string, e savings.Estimate) (domain.NextSteps, error)
}

// Param is one limit of a rule.
type Param struct {
	Name        string
	Label       string
	Explanation string
	Unit        domain.ParamUnit
	Default     domain.Decimal
	Min, Max    *domain.Decimal
}

// Params are the values of the limits of a rule, by name.
type Params map[string]domain.Decimal

// RuleContext is what a rule reads. Each rule gets its numbers from Analytics.
type RuleContext struct {
	// Accounts holds the coverage of each account and currency. A rule
	// examines the data of an account up to the reference date of that account.
	Accounts []AccountCoverage
	// LookbackDays is the number of days that event rules examine. The window
	// of each account ends at the reference date of the account.
	LookbackDays int
	Params       Params
	// RuleParams holds the parameter values of each rule of the run, by rule ID, also of the rules that are off.
	// A rule can read the limits of another rule, for example optimize.oversized reads optimize.idle_compute.
	RuleParams map[string]Params
	Analytics  *analytics.Engine
	Available  []domain.DataNeed
	// SharedNames holds the resource names of the bill that more than one resource has (analytics.SharedNames).
	SharedNames map[string]bool
}

// Span returns the days from the first date of all accounts to the latest
// reference date, and false when no account has settled days.
func (rc RuleContext) Span() (domain.Period, bool) {
	if len(rc.Accounts) == 0 {
		return domain.Period{}, false
	}
	p := domain.Period{From: rc.Accounts[0].FirstDate, To: rc.Accounts[0].ReferenceDate}
	for _, a := range rc.Accounts[1:] {
		if a.FirstDate.Compare(p.From) < 0 {
			p.From = a.FirstDate
		}
		if a.ReferenceDate.Compare(p.To) > 0 {
			p.To = a.ReferenceDate
		}
	}
	return p, true
}

// Account returns the coverage of an account in a currency, and false when it has no settled days.
func (rc RuleContext) Account(a Account) (AccountCoverage, bool) {
	for _, c := range rc.Accounts {
		if c.Account == a {
			return c, true
		}
	}
	return AccountCoverage{}, false
}

// HistoryDays returns the largest number of settled days of one account:
// from its first date to its reference date.
func (rc RuleContext) HistoryDays() int {
	n := 0
	for _, a := range rc.Accounts {
		n = max(n, a.FirstDate.DaysUntil(a.ReferenceDate)+1)
	}
	return n
}

// Result is what a rule found in one analysis run.
type Result struct {
	Status domain.RuleStatus
	// Reason says in plain words why the rule did not run. Empty when the status is evaluated.
	Reason string
	// Notes say in plain words what an evaluated rule did not examine, so that the user knows it.
	Notes []string
	// Needs is the data that would let the rule run. For missing_data, and for not_enough_history when newer data lets the rule run.
	Needs []domain.DataNeed
	// HistoryDays and RequiredHistoryDays are set for not_enough_history.
	HistoryDays         int
	RequiredHistoryDays int
	Findings            []Finding
	// Examined are the resource IDs that an evaluated optimization rule examined. A finding of a
	// resource that the rule did not examine keeps its detection state (section 5.4.3, rule 5).
	Examined []string
}

// NotEnoughHistory is the result of a rule that needs more days of data.
func NotEnoughHistory(have, need int) Result {
	return Result{
		Status: domain.RuleNotEnoughHistory, HistoryDays: have, RequiredHistoryDays: need,
		Reason: notEnoughHistoryText(have, need),
	}
}

// Finding is one result of a rule, before the findings component gives it
// its key, its priority, and its lifecycle.
type Finding struct {
	Scope domain.Scope
	// EventStart and EventEnd are set for event rules only.
	EventStart        *domain.Date
	EventEnd          *domain.Date
	Title             string
	Observation       domain.Observation
	WhyItMatters      string
	Evidence          []domain.EvidenceItem
	Impact            domain.Money
	ImpactLabel       domain.ImpactLabel
	Confidence        domain.Confidence
	ConfidenceReasons []string
	Risk              domain.Risk
	RiskReasons       []string
	MissingData       []string
	NextSteps         domain.NextSteps
	// SameEventAs are the findings of other rules that would show the same
	// event. The runner omits this finding when one of them is in the
	// run and shares a day with it.
	SameEventAs []Ref
	// Savings is the estimate of an optimization finding with the default
	// assumptions. The findings component applies the overrides of the user.
	Savings *savings.Estimate
}

// Ref names the finding of a rule on a scope.
type Ref struct {
	RuleID string
	Scope  domain.Scope
}
