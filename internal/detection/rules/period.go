package rules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// periodChange compares the last full month and the last full week with the
// period before (section 5.4.2). It does not scan the history.
type periodChange struct{}

func (periodChange) ID() string            { return "anomaly.period_change" }
func (periodChange) Version() string       { return "1.0" }
func (periodChange) Kind() domain.RuleKind { return domain.RuleEvent }
func (periodChange) Name() string          { return "Period changes" }
func (periodChange) Description() string {
	return "A large increase of the daily average cost in the last full month or week, compared with the period before."
}
func (periodChange) Requires() []domain.DataNeed { return []domain.DataNeed{domain.NeedCostDaily} }
func (periodChange) DefaultParams() []detection.Param {
	return []detection.Param{
		param("min_change_percent", "Minimum change", "The daily average must change at least this much. Smaller changes are normal.",
			domain.ParamPercent, "10", "1", "1000"),
		minShareParam("1"),
	}
}

// comparison is a period and the period before it.
type comparison struct {
	a, b domain.Period
	// name is the period in words, for example "September 2026" or "the week of Sep 28".
	name, nameA string
}

// comparisons returns the last full month and the last full week (Monday to
// Sunday) that end on or before the reference date, with the period before
// each. A comparison whose earlier period starts before the first date is left out.
func comparisons(first, ref domain.Date) []comparison {
	var out []comparison
	t := ref.Time()
	monthEnd := ref
	if ref.AddDays(1).Time().Month() == t.Month() {
		monthEnd = domain.NewDate(t.Year(), t.Month(), 0)
	}
	mt := monthEnd.Time()
	b := domain.Period{From: domain.NewDate(mt.Year(), mt.Month(), 1), To: monthEnd}
	a := domain.Period{From: domain.NewDate(mt.Year(), mt.Month()-1, 1), To: b.From.AddDays(-1)}
	if first.Compare(a.From) <= 0 {
		out = append(out, comparison{a: a, b: b, name: monthName(b.From), nameA: monthName(a.From)})
	}
	sunday := lastSunday(ref)
	wb := domain.Period{From: sunday.AddDays(-6), To: sunday}
	wa := domain.Period{From: wb.From.AddDays(-7), To: wb.From.AddDays(-1)}
	if first.Compare(wa.From) <= 0 {
		out = append(out, comparison{a: wa, b: wb, name: "the week of " + dayText(wb.From), nameA: "the week of " + dayText(wa.From)})
	}
	return out
}

func monthName(d domain.Date) string { return d.Time().Format("January 2006") }

// change is the comparison of one group.
type change struct {
	c                  comparison
	sumA, sumB         domain.Decimal
	avgA, avgB, impact domain.Decimal
	gaps               int
}

func (r periodChange) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	minChange, err1 := decimal(rc.Params, "min_change_percent")
	minShare, err2 := decimal(rc.Params, "min_share_of_monthly_percent")
	if err := errors.Join(err1, err2); err != nil {
		return detection.Result{}, err
	}
	cs := comparisons(rc.FirstDate, rc.ReferenceDate)
	if len(cs) == 0 {
		// The last full week and the week before it need up to 20 days.
		need := lastSunday(rc.ReferenceDate).AddDays(-13).DaysUntil(rc.ReferenceDate) + 1
		return detection.NotEnoughHistory(rc.HistoryDays(), need), nil
	}
	sp, err := fetchSpends(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	res := detection.Result{Status: domain.RuleEvaluated}
	for _, c := range cs {
		// A monthly charge falls in one week of each month, so a week comparison leaves recurring charges out.
		weekly := c.b.Days() == 7
		accounts, err := fetchGroups(ctx, rc, accountDims, costFilters(weekly), false)
		if err != nil {
			return detection.Result{}, err
		}
		services, err := fetchGroups(ctx, rc, serviceDims, costFilters(weekly), false)
		if err != nil {
			return detection.Result{}, err
		}
		var changed []group
		var changes []change
		for _, g := range services {
			if ch, ok := compareGroup(g, c, minChange, minShare, sp); ok {
				changed, changes = append(changed, g), append(changes, ch)
			}
		}
		// An account total is left out when one of its services explains the change.
		for _, g := range accounts {
			if ch, ok := compareGroup(g, c, minChange, minShare, sp); ok && !hasParent(g, changed, accountDims) {
				changed, changes = append(changed, g), append(changes, ch)
			}
		}
		for i, g := range changed {
			f, err := r.finding(ctx, rc, g, changes[i])
			if err != nil {
				return detection.Result{}, err
			}
			res.Findings = append(res.Findings, f)
		}
	}
	return res, nil
}

// compareGroup checks the daily average increase of the group (section 5.3.4, rule 7).
func compareGroup(g group, c comparison, minChange, minShare domain.Decimal, sp spends) (change, bool) {
	d := g.days
	ch := change{c: c, sumA: sum(d.cost, d.index(c.a.From), d.index(c.a.To)), sumB: sum(d.cost, d.index(c.b.From), d.index(c.b.To))}
	ch.avgA = ch.sumA.Quo(domain.DecimalOf(int64(c.a.Days())))
	ch.avgB = ch.sumB.Quo(domain.DecimalOf(int64(c.b.Days())))
	ch.gaps = d.gaps(d.index(c.a.From), d.index(c.b.To))
	if ch.avgA.Sign() <= 0 {
		return ch, false
	}
	diff := ch.avgB.Sub(ch.avgA)
	ch.impact = diff.Mul(monthDays)
	ok := diff.Sign() > 0 && diff.Mul(hundred).CmpTo(ch.avgA.Mul(minChange)) >= 0 &&
		ch.impact.CmpTo(share(sp.at(g, d.len()-1), minShare)) >= 0
	return ch, ok
}

func (r periodChange) finding(ctx context.Context, rc detection.RuleContext, g group, ch change) (detection.Finding, error) {
	top, err := rc.Analytics.Contributors(ctx, analytics.ContributorsRequest{
		QueryOptions: options(g.query), PeriodA: ch.c.a, PeriodB: ch.c.b, Limit: 1,
	})
	if err != nil {
		return detection.Finding{}, err
	}
	dr, err := r.draft(g, ch, top)
	if err != nil {
		return detection.Finding{}, err
	}
	return finish(ctx, rc, r.ID(), dr)
}

func (periodChange) draft(g group, ch change, top analytics.ContributorsResponse) (draft, error) {
	c := ch.c
	b := c.b
	rel := ch.avgB.Sub(ch.avgA).Quo(ch.avgA).Round(scale)
	var rf refs
	what := "cost"
	if g.value(domain.DimensionService) != "" {
		what = g.subject() + " cost"
	}
	method := "Daily average of the last full month against the month before"
	if c.b.Days() == 7 {
		method = "Daily average of the last full week against the week before, with no recurring charges"
	}
	dr := draft{
		group: g, event: &b, label: domain.ImpactIfItContinues, impact: g.money(ch.impact), riskPeriod: b, baseRisk: domain.RiskLow,
		riskReason: "The next steps start with an investigation. Nothing changes until you decide.",
		title:      fmt.Sprintf("%s in %s rose %s in %s", sentence(what), g.account(), percentText(rel), c.name),
		why: fmt.Sprintf("A higher level of cost in a full period usually continues until someone changes the workload. "+
			"If it continues, it adds about %s each month.", moneyText(g.money(ch.impact))),
		strength: fmt.Sprintf("Both periods are complete and settled: %s and %s.", c.nameA, c.name),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("The daily average %s in %s was %s in %s, against %s in %s.", what, g.account(),
			moneyText(g.money(ch.avgB)), c.name, moneyText(g.money(ch.avgA)), c.nameA),
		Observed: moneyValue(g.money(ch.avgB)), Baseline: moneyValue(g.money(ch.avgA)),
		Difference: moneyValue(g.money(ch.avgB.Sub(ch.avgA))), ChangeRatio: &rel,
		Period: b, BaselinePeriod: &c.a, Method: method,
		Chart: rf.trend(g.query, domain.Period{From: c.a.From, To: b.To}, domain.GrainDay), ChartBaseline: ptr(g.money(ch.avgA)),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Daily average", Value: moneyValue(g.money(ch.avgB)), Previous: ptr(moneyValue(g.money(ch.avgA))),
			QueryRef: rf.compare(g.query, c.a, b)},
		{ID: "E2", Label: "Total", Value: moneyValue(g.money(ch.sumB)), Previous: ptr(moneyValue(g.money(ch.sumA))),
			QueryRef: rf.compare(g.query, c.a, b), ValueIsTotal: true},
	}
	if e, ok := topContributor(top, g); ok {
		dr.evidence = append(dr.evidence, e)
	}
	dr.daysWithNoData(ch.gaps, "of the two periods")
	return dr, rf.err
}

// topContributor is the evidence of the largest change inside the group.
func topContributor(top analytics.ContributorsResponse, g group) (domain.EvidenceItem, bool) {
	for _, cg := range top.Groups {
		if cg.Currency != g.currency() || cg.CostKind != g.series.CostKind || len(cg.Contributors) == 0 {
			continue
		}
		c := cg.Contributors[0]
		label := fmt.Sprintf("Largest change: %s %s", dimensionWord(c.Dimension), contributorName(c.Key))
		return domain.EvidenceItem{ID: "E3", Label: label, Value: moneyValue(c.Change), QueryRef: &top.QueryRef}, true
	}
	return domain.EvidenceItem{}, false
}

func contributorName(k analytics.DimensionKey) string {
	switch k.Kind {
	case analytics.KeyMissing:
		return "(no value)"
	case analytics.KeyOther:
		return "other values"
	}
	return k.Value
}

func dimensionWord(d domain.Dimension) string {
	if key, ok := d.TagKey(); ok {
		return "tag " + key
	}
	return strings.ReplaceAll(string(d), "_", " ")
}

// lastSunday returns the last Sunday on or before d.
func lastSunday(d domain.Date) domain.Date {
	return d.AddDays(-int(d.Time().Weekday() - time.Sunday))
}
