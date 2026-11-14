package rules

import (
	"context"
	"errors"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/stats"
)

// spike finds sudden increases of the daily cost of an account or a service (section 5.4.2).
type spike struct{}

func (spike) ID() string            { return "anomaly.spike" }
func (spike) Version() string       { return "1.2" }
func (spike) Kind() domain.RuleKind { return domain.RuleEvent }
func (spike) Name() string          { return "Spikes" }
func (spike) Description() string {
	return "A sudden increase in the daily cost of an account or a service."
}
func (spike) Requires() []domain.DataNeed      { return []domain.DataNeed{domain.NeedCostDaily} }
func (spike) DefaultParams() []detection.Param { return spikeParams() }

func spikeParams() []detection.Param {
	return []detection.Param{
		param("min_z", "Minimum rise", "How far above its usual level a day must be, compared with the normal ups and downs "+
			"of the days before.",
			domain.ParamTimes, "3.5", "1", "20"),
		param("min_increase_percent", "Minimum increase", "Smaller changes are normal noise.",
			domain.ParamPercent, "20", "1", "1000"),
		minShareParam("1"), minAmountParam("5"), minHistoryParam,
	}
}

// spikeLimits are the parameter values of the spike and usage change rules.
type spikeLimits struct {
	z, increase, share, amount domain.Decimal
	history                    int
}

func readSpikeLimits(p detection.Params) (spikeLimits, error) {
	z, err1 := decimal(p, "min_z")
	increase, err2 := decimal(p, "min_increase_percent")
	share, err3 := decimal(p, "min_share_of_monthly_percent")
	amount, err4 := decimal(p, "min_amount")
	history, err5 := whole(p, "min_history_days")
	l := spikeLimits{z: z, increase: increase, share: share, amount: amount, history: history}
	return l, errors.Join(err1, err2, err3, err4, err5)
}

// Baseline lengths of section 5.4.2: 28 days, or the same weekday of 8 weeks.
const (
	baselineDays  = 28
	weekdayWeeks  = 8
	weekdayAfter  = weekdayWeeks * 7
	continuesDays = 3
)

// dayCheck is the result of one day of a spike scan.
type dayCheck struct {
	pass             bool
	value, usual     domain.Decimal
	excess           domain.Decimal
	score            stats.Score
	sameWeekday      bool
	baseFrom, baseTo int
	gaps             int
}

// baseline returns the values that the rule compares with day i. These are the
// same weekday of the 8 weeks before when 8 weeks of history exist, else the 28
// days before. It omits and counts the days with no data in the workspace.
func baseline(values []domain.Decimal, d days, i int) (vals []domain.Decimal, c dayCheck) {
	if i >= weekdayAfter {
		c.sameWeekday, c.baseFrom, c.baseTo = true, i-weekdayAfter, i-7
		for k := 1; k <= weekdayWeeks; k++ {
			if d.missing[i-7*k] {
				c.gaps++
				continue
			}
			vals = append(vals, values[i-7*k])
		}
		return vals, c
	}
	c.baseFrom, c.baseTo = max(0, i-baselineDays), i-1
	for j := c.baseFrom; j <= c.baseTo; j++ {
		if d.missing[j] {
			c.gaps++
			continue
		}
		vals = append(vals, values[j])
	}
	return vals, c
}

// scanDays checks each settled day that has enough history. It scans the
// whole history, so that the start of an event does not depend on the
// lookback window. values is the series of the score: the cost or the
// quantity. excessCost returns the extra cost of day i above the usual value.
func scanDays(g group, values []domain.Decimal, l spikeLimits, sp spends,
	excessCost func(i int, usual domain.Decimal) domain.Decimal) []dayCheck {
	d := g.days
	checks := make([]dayCheck, d.len())
	for i := l.history - 1; i < d.len(); i++ {
		if d.missing[i] {
			continue
		}
		vals, c := baseline(values, d, i)
		if len(vals) == 0 || g.byKind() && d.mixed(c.baseFrom, i) {
			continue
		}
		c.value, c.usual = values[i], stats.Median(vals)
		if c.usual.Sign() <= 0 || c.value.Sub(c.usual).CmpTo(share(c.usual, l.increase)) < 0 {
			checks[i] = c
			continue
		}
		c.score = stats.ModifiedZScore(c.value, vals)
		c.excess = excessCost(i, c.usual)
		c.pass = c.score.AtLeast(l.z) && c.excess.CmpTo(l.amount) >= 0 &&
			c.excess.CmpTo(share(sp.before(g, i), l.share)) >= 0
		checks[i] = c
	}
	return checks
}

// event sums the checks of the days of one event.
type event struct {
	span
	value, usual, excess domain.Decimal
	top                  stats.Score
	sameWeekday          bool
	first                dayCheck
}

func events(checks []dayCheck) []event {
	pass := make([]bool, len(checks))
	for i, c := range checks {
		pass[i] = c.pass
	}
	var out []event
	for _, s := range spans(pass) {
		e := event{span: s, value: zero, usual: zero, excess: zero, sameWeekday: true, first: checks[s.start], top: checks[s.start].score}
		for i := s.start; i <= s.end; i++ {
			c := checks[i]
			e.value, e.usual, e.excess = e.value.Add(c.value), e.usual.Add(c.usual), e.excess.Add(c.excess)
			e.sameWeekday = e.sameWeekday && c.sameWeekday
			if higher(c.score, e.top) {
				e.top = c.score
			}
		}
		out = append(out, e)
	}
	return out
}

// chart is the period of the chart of the event: from the start of its baseline to 14 days after it.
func (e event) chart(d days) domain.Period {
	return d.period(e.first.baseFrom, min(d.len()-1, e.end+14))
}

// dailyUsual is the usual value of one day of the event.
func (e event) dailyUsual() domain.Decimal {
	return e.usual.Quo(domain.DecimalOf(int64(e.end - e.start + 1)))
}

// usualWords names the days of an event in the summary of its usual value.
func usualWords(p domain.Period) string {
	if p.Days() > 1 {
		return "for these days"
	}
	return "for that day"
}

func higher(a, b stats.Score) bool {
	if a.Unbounded != b.Unbounded {
		return a.Unbounded && a.Value.Sign() > 0
	}
	return a.Value.CmpTo(b.Value) > 0
}

// spikeImpact is the excess for each month when the last 3 settled days stay
// above the limit. Else it is the total excess of the event (section 5.4.4).
func spikeImpact(e event, last int) (domain.Decimal, domain.ImpactLabel) {
	n := e.end - e.start + 1
	if e.end == last && n >= continuesDays {
		return e.excess.Quo(domain.DecimalOf(int64(n))).Mul(monthDays), domain.ImpactIfItContinues
	}
	return e.excess, domain.ImpactOneTime
}

func (r spike) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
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
	services, err := fetchGroups(ctx, rc, serviceDims, costFilters(true), false)
	if err != nil {
		return detection.Result{}, err
	}
	accounts, err := fetchGroups(ctx, rc, accountDims, costFilters(true), false)
	if err != nil {
		return detection.Result{}, err
	}
	var serviceEvents, found []groupEvent
	for _, g := range services {
		for _, e := range costEvents(g, l, sp) {
			serviceEvents = append(serviceEvents, groupEvent{g, e})
			if inLookback(rc, g, e.end) {
				found = append(found, groupEvent{g, e})
			}
		}
	}
	// The rule omits an account event when a service event of the account explains it.
	for _, g := range accounts {
		for _, e := range costEvents(g, l, sp) {
			if inLookback(rc, g, e.end) && !explained(g, e, serviceEvents) {
				found = append(found, groupEvent{g, e})
			}
		}
	}
	res := detection.Result{Status: domain.RuleEvaluated}
	for _, ge := range found {
		dr, err := r.draft(ge.g, ge.e, sp)
		if err != nil {
			return detection.Result{}, err
		}
		if err := addFinding(ctx, rc, r.ID(), &res, dr); err != nil {
			return detection.Result{}, err
		}
	}
	return res, nil
}

// groupEvent is one spike event of one group.
type groupEvent struct {
	g group
	e event
}

func costEvents(g group, l spikeLimits, sp spends) []event {
	return events(scanDays(g, g.days.cost, l, sp, func(i int, usual domain.Decimal) domain.Decimal {
		return g.days.cost[i].Sub(usual)
	}))
}

// explained reports whether a service event of the account of g shares a day
// with e. The groups of one account and currency have the same day indexes.
func explained(g group, e event, services []groupEvent) bool {
	for _, s := range services {
		if sameParent(g, s.g, accountDims) && s.e.start <= e.end && e.start <= s.e.end {
			return true
		}
	}
	return false
}

func (spike) draft(g group, e event, sp spends) (draft, error) {
	d := g.days
	p := d.period(e.start, e.end)
	impact, label := spikeImpact(e, d.len()-1)
	var rf refs
	chart := e.chart(d)
	monthly := sp.before(g, e.start)
	what := "Cost"
	if g.value(domain.DimensionService) != "" {
		what = g.subject() + " cost"
	}
	dr := draft{
		group: g, event: &p, label: label, impact: g.money(impact), riskPeriod: p, baseRisk: domain.RiskLow,
		title: fmt.Sprintf("%s in %s spiked %s", what, g.account(), spanText(p)),
		why: fmt.Sprintf("A sudden increase is often a one-time event, such as a test, a data backfill, or a retry loop. "+
			"It can also be the start of a higher level of cost. This event added %s.", moneyText(g.money(e.excess))),
		riskReason: "The next steps start with an investigation. Nothing changes until you decide.",
		strength:   scoreText(e.top, "cost"),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("%s in %s was %s %s. The usual cost %s is %s, so the increase is %s.",
			what, g.account(), moneyText(g.money(e.value)), fullSpanText(p), usualWords(p),
			moneyText(g.money(e.usual)), moneyText(g.money(e.excess))),
		Observed: moneyValue(g.money(e.value)), Baseline: ptr(moneyValue(g.money(e.usual))),
		Difference: ptr(moneyValue(g.money(e.value.Sub(e.usual)))), ChangeRatio: ratio(e.usual, e.value),
		Period: p, BaselinePeriod: baselinePeriod(d, e.first), Method: spikeMethod(e.first, "daily cost"),
		Chart: rf.trend(g.query, chart, domain.GrainDay), ChartBaseline: ptr(g.money(e.dailyUsual())),
	}
	dr.evidence = []domain.EvidenceItem{
		// The usual cost is not a total of the baseline days. Thus the sums of the records of the two periods are not equal to the values.
		{ID: "E1", Label: "Cost " + spanText(p), Value: moneyValue(g.money(e.value)), Previous: ptr(moneyValue(g.money(e.usual))),
			QueryRef: rf.compare(g.query, *baselinePeriod(d, e.first), p)},
		{ID: "E2", Label: scoreLabel(e.first), Value: scoreValue(e.top), QueryRef: rf.records(g.query, *baselinePeriod(d, e.first))},
		{ID: "E3", Label: "Monthly usage cost of the account before the event", Value: moneyValue(g.money(monthly)),
			QueryRef:     rf.summary(spendScope(g), d.period(max(0, e.start-monthlyWindow), max(0, e.start-1))),
			ValueIsTotal: e.start >= monthlyWindow},
	}
	weekdayHistory(&dr, e)
	return dr, rf.err
}

// weekdayHistory lowers the confidence when the baseline could not compare
// the same weekdays or had days with no data.
func weekdayHistory(dr *draft, e event) {
	if !e.sameWeekday {
		dr.lower = append(dr.lower, "There are less than 8 weeks of data before the event, so the baseline mixes weekdays and weekends.")
		dr.missingData = append(dr.missingData, "8 weeks of history before the event, to compare the same weekdays.")
	}
	if e.first.gaps > 0 {
		dr.lower = append(dr.lower, fmt.Sprintf("%s of the baseline have no data.", sentence(plural(e.first.gaps, "day"))))
		dr.missingData = append(dr.missingData, fmt.Sprintf("Billing data for the %s of the baseline with no data.", plural(e.first.gaps, "day")))
	}
}

func baselinePeriod(d days, c dayCheck) *domain.Period {
	p := d.period(c.baseFrom, c.baseTo)
	return &p
}

func spikeMethod(c dayCheck, what string) string {
	if c.sameWeekday {
		return fmt.Sprintf("The %s compared with its usual level and its normal ups and downs on the same weekday of the %d weeks before",
			what, weekdayWeeks)
	}
	return fmt.Sprintf("The %s compared with its usual level and its normal ups and downs in the %d days before", what, baselineDays)
}

func scoreText(s stats.Score, what string) string {
	if s.Unbounded {
		return fmt.Sprintf("The %s was the same on each day of the baseline, so the increase is clear.", what)
	}
	return fmt.Sprintf("The %s rose above its usual level by about %s times its normal ups and downs.", what, timesText(s.Value))
}

// scoreLabel is the label of the evidence of the highest score of an event.
// The score is a multiple of the normal ups and downs, not of the cost.
func scoreLabel(c dayCheck) string {
	if c.sameWeekday {
		return fmt.Sprintf("Rise above normal ups and downs, against the same weekday in the %d weeks before", weekdayWeeks)
	}
	return fmt.Sprintf("Rise above normal ups and downs, against the %d days before", c.baseTo-c.baseFrom+1)
}

func scoreValue(s stats.Score) domain.ObservedValue {
	if s.Unbounded {
		return textValue("No ups and downs before")
	}
	return numberValue(roundTimes(s.Value), "times")
}

func ptr[T any](v T) *T { return &v }
