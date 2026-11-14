package rules

import (
	"context"
	"errors"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// newCost finds a service or a resource whose first cost is inside the
// lookback window (section 5.4.2).
type newCost struct{}

func (newCost) ID() string            { return "anomaly.new_cost" }
func (newCost) Version() string       { return "1.2" }
func (newCost) Kind() domain.RuleKind { return domain.RuleEvent }
func (newCost) Name() string          { return "New costs" }
func (newCost) Description() string {
	return "A new service or resource with significant cost."
}
func (newCost) Requires() []domain.DataNeed { return []domain.DataNeed{domain.NeedCostDaily} }
func (newCost) DefaultParams() []detection.Param {
	return []detection.Param{
		param("min_share_of_monthly_percent", "Minimum share of monthly spend",
			"A new cost is a finding when its cost since the first day reaches this part of the monthly usage cost of its account. A cost that reaches the minimum amount is also a finding.",
			domain.ParamPercent, "2", "0", "100"),
		param("min_amount", "Minimum amount",
			"A new cost is a finding when its cost since the first day reaches this amount, or the share of monthly spend.",
			domain.ParamCurrencyUnits, "20", "0", "1000000"),
		param("min_history_days", "Minimum history",
			"The days of data before the first day of a cost, so that the cost is really new.", domain.ParamDays, "14", "7", "90"),
	}
}

// recentDays is the number of last settled days that the impact of a new cost averages (section 5.4.4).
const recentDays = 7

type newCostLimits struct {
	share, amount domain.Decimal
	history       int
}

func (r newCost) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	share, err1 := decimal(rc.Params, "min_share_of_monthly_percent")
	amount, err2 := decimal(rc.Params, "min_amount")
	history, err3 := whole(rc.Params, "min_history_days")
	if err := errors.Join(err1, err2, err3); err != nil {
		return detection.Result{}, err
	}
	l := newCostLimits{share: share, amount: amount, history: history}
	if have := rc.HistoryDays(); have <= l.history {
		return detection.NotEnoughHistory(have, l.history+1), nil
	}
	sp, err := fetchSpends(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	starts, err := accountStarts(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	services, err := fetchGroups(ctx, rc, serviceDims, costFilters(false), false)
	if err != nil {
		return detection.Result{}, err
	}
	resources, err := fetchGroups(ctx, rc, resourceDims, costFilters(false), false)
	if err != nil {
		return detection.Result{}, err
	}
	res := detection.Result{Status: domain.RuleEvaluated}
	var newServices []group
	for _, g := range services {
		if first, ok := r.isNew(rc, g, l, sp, starts); ok {
			newServices = append(newServices, g)
			if err := r.add(ctx, rc, &res, g, first, starts); err != nil {
				return detection.Result{}, err
			}
		}
	}
	for _, g := range resources {
		first, ok := r.isNew(rc, g, l, sp, starts)
		if !ok || hasParent(g, newServices, serviceDims) {
			continue
		}
		if err := r.add(ctx, rc, &res, g, first, starts); err != nil {
			return detection.Result{}, err
		}
	}
	return res, nil
}

func hasParent(g group, parents []group, dims []domain.Dimension) bool {
	for _, p := range parents {
		if sameParent(g, p, dims) {
			return true
		}
	}
	return false
}

// accountStarts returns the index of the first day with cost of each account and currency.
func accountStarts(ctx context.Context, rc detection.RuleContext) (map[detection.Account]int, error) {
	groups, err := fetchGroups(ctx, rc, accountDims, costFilters(false), false)
	if err != nil {
		return nil, err
	}
	out := map[detection.Account]int{}
	for _, g := range groups {
		k := g.cov.Account
		first := g.days.firstCost()
		if v, ok := out[k]; first >= 0 && (!ok || first < v) {
			out[k] = first
		}
	}
	return out, nil
}

// isNew reports whether the first cost of the group is inside the lookback
// window, after enough days of data of its account, and large enough.
func (newCost) isNew(rc detection.RuleContext, g group, l newCostLimits, sp spends, starts map[detection.Account]int) (int, bool) {
	d := g.days
	first := d.firstCost()
	start, ok := starts[g.cov.Account]
	if g.byKind() {
		// The names of services and resources change with the origin kind (section 5.4.2, rule 2).
		start = max(start, d.kindChange(first))
	}
	if first < 0 || !ok || !inLookback(rc, g, first) || first-start < l.history {
		return 0, false
	}
	last := d.len() - 1
	total := sum(d.cost, first, last)
	if total.Sign() <= 0 {
		return 0, false
	}
	big := total.CmpTo(l.amount) >= 0 || total.CmpTo(share(sp.at(g, last), l.share)) >= 0
	return first, big
}

func (r newCost) add(ctx context.Context, rc detection.RuleContext, res *detection.Result, g group, first int, starts map[detection.Account]int) error {
	dr, err := r.draft(g, first, starts[g.cov.Account])
	if err != nil {
		return err
	}
	return addFinding(ctx, rc, r.ID(), res, dr)
}

func (newCost) draft(g group, first, accountStart int) (draft, error) {
	d := g.days
	last := d.len() - 1
	end := last
	for d.cost[end].Sign() <= 0 {
		end--
	}
	p := d.period(first, end)
	total := sum(d.cost, first, last)
	from := max(first, last-recentDays+1)
	daily := sum(d.cost, from, last).Quo(domain.DecimalOf(int64(last - from + 1)))
	impact := daily.Mul(monthDays)
	kind := "service"
	if g.value(domain.DimensionResource) != "" {
		kind = "resource"
	}
	before := first - accountStart
	var rf refs
	chart := d.period(accountStart, last)
	dr := draft{
		group: g, event: &p, label: domain.ImpactIfItContinues, impact: g.money(impact), riskPeriod: d.period(first, last),
		baseRisk:   domain.RiskMedium,
		riskReason: "A next step can delete resources. Make sure that nobody needs them first.",
		title:      fmt.Sprintf("New %s: %s in %s, %s since %s", kind, g.subject(), g.account(), moneyText(g.money(total)), dayText(p.From)),
		why: fmt.Sprintf("A new service or resource often comes from a new project, or from a test that nobody stopped. "+
			"At the current level it adds about %s each month.", moneyText(g.money(impact))),
		strength: fmt.Sprintf("The %s had no cost in the %s of data before %s.", kind, plural(before, "day"), fullDayText(p.From)),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("%s in %s had no cost before %s. Since then it cost %s, about %s each day in the last %s.",
			g.subject(), g.account(), fullDayText(p.From), moneyText(g.money(total)), moneyText(g.money(daily)),
			plural(last-from+1, "day")),
		Observed: moneyValue(g.money(total)), Baseline: ptr(moneyValue(g.money(zero))), Difference: ptr(moneyValue(g.money(total))),
		Period: d.period(first, last), BaselinePeriod: ptr(d.period(accountStart, first-1)),
		Method: "First day with cost inside the lookback window", Chart: rf.trend(g.query, chart, domain.GrainDay),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Cost since " + dayText(p.From), Value: moneyValue(g.money(total)),
			QueryRef: rf.records(g.query, d.period(first, last)), ValueIsTotal: true},
		{ID: "E2", Label: "Average daily cost, last " + plural(last-from+1, "day"), Value: moneyValue(g.money(daily)),
			QueryRef: rf.records(g.query, d.period(from, last))},
		{ID: "E3", Label: "Days of data with no cost before the first day", Value: numberValue(domain.DecimalOf(int64(before)), "days"),
			QueryRef: rf.records(g.query, d.period(accountStart, first-1)), NoRecordsExpected: true},
	}
	if n := last - first + 1; n < recentDays {
		dr.lower = append(dr.lower, fmt.Sprintf("The cost started %s ago, so its daily level is not settled yet.", plural(n, "day")))
		dr.missingData = append(dr.missingData, "More days of data after the first day, to know the daily level.")
	}
	return dr, rf.err
}
