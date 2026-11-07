package rules

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// The optimization rules (section 5.4.3) examine one billing resource in one
// account, currency, and cost kind. Each resource ID with cost in 2 accounts
// gets one finding in each account, with the same samples.
var optimizeDims = []domain.Dimension{domain.DimensionProvider, domain.DimensionBillingAccount, domain.DimensionResource}

// windowDays is the length of the observation window, which ends at the reference date of the account.
const windowDays = 30

// target is the cost of one resource in its observation window.
type target struct {
	group
	// name is the short name of the resource for the texts (analytics.DisplayNames).
	name   string
	window domain.Period
	// cost is the usage cost of the window. costDays is the number of days of the window with data of the account.
	cost     domain.Decimal
	costDays int
	// baseline is the monthly cost: the cost × 30.44 ÷ days (section 5.4.3, rule 2).
	baseline domain.Decimal
}

func (t target) resource() string { return t.value(domain.DimensionResource) }

// targets returns the usage cost of each resource in its window, by resource ID.
func targets(ctx context.Context, rc detection.RuleContext) (map[string][]target, error) {
	groups, err := fetchGroups(ctx, rc, optimizeDims, costFilters(false), false)
	if err != nil {
		return nil, err
	}
	return targetsOf(groups), nil
}

// targetsOf returns the cost of each group of optimizeDims in its window, by resource ID.
func targetsOf(groups []group) map[string][]target {
	out := map[string][]target{}
	for _, g := range groups {
		to := g.cov.ReferenceDate
		t := target{group: g, window: domain.Period{From: to.AddDays(1 - windowDays), To: to}}
		i, j := g.days.index(t.costStart()), g.days.index(to)
		t.cost, t.costDays = sum(g.days.cost, i, j), j-i+1
		t.baseline = t.monthly(t.cost)
		out[t.resource()] = append(out[t.resource()], t)
	}
	return out
}

// costStart is the first day of the window with data of the account.
func (t target) costStart() domain.Date {
	if t.cov.FirstDate.Compare(t.window.From) > 0 {
		return t.cov.FirstDate
	}
	return t.window.From
}

// monthly scales a cost of the window to a month: the cost × 30.44 ÷ the days with data (section 5.4.3, rule 2).
func (t target) monthly(cost domain.Decimal) domain.Decimal {
	return cost.Mul(monthDays).Quo(domain.DecimalOf(int64(t.costDays)))
}

// named sets the short name of the resource of a target. The rules call it
// only for the resources that pass their condition, because it reads the names one by one.
func named(ctx context.Context, rc detection.RuleContext, t target) (target, error) {
	names, err := rc.Analytics.DisplayNames(ctx, []string{t.resource()}, rc.SharedNames)
	t.name = names[t.resource()]
	return t, err
}

// costLabel is the label of the cost evidence: "Cost, last 30 days", or the days that the cost scales from.
func (t target) costLabel() string {
	if t.costDays < windowDays {
		return fmt.Sprintf("Cost, scaled from %s", plural(t.costDays, "day"))
	}
	return "Cost, last 30 days"
}

// costValue is the cost of the window, for example "20.00 USD" with the unit "in the last 30 days".
func costValue(t target) domain.ObservedValue {
	v := moneyValue(t.money(t.cost))
	v.Unit = "in the last 30 days"
	if t.costDays < windowDays {
		v.Unit = "in " + plural(t.costDays, "day")
	}
	return v
}

// costEvidence is the cost of the window, which opens the records.
func (t target) costEvidence(rf *refs, id string) domain.EvidenceItem {
	return domain.EvidenceItem{ID: id, Label: t.costLabel(), Value: moneyValue(t.money(t.cost)), QueryRef: rf.records(t.query, t.window), ValueIsTotal: true}
}

func (r *refs) samples(resource, metric string, p domain.Period) *domain.QueryRef {
	return r.make(domain.QueryMetricSamples, analytics.MetricSamplesRequest{Resource: resource, Metric: metric, Period: p, Limit: 100})
}

// daily is the daily p95 and maximum of a metric of a resource, for the chart of the finding.
func (r *refs) daily(resource, metric string, p domain.Period) *domain.QueryRef {
	return r.make(domain.QueryMetricDaily, analytics.MetricDailyRequest{Resource: resource, Metric: metric, Period: p})
}

// idleDaily is the share of idle hours of each day of a GPU resource, for the chart of the finding.
func (r *refs) idleDaily(resource string, p domain.Period, limit domain.Decimal) *domain.QueryRef {
	return r.make(domain.QueryMetricDaily, analytics.MetricDailyRequest{Resource: resource, Metric: domain.MetricGPU, Period: p, IdleBelow: &limit})
}

func (r *refs) inventory(resource string) *domain.QueryRef {
	return r.make(domain.QueryInventoryRecords, analytics.InventoryRecordsRequest{Resource: resource})
}

// pctText shows a percent metric with the rule of the UI: at most 4 decimal places and no zeros at the end, for example "18 %".
func pctText(v domain.Decimal) string { return savings.Plain(v.Round(4)) + " %" }

func pctValue(v domain.Decimal) domain.ObservedValue { return cleanValue(v, "%") }

// limitDifference says how far a percentage is from the limit of the rule, in
// percentage points, for example "22 points below the limit".
func limitDifference(v, limit domain.Decimal) domain.ObservedValue {
	diff := v.Sub(limit)
	points := savings.Plain(diff.AbsValue().Round(4))
	word := "points"
	if points == "1" {
		word = "point"
	}
	switch diff.CmpTo(domain.DecimalOf(0)) {
	case 0:
		return textValue("At the limit")
	case -1:
		return textValue(fmt.Sprintf("%s %s below the limit", points, word))
	}
	return textValue(fmt.Sprintf("%s %s above the limit", points, word))
}

// stat is the p95 and the maximum of the samples of a metric, as decimals.
type stat struct{ p95, max domain.Decimal }

// statOf changes the p95 and the maximum of a summary into decimals. A period with no samples gives 0.
func statOf(s analytics.MetricSummary, resource string) (stat, error) {
	p95, err1 := analytics.FloatDecimal(value(s.P95))
	mx, err2 := analytics.FloatDecimal(value(s.Max))
	if err := errors.Join(err1, err2); err != nil {
		return stat{}, fmt.Errorf("the samples of %s: %w", resource, err)
	}
	return stat{p95: p95, max: mx}, nil
}

// observedValue is an observed input of a savings formula. It keeps the 10
// decimal places of the stored amounts with no zeros at the end, so that each output reads well.
func observedValue(id, text string, unit savings.Unit, v domain.Decimal) savings.Assumption {
	return savings.Assumption{ID: id, Text: text, Value: savings.Plain(v.Round(scale)), Unit: unit, Source: savings.SourceObserved}
}

// cleanValue is an evidence number with no zeros at the end of its fraction, for example "18" in place of "18.0000000000".
func cleanValue(d domain.Decimal, unit string) domain.ObservedValue {
	v := domain.MustDecimal(savings.Plain(d.Round(scale)))
	return domain.ObservedValue{Number: &v, Unit: unit}
}

func observedText(id, text, value string) savings.Assumption {
	return savings.Assumption{ID: id, Text: text, Value: value, Unit: savings.UnitText, Source: savings.SourceObserved}
}

// observedMoney is an observed amount of money of a savings formula, for example a price for each unit.
func observedMoney(id, text string, v domain.Decimal, c domain.Currency) savings.Assumption {
	a := observedValue(id, text, savings.UnitMoney, v)
	a.Currency = c
	return a
}

// observedAmount is a total such as a monthly cost. Its value keeps all decimals for the formula.
func observedAmount(id, text string, v domain.Decimal, c domain.Currency) savings.Assumption {
	a := observedValue(id, text, savings.UnitAmount, v)
	a.Currency = c
	return a
}

// estimate calculates the savings of a finding with the default assumptions.
// It reports false when the expected savings are below the minimum, so that
// the rule makes no finding (section 5.4.3, rule 3).
func estimate(ruleID string, t target, observed []savings.Assumption, minSavings domain.Decimal, detail string) (savings.Estimate, bool, error) {
	in := savings.Input{
		RuleID: ruleID, Baseline: t.money(t.baseline), Observed: observed, PriceSource: savings.PriceObserved, PriceDetail: detail,
	}
	e, err := savings.Calculate(in, nil, nil)
	if err != nil {
		return savings.Estimate{}, false, err
	}
	return e, !e.Estimated() || e.Expected.CmpTo(minSavings) >= 0, nil
}

// withSavings sets the estimate as the impact of the draft.
func (dr *draft) withSavings(e savings.Estimate) {
	dr.label = domain.ImpactPotentialSavings
	dr.impact = domain.Money{Amount: zero, Currency: e.Baseline.Currency}
	if e.Estimated() {
		dr.impact = domain.Money{Amount: e.Expected.Round(scale), Currency: e.Baseline.Currency}
	}
	dr.savings = &e
}

// coverage is what a rule found out about the samples of the resources in their windows.
type coverage struct {
	// ended, short, and omitted hold resource IDs for the notes.
	ended, short, omitted []string
	// examined holds the keys of the resources that the rule examined in one account (savings.ResourceKey),
	// or in all accounts (savings.AnyAccountKey). held holds the keys of the resources in the accounts that it omitted.
	examined, held []string
	maxDays        int
	windowStart    domain.Date
	// need is the metric of the rule. Newer samples of it let a rule run whose metrics end before its window.
	need domain.DataNeed
}

// check reports whether the samples of a resource cover enough days of the window. Else it records why not.
func (c *coverage) check(t target, s analytics.MetricSummary, minDays int) bool {
	res := t.resource()
	if int(s.DaysWithSamples) >= minDays {
		return true
	}
	c.maxDays = max(c.maxDays, int(s.DaysWithSamples))
	c.omit(t)
	if s.Samples == 0 {
		c.ended = appendNew(c.ended, res)
		c.windowStart = t.window.From
		return false
	}
	c.short = appendNew(c.short, res)
	return false
}

// sampledTargets calls fn for each target of the resources with cost in its window and samples on
// enough days (section 5.4.3, rules 1 and 2). A resource with no cost in its window gets no finding, so the
// rule examined it. A resource with cost and too few samples is omitted, and the note names it.
func (c *coverage) sampledTargets(ctx context.Context, rc detection.RuleContext, resources []analytics.MetricResource,
	costs map[string][]target, metric string, minDays int, fn func(mr analytics.MetricResource, t target, s analytics.MetricSummary) error) error {
	cache := statsCache{}
	for _, mr := range resources {
		c.examineResource(mr.ResourceID)
		for _, t := range costs[mr.ResourceID] {
			if t.cost.Sign() <= 0 {
				c.examine(t)
				continue
			}
			s, err := cache.get(ctx, rc, mr.ResourceID, metric, t.window)
			if err != nil {
				return err
			}
			if !c.check(t, s, minDays) {
				continue
			}
			c.examine(t)
			if err := fn(mr, t, s); err != nil {
				return err
			}
		}
	}
	return nil
}

// examinedOnly returns the keys of the examined resources that the rule did not omit. Their findings can end.
// A key for all accounts goes when the rule omitted the resource in one account.
func (c coverage) examinedOnly() []string {
	return slices.DeleteFunc(slices.Clone(c.examined), func(key string) bool {
		return slices.Contains(c.held, key) || slices.ContainsFunc(c.omitted, func(id string) bool { return key == savings.AnyAccountKey(id) })
	})
}

// examine records that the rule examined the resource of a target in its account.
func (c *coverage) examine(t target) {
	c.examined = appendNew(c.examined, savings.ResourceKey(t.scope))
}

// examineResource records that the rule examined a resource in all accounts.
func (c *coverage) examineResource(id string) {
	c.examined = appendNew(c.examined, savings.AnyAccountKey(id))
}

// omit records that the rule did not examine the resource of a target in its account, so its finding keeps its state.
func (c *coverage) omit(t target) {
	c.omitted = appendNew(c.omitted, t.resource())
	c.held = appendNew(c.held, savings.ResourceKey(t.scope))
}

func appendNew(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// useNames changes the resource IDs of the notes into their short names (section 5.4.3, rule 6).
func (c *coverage) useNames(ctx context.Context, rc detection.RuleContext) error {
	names, err := rc.Analytics.DisplayNames(ctx, append(slices.Clone(c.ended), c.short...), rc.SharedNames)
	if err != nil {
		return err
	}
	short := func(ids []string) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = cmp.Or(names[id], id)
		}
		return out
	}
	c.ended, c.short = short(c.ended), short(c.short)
	return nil
}

// notes are the rule notes about the resources that the rule did not examine.
func (c coverage) notes(minDays, unlinked int, data string) []string {
	var out []string
	if len(c.ended) > 0 {
		out = append(out, fmt.Sprintf("Metrics for %s end before %s: %s. Import newer metrics.",
			plural(len(c.ended), "resource"), dayText(c.windowStart), nameList(c.ended)))
	}
	if len(c.short) > 0 {
		out = append(out, fmt.Sprintf("%s %s samples on fewer than %d days: %s.",
			plural(len(c.short), "resource"), hasHave(len(c.short)), minDays, nameList(c.short)))
	}
	if unlinked > 0 {
		them := "them"
		if unlinked == 1 {
			them = "it"
		}
		out = append(out, fmt.Sprintf("%s with %s %s no link to the bill, so the rule could not use %s.",
			plural(unlinked, "resource"), data, hasHave(unlinked), them))
	}
	return out
}

func hasHave(n int) string {
	if n == 1 {
		return "has"
	}
	return "have"
}

// nameList shows up to 5 names, sorted, and the number of the others.
func nameList(names []string) string {
	sorted := slices.Sorted(slices.Values(names))
	list := strings.Join(sorted[:min(len(sorted), maxNames)], ", ")
	if len(sorted) > maxNames {
		list += fmt.Sprintf(", and %d more", len(sorted)-maxNames)
	}
	return list
}

// result makes the result of a rule from the findings and the coverage. A
// rule that could examine no resource has the status not_enough_history.
func (c coverage) result(res detection.Result, minDays int, notes []string) detection.Result {
	examined := c.examinedOnly()
	if len(examined) == 0 && len(c.omitted) > 0 {
		out := detection.NotEnoughHistory(c.maxDays, minDays)
		out.Reason = fmt.Sprintf("Needs samples on %d days of the last 30 days. The resources have samples on %s at most.", minDays, plural(c.maxDays, "day"))
		// Old metrics are the only cause, so newer metrics let the rule run. The need gives the action that imports them.
		if len(c.short) == 0 && len(c.ended) > 0 && c.need != "" {
			out.Reason = fmt.Sprintf("Metrics for %s end before %s. Import newer metrics.", plural(len(c.ended), "resource"), dayText(c.windowStart))
			out.Needs = []domain.DataNeed{c.need}
		}
		return out
	}
	res.Notes = append(res.Notes, notes...)
	res.Examined = examined
	return res
}

// redundancyKeys and redundancyValues mark a resource that can be a standby (section 5.4.3, confidence point 4).
var (
	redundancyKeys   = []string{"role", "purpose", "tier"}
	redundancyValues = []string{"standby", "replica", "dr", "failover", "backup", "ha"}
)

// tagPoint lowers the confidence when the resource has no tags or a tag
// shows redundancy. It returns the tags for the evidence.
func tagPoint(ctx context.Context, rc detection.RuleContext, dr *draft, t target) ([]domain.Tag, error) {
	tags, err := rc.Analytics.ResourceTags(ctx, t.query, t.window)
	if err != nil {
		return nil, err
	}
	standby := len(tags) == 0 || slices.ContainsFunc(tags, func(tag domain.Tag) bool {
		return slices.Contains(redundancyKeys, strings.ToLower(tag.Key)) && slices.Contains(redundancyValues, strings.ToLower(tag.Value))
	})
	if standby {
		dr.lower = append(dr.lower, fmt.Sprintf("The tool cannot tell if %s is a standby.", t.name))
	}
	return tags, nil
}

// samplePoints lowers the confidence for a window with samples on fewer than
// 30 days, and for samples in fewer than 90 % of the hours (section 5.4.3, points 2 and 3).
func samplePoints(dr *draft, t target, s analytics.MetricSummary) {
	if s.DaysWithSamples < windowDays {
		dr.lower = append(dr.lower, fmt.Sprintf("%s has samples on %d of the %d days of the window.", t.name, s.DaysWithSamples, windowDays))
	}
	if s.Hours > 0 && 10*s.HoursWithSamples < 9*s.Hours {
		share := domain.DecimalOf(100 * s.HoursWithSamples).Quo(domain.DecimalOf(s.Hours))
		dr.lower = append(dr.lower, fmt.Sprintf("Samples cover %s of the hours of the window.", pctText(share)))
	}
}

// tagsValue keeps the tags as key and value pairs, so that the AI assistant and redacted reports apply the
// allowlist to exact keys (section 5.8.3).
func tagsValue(tags []domain.Tag) domain.ObservedValue {
	if len(tags) == 0 {
		return textValue(domain.NoTagsText)
	}
	return domain.ObservedValue{Tags: tags}
}

// statsCache holds the summaries of the metrics of the resources in their windows.
type statsCache map[string]analytics.MetricSummary

func (c statsCache) get(ctx context.Context, rc detection.RuleContext, resource, metric string, p domain.Period) (analytics.MetricSummary, error) {
	key := resource + "\x00" + metric + "\x00" + p.From.String()
	if s, ok := c[key]; ok {
		return s, nil
	}
	s, err := rc.Analytics.MetricSummary(ctx, analytics.MetricSummaryRequest{Resource: resource, Metric: metric, Period: p})
	if err != nil {
		return analytics.MetricSummary{}, err
	}
	c[key] = s
	return s, nil
}

// value returns a statistic of a summary, or 0 when the period has no samples.
func value(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// inventory returns the inventory records of a resource, the newest first.
func inventory(ctx context.Context, rc detection.RuleContext, resource string) ([]analytics.InventoryRecord, error) {
	out, err := rc.Analytics.InventoryRecords(ctx, analytics.InventoryRecordsRequest{Resource: resource})
	return out.Records, err
}

// metricResources returns the linked resources whose samples have one of the
// metrics. With exclude, it omits the resources with samples of that metric.
func metricResources(ctx context.Context, rc detection.RuleContext, metrics []string, exclude string) ([]analytics.MetricResource, error) {
	all, err := rc.Analytics.MetricResources(ctx)
	if err != nil {
		return nil, err
	}
	var out []analytics.MetricResource
	for _, r := range all {
		if exclude != "" && slices.Contains(r.Metrics, exclude) {
			continue
		}
		if slices.ContainsFunc(metrics, func(m string) bool { return slices.Contains(r.Metrics, m) }) {
			out = append(out, r)
		}
	}
	return out, nil
}

// noLinks is the result of a rule whose data has no link to a billing resource.
func noLinks(r detection.Rule) detection.Result {
	return detection.MissingData(r, []domain.DataNeed{domain.NeedIdentityLinks})
}

func minSavingsParam() detection.Param {
	return param("min_savings", "Minimum savings", "Smaller savings each month are not worth a finding.",
		domain.ParamCurrencyUnits, "5", "0", "1000000")
}

func minDaysParam() detection.Param {
	return param("min_sample_days", "Minimum days with samples",
		"The days of the last 30 days that need samples of the resource.", domain.ParamDays, "14", "1", "30")
}
