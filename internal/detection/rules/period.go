package rules

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
func (periodChange) Version() string       { return "1.2" }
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
// Sunday) that end on or before the reference date. It adds the period before
// each. It omits a comparison whose earlier period starts before the first date.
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
	// mixed is true when the days of the two periods have both origin kinds.
	mixed bool
}

func (r periodChange) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	minChange, err1 := decimal(rc.Params, "min_change_percent")
	minShare, err2 := decimal(rc.Params, "min_share_of_monthly_percent")
	if err := errors.Join(err1, err2); err != nil {
		return detection.Result{}, err
	}
	if need, ok := periodHistory(rc); !ok {
		return detection.NotEnoughHistory(rc.HistoryDays(), need), nil
	}
	sp, err := fetchSpends(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	res := detection.Result{Status: domain.RuleEvaluated}
	for _, weekly := range []bool{false, true} {
		// A monthly charge falls in one week of each month, so a week comparison omits recurring charges.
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
			if ch, ok := compareGroup(g, weekly, minChange, minShare, sp); ok {
				changed, changes = append(changed, g), append(changes, ch)
			}
		}
		// The rule omits an account total when one of its services explains the change.
		for _, g := range accounts {
			if ch, ok := compareGroup(g, weekly, minChange, minShare, sp); ok && !hasParent(g, changed, accountDims) {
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

// periodHistory reports whether an account has a period to compare. Else it
// returns the days that the account with the most history needs. The last
// full week and the week before it need up to 20 days.
func periodHistory(rc detection.RuleContext) (int, bool) {
	var longest detection.AccountCoverage
	for _, a := range rc.Accounts {
		if len(comparisons(a.FirstDate, a.ReferenceDate)) > 0 {
			return 0, true
		}
		if longest.FirstDate.IsZero() || a.FirstDate.DaysUntil(a.ReferenceDate) > longest.FirstDate.DaysUntil(longest.ReferenceDate) {
			longest = a
		}
	}
	ref := longest.ReferenceDate
	return lastSunday(ref).AddDays(-13).DaysUntil(ref) + 1, false
}

// comparisonOf returns the month or the week comparison of the account of g.
func comparisonOf(g group, weekly bool) (comparison, bool) {
	for _, c := range comparisons(g.cov.FirstDate, g.cov.ReferenceDate) {
		if (c.b.Days() == 7) == weekly {
			return c, true
		}
	}
	return comparison{}, false
}

// compareGroup checks the daily average increase of the group in the last
// full month or week of its account (section 5.3.4, rule 7).
func compareGroup(g group, weekly bool, minChange, minShare domain.Decimal, sp spends) (change, bool) {
	c, ok := comparisonOf(g, weekly)
	if !ok {
		return change{}, false
	}
	d := g.days
	ch := change{c: c, sumA: sum(d.cost, d.index(c.a.From), d.index(c.a.To)), sumB: sum(d.cost, d.index(c.b.From), d.index(c.b.To))}
	// The daily averages use the days with data, so that a gap in the data does not look like a change.
	gapsA, gapsB := d.gaps(d.index(c.a.From), d.index(c.a.To)), d.gaps(d.index(c.b.From), d.index(c.b.To))
	ch.gaps = gapsA + gapsB
	ch.mixed = d.mixed(d.index(c.a.From), d.index(c.b.To))
	// Service names can differ between the totals of a quick start and line items (section 5.4.2, "Origin kind", rule 3).
	if gapsA == c.a.Days() || gapsB == c.b.Days() || ch.mixed && g.byKind() {
		return ch, false
	}
	ch.avgA = ch.sumA.Quo(domain.DecimalOf(int64(c.a.Days() - gapsA)))
	ch.avgB = ch.sumB.Quo(domain.DecimalOf(int64(c.b.Days() - gapsB)))
	if ch.avgA.Sign() <= 0 {
		return ch, false
	}
	diff := ch.avgB.Sub(ch.avgA)
	ch.impact = diff.Mul(monthDays)
	ok = diff.Sign() > 0 && diff.Mul(hundred).CmpTo(ch.avgA.Mul(minChange)) >= 0 &&
		ch.impact.CmpTo(share(sp.at(g, d.len()-1), minShare)) >= 0
	return ch, ok
}

func (r periodChange) finding(ctx context.Context, rc detection.RuleContext, g group, ch change) (detection.Finding, error) {
	var top analytics.ContributorsResponse
	if !ch.mixed {
		var err error
		top, err = rc.Analytics.Contributors(ctx, analytics.ContributorsRequest{
			QueryOptions: options(g.query), PeriodA: ch.c.a, PeriodB: ch.c.b, Limit: 1,
		})
		if err != nil {
			return detection.Finding{}, err
		}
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
	method := "Daily average of the usage cost of the last full month against the month before"
	if c.b.Days() == 7 {
		method = "Daily average of the usage cost of the last full week against the week before, with no recurring charges"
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
		Observed: moneyValue(g.money(ch.avgB)), Baseline: ptr(moneyValue(g.money(ch.avgA))),
		Difference: ptr(moneyValue(g.money(ch.avgB.Sub(ch.avgA)))), ChangeRatio: &rel,
		Period: b, BaselinePeriod: &c.a, Method: method,
		Chart: rf.trend(g.query, domain.Period{From: c.a.From, To: b.To}, domain.GrainDay), ChartBaseline: ptr(g.money(ch.avgA)),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Daily average", Value: moneyValue(g.money(ch.avgB)), Previous: ptr(moneyValue(g.money(ch.avgA))),
			QueryRef: rf.compare(g.query, c.a, b)},
		{ID: "E2", Label: "Total", Value: moneyValue(g.money(ch.sumB)), Previous: ptr(moneyValue(g.money(ch.sumA))),
			QueryRef: rf.compare(g.query, c.a, b), ValueIsTotal: true},
	}
	if e, ok := topContributor(&rf, top, g, c.a, b); ok {
		dr.evidence = append(dr.evidence, e)
	}
	if c.b.Days() == 7 {
		dr.lower = append(dr.lower, "The baseline is one week, so one unusual week can look like a change.")
		dr.missingData = append(dr.missingData, "More weeks at the new level, to show that the change continues.")
	}
	dr.daysWithNoData(ch.gaps, "of the two periods")
	return dr, rf.err
}

// topContributor is the evidence of the largest change inside the group. Its
// query names the dimension of the change. Thus a reader of the evidence, for
// example the AI assistant, knows which dimension the label is about.
func topContributor(rf *refs, top analytics.ContributorsResponse, g group, a, b domain.Period) (domain.EvidenceItem, bool) {
	for _, cg := range top.Groups {
		if cg.Currency != g.currency() || cg.CostKind != g.series.CostKind || len(cg.Contributors) == 0 {
			continue
		}
		c := cg.Contributors[0]
		label := fmt.Sprintf("Largest change: %s %s", dimensionWord(c.Dimension), contributorName(c.Key))
		// The query also keeps the value of the change as a filter, so that redaction finds the value of a tag
		// in the query and not only in the label.
		scope := g.query
		if c.Key.Kind == analytics.KeyValue {
			scope.Filters = append(slices.DeleteFunc(slices.Clone(scope.Filters), func(f domain.Filter) bool { return f.Dimension == c.Dimension }),
				domain.Filter{Dimension: c.Dimension, Values: []string{c.Key.Value}})
		}
		ref := rf.make(domain.QueryContributors, analytics.ContributorsRequest{
			QueryOptions: options(scope), PeriodA: a, PeriodB: b, Dimension: c.Dimension, Limit: 1,
		})
		return domain.EvidenceItem{ID: "E3", Label: label, Value: moneyValue(c.Change), QueryRef: ref}, true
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
