package rules

import (
	"context"
	"fmt"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// usageChange finds days with much more usage of a SKU than usual: the
// method of the spike rule on the daily consumed quantity (section 5.4.2).
type usageChange struct{}

func (usageChange) ID() string            { return "anomaly.usage_change" }
func (usageChange) Version() string       { return "1.2" }
func (usageChange) Kind() domain.RuleKind { return domain.RuleEvent }
func (usageChange) Name() string          { return "Usage changes" }
func (usageChange) Description() string {
	return "A day with much more usage of a SKU than usual."
}
func (usageChange) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedCostDaily, domain.NeedConsumedQuantity}
}
func (usageChange) DefaultParams() []detection.Param { return spikeParams() }

func (r usageChange) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	l, err := readSpikeLimits(rc.Params)
	if err != nil {
		return detection.Result{}, err
	}
	if have := rc.HistoryDays(); have < l.history {
		return detection.NotEnoughHistory(have, l.history), nil
	}
	sp, err := fetchSpends(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	groups, err := fetchGroups(ctx, rc, skuDims, costFilters(true), true)
	if err != nil {
		return detection.Result{}, err
	}
	groups, note, err := oneUnit(groups)
	if err != nil {
		return detection.Result{}, err
	}
	services, err := skuServices(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	res := detection.Result{Status: domain.RuleEvaluated, Notes: notes(note)}
	for _, g := range groups {
		d := g.days
		checks := scanDays(g, d.quantity, l, sp, func(i int, usual domain.Decimal) domain.Decimal {
			if d.quantity[i].Sign() <= 0 {
				return zero
			}
			return d.quantity[i].Sub(usual).Mul(d.cost[i]).Quo(d.quantity[i])
		})
		for _, e := range events(checks) {
			if !inLookback(rc, g, e.end) {
				continue
			}
			dr, err := r.draft(g, e)
			if err != nil {
				return detection.Result{}, err
			}
			f, err := finish(ctx, rc, r.ID(), dr)
			if err != nil {
				return detection.Result{}, err
			}
			f.SameEventAs = spikeRefs(g, services[skuOf(g)])
			res.Findings = append(res.Findings, f)
		}
	}
	return res, nil
}

// skuServices returns the services of each SKU.
func skuServices(ctx context.Context, rc detection.RuleContext) (map[string][]string, error) {
	pairs, err := fetchGroups(ctx, rc, append(slices.Clone(skuDims), domain.DimensionService), costFilters(true), true)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, g := range pairs {
		k, s := skuOf(g), g.value(domain.DimensionService)
		if !slices.Contains(out[k], s) {
			out[k] = append(out[k], s)
		}
	}
	return out, nil
}

// skuOf identifies the SKU of a group in its account.
func skuOf(g group) string {
	return g.value(domain.DimensionProvider) + "\x00" + g.account() + "\x00" + g.value(domain.DimensionSKU)
}

// spikeRefs names the spike findings of the services of the SKU of g. A
// spike finding on the same day already shows the event, so a usage finding
// would show it twice.
func spikeRefs(g group, services []string) []detection.Ref {
	out := make([]detection.Ref, 0, len(services))
	for _, s := range services {
		out = append(out, detection.Ref{RuleID: spike{}.ID(), Scope: domain.Scope{
			Currencies: g.scope.Currencies, CostKinds: g.scope.CostKinds,
			Filters: []domain.Filter{
				{Dimension: domain.DimensionProvider, Values: []string{g.value(domain.DimensionProvider)}},
				{Dimension: domain.DimensionBillingAccount, Values: []string{g.account()}},
				{Dimension: domain.DimensionService, Values: []string{s}},
			},
		}})
	}
	return out
}

func (usageChange) draft(g group, e event) (draft, error) {
	d := g.days
	p := d.period(e.start, e.end)
	unit := lowerUnit(g.series.Unit)
	impact, label := spikeImpact(e, d.len()-1)
	var rf refs
	chart := e.chart(d)
	dr := draft{
		group: g, event: &p, label: label, impact: g.money(impact), riskPeriod: p, baseRisk: domain.RiskLow,
		title: fmt.Sprintf("Usage of %s in %s rose %s", g.subject(), g.account(), spanText(p)),
		why: fmt.Sprintf("More usage than usual often comes from more traffic, a new job, or a retry loop. "+
			"The extra usage cost about %s.", moneyText(g.money(e.excess))),
		riskReason: "The next steps start with an investigation. Nothing changes until you decide.",
		strength:   scoreText(e.top, "usage"),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("Usage of %s in %s was %s %s %s. The usual usage %s is %s %s. The extra usage cost about %s.",
			g.subject(), g.account(), quantityText(e.value), unit, fullSpanText(p), usualWords(p),
			quantityText(e.usual), unit, moneyText(g.money(e.excess))),
		Observed: numberValue(e.value, unit), Baseline: ptr(numberValue(e.usual, unit)),
		Difference: ptr(numberValue(e.value.Sub(e.usual), unit)), ChangeRatio: ratio(e.usual, e.value),
		Period: p, BaselinePeriod: baselinePeriod(d, e.first), Method: spikeMethod(e.first, "daily usage"),
		Chart: rf.trend(g.query, chart, domain.GrainDay),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Usage " + spanText(p), Value: numberValue(e.value, unit), Previous: ptr(numberValue(e.usual, unit)),
			QueryRef: rf.records(g.query, p)},
		{ID: "E2", Label: scoreLabel(e.first), Value: scoreValue(e.top), QueryRef: rf.records(g.query, *baselinePeriod(d, e.first))},
		{ID: "E3", Label: "Cost of the extra usage", Value: moneyValue(g.money(e.excess)), QueryRef: rf.records(g.query, p)},
	}
	weekdayHistory(&dr, e)
	return dr, rf.err
}

// quantityText shows a quantity with 3 decimal places.
func quantityText(q domain.Decimal) string { return q.Round(3).String() }
