package rules

import (
	"context"
	"errors"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// unitRateChange finds an increase of the effective cost for each unit of a
// SKU: each 7-day window against the 28 days before it (section 5.4.2).
type unitRateChange struct{}

func (unitRateChange) ID() string            { return "anomaly.unit_rate_change" }
func (unitRateChange) Version() string       { return "1.3" }
func (unitRateChange) Kind() domain.RuleKind { return domain.RuleEvent }
func (unitRateChange) Name() string          { return "Unit price changes" }
func (unitRateChange) Description() string {
	return "An increase of the cost for each unit of a SKU, for example a new price or an expired discount."
}
func (unitRateChange) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedCostDaily, domain.NeedConsumedQuantity}
}
func (unitRateChange) DefaultParams() []detection.Param {
	return []detection.Param{
		param("min_change_percent", "Minimum change", "The cost for each unit must change at least this much.",
			domain.ParamPercent, "10", "1", "1000"),
		param("min_amount", "Minimum amount", "The extra cost of the last 30 days at the new price must be at least this amount.",
			domain.ParamCurrencyUnits, "5", "0", "1000000"),
	}
}

// Windows of the rule: a 7-day window against the 28 days before it, and the
// 30 days of quantity of the impact (section 5.4.4).
const (
	rateWindow   = 7
	rateBaseline = 28
	rateHistory  = rateWindow + rateBaseline
	impactDays   = 30
)

// rateCheck is the result of one day: the window that ends on the day against its baseline.
type rateCheck struct {
	pass         bool
	before       domain.Decimal
	baseFrom, to int
}

func (r unitRateChange) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	minChange, err1 := decimal(rc.Params, "min_change_percent")
	minAmount, err2 := decimal(rc.Params, "min_amount")
	if err := errors.Join(err1, err2); err != nil {
		return detection.Result{}, err
	}
	if have := rc.HistoryDays(); have < rateHistory {
		return detection.NotEnoughHistory(have, rateHistory), nil
	}
	groups, err := fetchGroups(ctx, rc, skuDims, costFilters(false), true)
	if err != nil {
		return detection.Result{}, err
	}
	groups, note, err := oneUnit(groups)
	if err != nil {
		return detection.Result{}, err
	}
	res := detection.Result{Status: domain.RuleEvaluated, Notes: notes(note)}
	for _, g := range groups {
		checks := scanRates(g, minChange, minAmount)
		pass := make([]bool, len(checks))
		for i, c := range checks {
			pass[i] = c.pass
		}
		ss := spans(pass)
		prevStart := -1
		for k, sp := range ss {
			start := changeStart(g.days, checks[sp.start], sp.start, minChange, prevStart)
			before, ok := rate(g.days, start-rateBaseline, start-1)
			if !ok || before.Sign() <= 0 || !risenOn(g.days, start, before, minChange) {
				continue
			}
			prevStart = start
			// The next span starts the next change, so the event ends on the day before it.
			limit := g.days.len() - 1
			if k+1 < len(ss) {
				next := ss[k+1].start
				limit = max(start, changeStart(g.days, checks[next], next, minChange, start)-1)
			}
			end := priceEnd(g.days, start, limit, before, minChange)
			if !inLookback(rc, g, end) {
				continue
			}
			dr, err := r.draft(g, start, end, before, minChange)
			if err != nil {
				return detection.Result{}, err
			}
			if err := addFinding(ctx, rc, r.ID(), &res, dr); err != nil {
				return detection.Result{}, err
			}
		}
	}
	return res, nil
}

// rate returns the cost for each unit of the days from i to j, and false when they have no quantity.
func rate(d days, i, j int) (domain.Decimal, bool) {
	q := sum(d.quantity, i, j)
	if q.Sign() <= 0 {
		return zero, false
	}
	return sum(d.cost, i, j).Quo(q), true
}

// increased reports whether the rate rose at least min percent above before.
func increased(rate, before, minChange domain.Decimal) bool {
	diff := rate.Sub(before)
	return diff.Sign() > 0 && diff.Mul(hundred).CmpTo(before.Mul(minChange)) >= 0
}

// risenOn reports whether the rate of day j rose at least minChange percent above before.
func risenOn(d days, j int, before, minChange domain.Decimal) bool {
	r, ok := rate(d, j, j)
	return ok && increased(r, before, minChange)
}

// scanRates checks each day of the whole history, so that the start of a
// change does not depend on the lookback window.
func scanRates(g group, minChange, minAmount domain.Decimal) []rateCheck {
	d := g.days
	checks := make([]rateCheck, d.len())
	for i := rateHistory - 1; i < d.len(); i++ {
		after, okA := rate(d, i-rateWindow+1, i)
		c := rateCheck{baseFrom: i - rateHistory + 1, to: i - rateWindow}
		before, okB := rate(d, c.baseFrom, c.to)
		if !okA || !okB || before.Sign() <= 0 || !increased(after, before, minChange) || d.mixed(c.baseFrom, i) {
			continue
		}
		c.before = before
		extra := after.Sub(before).Mul(sum(d.quantity, i-impactDays+1, i))
		c.pass = extra.CmpTo(minAmount) >= 0
		checks[i] = c
	}
	return checks
}

// changeStart returns the first day of the window of the first passing day
// whose own rate passes the limit. Thus the event starts on the day of the
// new price, not on the day that the 7-day window first notices it. The start
// depends only on the days up to the first passing day, so more data never
// moves it.
func changeStart(d days, first rateCheck, i int, minChange domain.Decimal, after int) int {
	for j := max(i-rateWindow+1, after+1); j <= i; j++ {
		if risenOn(d, j, first.before, minChange) {
			return j
		}
	}
	return i
}

// priceEnd returns the last day from start to limit whose own rate is at
// least minChange percent above before. A dip of fewer than 7 days with usage
// does not end the event: one cheaper day is noise in a price that holds. A
// day with no usage does not count.
func priceEnd(d days, start, limit int, before, minChange domain.Decimal) int {
	end, dip := start, 0
	for j := start + 1; j <= limit && dip < rateWindow; j++ {
		if _, ok := rate(d, j, j); !ok {
			continue
		}
		if risenOn(d, j, before, minChange) {
			end, dip = j, 0
			continue
		}
		dip++
	}
	return end
}

// draft compares the days from start to end whose own price held the rise
// with the 28 days just before start. The days of a dip do not lower the new
// price, so the values of an event change only when it gets more days.
func (unitRateChange) draft(g group, start, end int, before, minChange domain.Decimal) (draft, error) {
	d := g.days
	p := d.period(start, end)
	cost, quantity := zero, zero
	held := 0
	for j := start; j <= end; j++ {
		if risenOn(d, j, before, minChange) {
			cost, quantity, held = cost.Add(d.cost[j]), quantity.Add(d.quantity[j]), held+1
		}
	}
	after := cost.Quo(quantity).Round(scale)
	last := d.len() - 1
	recent := sum(d.quantity, last-impactDays+1, last)
	impact := after.Sub(before).Mul(recent)
	unit := g.series.Unit
	rel := after.Sub(before).Quo(before).Round(scale)
	baseFrom := start - rateBaseline
	base := d.period(baseFrom, start-1)
	var rf refs
	dr := draft{
		group: g, event: &p, label: domain.ImpactIfItContinues, impact: g.money(impact), riskPeriod: p, baseRisk: domain.RiskLow,
		riskReason: "The next steps start with an investigation. Nothing changes until you decide.",
		title: fmt.Sprintf("Price for each unit of %s in %s rose %s from %s", g.subject(), g.account(),
			percentText(rel), dayText(p.From)),
		why: fmt.Sprintf("A higher price for each unit often means that a discount or a commitment ended, or that the list price changed. "+
			"At the usage of the last 30 days, it costs %s more each month.", moneyText(g.money(impact))),
		strength: fmt.Sprintf("The new price held on %s since %s.", plural(held, "day"), fullDayText(p.From)),
	}
	rateValue := func(r domain.Decimal) domain.ObservedValue {
		rounded := roundRate(r, g.currency())
		return domain.ObservedValue{Number: &rounded, Unit: rateUnit(g.currency(), unit)}
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("%s in %s cost %s on the %s with the new price %s. In the %d days before, it cost %s.",
			g.subject(), g.account(), rateText(after, g.currency(), unit), plural(held, "day"), fullSpanText(p), rateBaseline,
			rateText(before, g.currency(), unit)),
		Observed: rateValue(after), Baseline: ptr(rateValue(before)), Difference: ptr(rateValue(after.Sub(before))), ChangeRatio: &rel,
		Period: p, BaselinePeriod: &base,
		Method: fmt.Sprintf("Effective cost for each unit in each %d-day window against the %d days before that window. "+
			"The change lasts while the cost for each unit of each day stays above the limit.", rateWindow, rateBaseline),
		Chart:         rf.trend(g.query, domain.Period{From: base.From, To: d.date(last)}, domain.GrainDay),
		ChartBaseline: ptr(g.money(sum(d.cost, baseFrom, start-1).Quo(domain.DecimalOf(rateBaseline)))),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Cost for each unit", Value: rateValue(after), Previous: ptr(rateValue(before)), QueryRef: rf.compare(g.query, base, p)},
		{ID: "E2", Label: "Usage in the last 30 days", Value: numberValue(recent, lowerUnit(unit)),
			QueryRef: rf.records(g.query, d.period(last-impactDays+1, last))},
		{ID: "E3", Label: "Extra cost in the last 30 days at the new price", Value: moneyValue(g.money(impact)),
			QueryRef: rf.trend(g.query, d.period(last-impactDays+1, last), domain.GrainDay)},
	}
	dr.daysWithNoData(d.gaps(baseFrom, end), "around the change")
	return dr, rf.err
}
