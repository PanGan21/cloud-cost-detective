package rules

import (
	"context"
	"errors"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/stats"
)

// sustainedGrowth finds steady growth of the weekly cost of a service or a
// resource (section 5.4.2).
type sustainedGrowth struct{}

func (sustainedGrowth) ID() string            { return "anomaly.sustained_growth" }
func (sustainedGrowth) Version() string       { return "1.2" }
func (sustainedGrowth) Kind() domain.RuleKind { return domain.RuleContinuous }
func (sustainedGrowth) Name() string          { return "Sustained growth" }
func (sustainedGrowth) Description() string {
	return "Steady growth of the weekly cost of a service or a resource, for example storage or logs."
}
func (sustainedGrowth) Requires() []domain.DataNeed { return []domain.DataNeed{domain.NeedCostDaily} }
func (sustainedGrowth) DefaultParams() []detection.Param {
	return []detection.Param{
		param("min_history_weeks", "Minimum history",
			"The full weeks of cost before the current week that the rule needs.",
			domain.ParamWeeks, "6", "6", "52"),
		param("min_weekly_growth_percent", "Minimum growth each week",
			"The growth each week, from a trend line that one unusual week does not move, as a part of the cost of the first week.",
			domain.ParamPercent, "5", "1", "100"),
		param("min_growth_weeks", "Minimum weeks with growth", "Of the last 6 weeks, at least this many must grow.",
			domain.ParamWeeks, "4", "1", "6"),
		minAmountParam("5"),
	}
}

// recentWeeks is the number of last weeks in which the rule counts the weeks
// with growth. It is also the age in weeks of the week of the impact. Both need
// recentWeeks weeks before the current week, so min_history_weeks is at least this.
const recentWeeks = 6

type growthLimits struct {
	weeks, growthWeeks int
	growth, amount     domain.Decimal
}

func readGrowthLimits(p detection.Params) (growthLimits, error) {
	weeks, err1 := whole(p, "min_history_weeks")
	growthWeeks, err2 := whole(p, "min_growth_weeks")
	growth, err3 := decimal(p, "min_weekly_growth_percent")
	amount, err4 := decimal(p, "min_amount")
	return growthLimits{weeks: weeks, growthWeeks: growthWeeks, growth: growth, amount: amount}, errors.Join(err1, err2, err3, err4)
}

// trendFit is the weekly cost of a group and its trend line (a Theil-Sen fit).
type trendFit struct {
	weeks       []domain.Decimal
	firstIndex  int // the day index where the first week starts
	slope, base domain.Decimal
	growth      domain.Decimal
	growing     int // weeks with growth among the last 6 weeks
	counted     int
	impact      domain.Decimal
	gaps        int
}

func (r sustainedGrowth) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	l, err := readGrowthLimits(rc.Params)
	if err != nil {
		return detection.Result{}, err
	}
	if have, need := rc.HistoryDays(), 7*(l.weeks+1); have < need {
		return detection.NotEnoughHistory(have, need), nil
	}
	services, err := fetchGroups(ctx, rc, serviceDims, costFilters(false), false)
	if err != nil {
		return detection.Result{}, err
	}
	resources, err := fetchGroups(ctx, rc, resourceDims, costFilters(false), false)
	if err != nil {
		return detection.Result{}, err
	}
	var grown []group
	var fits []trendFit
	for _, g := range resources {
		if fit, ok := fitGrowth(g, l); ok {
			grown, fits = append(grown, g), append(fits, fit)
		}
	}
	// The rule omits a service with a growing resource, because the resource finding is more precise.
	for _, g := range services {
		if fit, ok := fitGrowth(g, l); ok && !hasParent(g, grown, serviceDims) {
			grown, fits = append(grown, g), append(fits, fit)
		}
	}
	res := detection.Result{Status: domain.RuleEvaluated}
	for i, g := range grown {
		dr, err := r.draft(g, fits[i])
		if err != nil {
			return detection.Result{}, err
		}
		if err := addFinding(ctx, rc, r.ID(), &res, dr); err != nil {
			return detection.Result{}, err
		}
	}
	return res, nil
}

// fitGrowth sums the cost of the full 7-day weeks that end at the reference
// date, from the first week with cost, and checks the limits. It needs the
// current week and l.weeks weeks before it.
func fitGrowth(g group, l growthLimits) (trendFit, bool) {
	d := g.days
	first := d.firstCost()
	if first < 0 {
		return trendFit{}, false
	}
	n := (d.len() - first) / 7
	if n < max(l.weeks, recentWeeks)+1 {
		return trendFit{}, false
	}
	fit := trendFit{firstIndex: d.len() - 7*n}
	if g.byKind() && d.mixed(fit.firstIndex, d.len()-1) {
		return trendFit{}, false
	}
	points := make([]stats.Point, n)
	for k := range n {
		from := fit.firstIndex + 7*k
		w := sum(d.cost, from, from+6)
		fit.weeks = append(fit.weeks, w)
		fit.gaps += d.gaps(from, from+6)
		points[k] = stats.Point{X: domain.DecimalOf(int64(k)), Y: w}
	}
	slope, base, err := stats.TheilSen(points)
	if err != nil || base.Sign() <= 0 {
		return trendFit{}, false
	}
	fit.slope, fit.base, fit.growth = slope, base, slope.Quo(base)
	for k := n - recentWeeks; k < n; k++ {
		fit.counted++
		if fit.weeks[k].CmpTo(fit.weeks[k-1]) > 0 {
			fit.growing++
		}
	}
	// Impact: (current daily cost − daily cost 6 weeks ago) × 30.44 (section 5.4.4).
	past := fit.weeks[n-1-recentWeeks]
	fit.impact = fit.weeks[n-1].Sub(past).Quo(domain.DecimalOf(7)).Mul(monthDays)
	ok := fit.growth.Mul(hundred).CmpTo(l.growth) >= 0 && fit.growing >= l.growthWeeks && fit.impact.CmpTo(l.amount) >= 0
	return fit, ok
}

func (sustainedGrowth) draft(g group, fit trendFit) (draft, error) {
	d := g.days
	n := len(fit.weeks)
	lastWeek := d.period(d.len()-7, d.len()-1)
	firstWeek := d.period(fit.firstIndex, fit.firstIndex+6)
	window := d.period(fit.firstIndex, d.len()-1)
	// Each counted week compares with the week before it, so the counted weeks read one week more.
	recent := d.period(d.len()-7*(fit.counted+1), d.len()-1)
	firstCost, lastCost := fit.weeks[0], fit.weeks[n-1]
	var rf refs
	dr := draft{
		group: g, label: domain.ImpactAddedEachMonth, impact: g.money(fit.impact), riskPeriod: lastWeek,
		baseRisk:   domain.RiskMedium,
		riskReason: "A retention or lifecycle rule deletes old data. Make sure that nothing reads it.",
		title: fmt.Sprintf("Cost of %s in %s grew about %s each week for %s", g.subject(), g.account(),
			moneyText(g.money(fit.slope)), plural(n, "week")),
		why: fmt.Sprintf("Storage, logs, and data transfer often continue to grow until someone sets a retention or lifecycle rule. "+
			"At this rate the cost grows by about %s each week.", moneyText(g.money(fit.slope))),
		strength: fmt.Sprintf("The cost grew in %d of the last %s.", fit.growing, plural(fit.counted, "week")),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("Weekly cost of %s in %s rose from %s to %s in %s. It grew in %d of the last %s.",
			g.subject(), g.account(), moneyText(g.money(firstCost)), moneyText(g.money(lastCost)), plural(n, "week"),
			fit.growing, plural(fit.counted, "week")),
		Observed: moneyValue(g.money(lastCost)), Baseline: ptr(moneyValue(g.money(firstCost))),
		Difference: ptr(moneyValue(g.money(lastCost.Sub(firstCost)))), ChangeRatio: ratio(firstCost, lastCost),
		Period: lastWeek, BaselinePeriod: &firstWeek,
		Method: fmt.Sprintf("Trend line of the weekly cost of %s. One unusual week does not move it.", plural(n, "week")),
		Chart:  rf.weeks(g.query, window),
	}
	slope := moneyValue(g.money(fit.slope))
	slope.Unit = "a week"
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Weekly cost, first and last week", Value: moneyValue(g.money(lastCost)),
			Previous: ptr(moneyValue(g.money(firstCost))), QueryRef: rf.compare(g.query, firstWeek, lastWeek), ValueIsTotal: true},
		{ID: "E2", Label: "Growth each week", Value: slope, QueryRef: rf.records(g.query, window)},
		{ID: "E3", Label: fmt.Sprintf("Weeks with growth in the last %s, each against the week before", plural(fit.counted, "week")),
			Value: numberValue(domain.DecimalOf(int64(fit.growing)), "weeks"), QueryRef: rf.records(g.query, recent)},
	}
	if n < 2*recentWeeks {
		dr.lower = append(dr.lower, fmt.Sprintf("Only %s of history, so a short increase can look like steady growth.", plural(n, "week")))
		dr.missingData = append(dr.missingData, fmt.Sprintf("%d weeks of history, to see if the growth continues.", 2*recentWeeks))
	}
	dr.daysWithNoData(fit.gaps, "in these weeks")
	return dr, rf.err
}
