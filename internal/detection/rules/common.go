// Package rules holds the built-in rules (section 5.4.2) and their next-step templates.
package rules

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// All returns the built-in anomaly rules and optimization rules.
func All() []detection.Rule {
	return []detection.Rule{
		spike{}, newCost{}, sustainedGrowth{}, periodChange{}, usageChange{}, unitRateChange{}, offSchedule{},
		idleCompute{}, oversized{}, unattachedStorage{}, logRetention{}, gpuUtilization{}, inferenceUnitCost{}, k8sRequests{},
	}
}

var (
	zero      = domain.DecimalOf(0)
	hundred   = domain.DecimalOf(100)
	monthDays = analytics.MonthDays
)

// Dimensions of the scopes that the rules examine. The provider comes first,
// because a billing account ID is unique only for one cloud provider.
var (
	accountDims  = []domain.Dimension{domain.DimensionProvider, domain.DimensionBillingAccount}
	serviceDims  = []domain.Dimension{domain.DimensionProvider, domain.DimensionBillingAccount, domain.DimensionService}
	resourceDims = []domain.Dimension{domain.DimensionProvider, domain.DimensionBillingAccount, domain.DimensionService, domain.DimensionResource}
	skuDims      = []domain.Dimension{domain.DimensionProvider, domain.DimensionBillingAccount, domain.DimensionSKU}
)

// costFilters keep only usage rows (section 5.4.2), and with noRecurring
// also omit the recurring charges. A credit, a refund, or an adjustment
// falls on one day, so it would make the days around it look like a change.
func costFilters(noRecurring bool) []domain.Filter {
	out := []domain.Filter{{Dimension: domain.DimensionChargeCategory, Values: []string{string(domain.ChargeCategoryUsage)}}}
	if noRecurring {
		out = append(out, domain.Filter{Dimension: domain.DimensionChargeFrequency, Values: []string{
			string(domain.ChargeFrequencyUsageBased), string(domain.ChargeFrequencyOneTime),
		}})
	}
	return out
}

// group is one series with the scope of its findings and the scope of its
// queries, which also has the cost filters of the rule.
type group struct {
	cov    detection.AccountCoverage
	dims   []domain.Dimension
	series analytics.Series
	days   days
	scope  domain.Scope
	query  domain.Scope
}

func (g group) value(d domain.Dimension) string {
	if i := slices.Index(g.dims, d); i >= 0 {
		return g.series.Values[i]
	}
	return ""
}

func (g group) currency() domain.Currency { return g.series.Currency }

func (g group) money(d domain.Decimal) domain.Money {
	return domain.Money{Amount: d.Round(scale), Currency: g.series.Currency}
}

// scale is the number of decimal places of the values of a finding, the same as the amounts in storage.
const scale = 10

// subject is the name of the costs of the group, for example "Data Transfer",
// or "all costs" for an account. The next steps use it inside a sentence.
func (g group) subject() string {
	switch {
	case slices.Contains(g.dims, domain.DimensionResource) && slices.Contains(g.dims, domain.DimensionService):
		return g.value(domain.DimensionResource) + " (" + g.value(domain.DimensionService) + ")"
	case slices.Contains(g.dims, domain.DimensionResource):
		return g.value(domain.DimensionResource)
	case slices.Contains(g.dims, domain.DimensionService):
		return g.value(domain.DimensionService)
	case slices.Contains(g.dims, domain.DimensionSKU):
		return g.value(domain.DimensionSKU)
	}
	return "all costs"
}

func (g group) account() string { return g.value(domain.DimensionBillingAccount) }

// name is the subject with its account, for example "Data Transfer in prod-main".
func (g group) name() string { return g.subject() + " in " + g.account() }

// sameParent reports whether two groups have the same values for the
// dimensions of parent, and the same currency and cost kind.
func sameParent(a, b group, parent []domain.Dimension) bool {
	for _, d := range parent {
		if a.value(d) != b.value(d) {
			return false
		}
	}
	return a.series.Currency == b.series.Currency && a.series.CostKind == b.series.CostKind
}

// billKinds are the cost kinds that the anomaly rules and the M5 optimization rules use (sections 5.4.2 and
// 5.4.3). Allocated cost is a share of actual cost, so it would show each change of a cluster a second time.
var billKinds = []domain.CostKind{domain.CostKindActual, domain.CostKindEstimated}

// fetchGroups reads the daily series of the dimensions with the actual and the estimated cost. The dimensions
// start with the provider and the billing account. The days of a series go from the first date to the reference
// date of its account and currency. Thus all groups of one account and currency have the same day indexes.
func fetchGroups(ctx context.Context, rc detection.RuleContext, dims []domain.Dimension, filters []domain.Filter, quantity bool) ([]group, error) {
	return fetchKindGroups(ctx, rc, dims, filters, quantity, billKinds)
}

// fetchKindGroups is fetchGroups with the cost kinds of the series.
func fetchKindGroups(ctx context.Context, rc detection.RuleContext, dims []domain.Dimension, filters []domain.Filter, quantity bool,
	kinds []domain.CostKind) ([]group, error) {
	span, ok := rc.Span()
	if !ok {
		return nil, nil
	}
	list, err := rc.Analytics.Series(ctx, analytics.SeriesRequest{
		Scope: domain.Scope{Filters: filters, CostKinds: kinds}, Period: span, Dimensions: dims, Quantity: quantity,
	})
	if err != nil {
		return nil, err
	}
	out := make([]group, 0, len(list))
	for _, s := range list {
		cov, ok := rc.Account(detection.Account{Provider: s.Values[0], ID: s.Values[1], Currency: s.Currency})
		if !ok {
			continue
		}
		p := domain.Period{From: cov.FirstDate, To: cov.ReferenceDate}
		// A series with days only after the reference date of its account has no settled day.
		if !slices.ContainsFunc(s.Days, func(d analytics.SeriesDay) bool { return p.Contains(d.Date) }) {
			continue
		}
		scope := domain.Scope{Currencies: []domain.Currency{s.Currency}, CostKinds: []domain.CostKind{s.CostKind}}
		for j, d := range dims {
			scope.Filters = append(scope.Filters, domain.Filter{Dimension: d, Values: []string{s.Values[j]}})
		}
		query := scope
		query.Filters = append(slices.Clone(scope.Filters), filters...)
		out = append(out, group{cov: cov, dims: dims, series: s, days: denseDays(s, p, missingSet(cov.MissingDays), missingSet(cov.TotalsDays)), scope: scope, query: query})
	}
	return out, nil
}

// oneUnit omits the groups of a scope that has more than one consumed unit.
// A finding scope has no unit, so such a scope would give two findings with
// the same key. Also, quantities in different units do not compare. The note
// names the scopes that it omitted, or is empty.
func oneUnit(groups []group) ([]group, string, error) {
	count := map[string]int{}
	keys := make([]string, len(groups))
	for i, g := range groups {
		key, err := domain.ScopeKey(g.scope)
		if err != nil {
			return nil, "", err
		}
		keys[i] = key
		count[key]++
	}
	var out []group
	var left []string
	for i, g := range groups {
		switch {
		case count[keys[i]] == 1:
			out = append(out, g)
		case !slices.Contains(left, g.name()):
			left = append(left, g.name())
		}
	}
	return out, leftOutNote(left), nil
}

// maxNames is the number of names that a note shows.
const maxNames = 5

// leftOutNote says which SKUs a rule omitted because they have more than one unit.
func leftOutNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	list := strings.Join(names[:min(len(names), maxNames)], ", ")
	if len(names) > maxNames {
		list += fmt.Sprintf(", and %d more", len(names)-maxNames)
	}
	return fmt.Sprintf("Omitted %s with more than one unit: %s.", plural(len(names), "SKU"), list)
}

// notes returns the note as a list, or an empty list when the note is empty.
func notes(note string) []string {
	if note == "" {
		return nil
	}
	return []string{note}
}

func missingSet(days []domain.Date) map[domain.Date]bool {
	out := make(map[domain.Date]bool, len(days))
	for _, d := range days {
		out[d] = true
	}
	return out
}

// days holds one value for each day of a period. A day with no records of the
// series has zero cost. A day with no data in the account and currency is missing.
type days struct {
	from     domain.Date
	cost     []domain.Decimal
	quantity []domain.Decimal
	missing  []bool
	// totals is true for a day whose records of the account come from a quick start (section 5.4.2, "Origin kind").
	totals []bool
}

func denseDays(s analytics.Series, p domain.Period, missing, totals map[domain.Date]bool) days {
	n := p.Days()
	d := days{from: p.From, cost: make([]domain.Decimal, n), quantity: make([]domain.Decimal, n), missing: make([]bool, n), totals: make([]bool, n)}
	for i := range n {
		d.cost[i], d.quantity[i] = zero, zero
		d.missing[i] = missing[p.From.AddDays(i)]
		d.totals[i] = totals[p.From.AddDays(i)]
	}
	for _, day := range s.Days {
		if p.Contains(day.Date) {
			i := p.From.DaysUntil(day.Date)
			d.cost[i], d.quantity[i] = day.Cost, day.Quantity
		}
	}
	return d
}

func (d days) date(i int) domain.Date { return d.from.AddDays(i) }

func (d days) index(date domain.Date) int { return d.from.DaysUntil(date) }

func (d days) len() int { return len(d.cost) }

// sum adds the values of the days from index i to index j.
func sum(values []domain.Decimal, i, j int) domain.Decimal {
	total := zero
	for k := max(i, 0); k <= j && k < len(values); k++ {
		total = total.Add(values[k])
	}
	return total
}

// mixed reports whether the days with data from index i to index j have both origin kinds.
func (d days) mixed(i, j int) bool {
	seen := map[bool]bool{}
	for k := max(i, 0); k <= j && k < len(d.totals); k++ {
		if !d.missing[k] {
			seen[d.totals[k]] = true
		}
	}
	return len(seen) > 1
}

// kindChange returns the index of the last day up to day i whose origin kind differs from the day with data before
// it, or 0 when the kind does not change.
func (d days) kindChange(i int) int {
	last, prev := 0, -1
	for k := 0; k <= i && k < len(d.totals); k++ {
		if d.missing[k] {
			continue
		}
		if prev >= 0 && d.totals[k] != d.totals[prev] {
			last = k
		}
		prev = k
	}
	return last
}

// byKind reports whether the rule must keep the origin kinds of the days of g apart: a group on a service, a
// sub-account, a SKU, or a resource. The names of these dimensions can differ between the totals of a quick start
// and the line items. The account totals of the two kinds are the same (section 5.4.2, "Origin kind").
func (g group) byKind() bool { return len(g.dims) > len(accountDims) }

func (d days) gaps(i, j int) int {
	n := 0
	for k := max(i, 0); k <= j && k < len(d.missing); k++ {
		if d.missing[k] {
			n++
		}
	}
	return n
}

// firstCost returns the index of the first day with a cost above zero, or -1.
func (d days) firstCost() int {
	return slices.IndexFunc(d.cost, func(v domain.Decimal) bool { return v.Sign() > 0 })
}

// spendKey is the account, the currency, and the cost kind of a monthly spend.
type spendKey struct {
	account detection.Account
	kind    domain.CostKind
}

func (g group) spendKey() spendKey { return spendKey{g.cov.Account, g.series.CostKind} }

// spends holds the daily total of each account, currency, and cost kind, for
// the limits that are a share of the monthly spend. The spend of an account
// does not change when another account gets new data.
type spends map[spendKey]days

func fetchSpends(ctx context.Context, rc detection.RuleContext) (spends, error) {
	groups, err := fetchGroups(ctx, rc, accountDims, costFilters(false), false)
	if err != nil {
		return nil, err
	}
	out := spends{}
	for _, g := range groups {
		out[g.spendKey()] = g.days
	}
	return out, nil
}

// monthlyWindow is the number of days that a monthly spend sums (section 5.3.4, rule 6).
const monthlyWindow = 30

// before returns the monthly spend of the 30 days before day i. With fewer
// days of data, it scales the sum to 30.44 days. Event rules use it, so that
// a day never depends on later days (section 5.4.2, "History").
func (s spends) before(g group, i int) domain.Decimal {
	return monthly(s[g.spendKey()], i-monthlyWindow, i-1)
}

// at returns the monthly spend of the 30 days that end at day i.
func (s spends) at(g group, i int) domain.Decimal {
	return monthly(s[g.spendKey()], i-monthlyWindow+1, i)
}

func monthly(d days, i, j int) domain.Decimal {
	i = max(i, 0)
	n := j - i + 1
	if n <= 0 {
		return zero
	}
	total := sum(d.cost, i, j)
	if n < monthlyWindow {
		return total.Mul(monthDays).Quo(domain.DecimalOf(int64(n)))
	}
	return total
}

// share returns percent % of v.
func share(v, percent domain.Decimal) domain.Decimal { return v.Mul(percent).Quo(hundred) }

// span is a run of consecutive passing days, from index start to index end.
type span struct{ start, end int }

// spans merges consecutive passing days into events (section 5.4.2, "History").
func spans(pass []bool) []span {
	var out []span
	for i, ok := range pass {
		if !ok {
			continue
		}
		if n := len(out); n > 0 && out[n-1].end == i-1 {
			out[n-1].end = i
			continue
		}
		out = append(out, span{i, i})
	}
	return out
}

// inLookback reports whether an event of g that ends on day index end ends
// inside the lookback window of the account of g.
func inLookback(rc detection.RuleContext, g group, end int) bool {
	return end >= g.days.index(g.cov.Lookback(rc.LookbackDays).From)
}

// period returns the dates of the days from index i to index j.
func (d days) period(i, j int) domain.Period {
	return domain.Period{From: d.date(i), To: d.date(j)}
}

// refs makes query references and keeps the first error.
type refs struct{ err error }

func (r *refs) make(f domain.QueryFunction, params any) *domain.QueryRef {
	ref, err := domain.NewQueryRef(f, params)
	if err != nil {
		r.err = cmp.Or(r.err, err)
		return nil
	}
	return &ref
}

func (r *refs) records(scope domain.Scope, p domain.Period) *domain.QueryRef {
	return r.make(domain.QueryRecords, analytics.RecordsRequest{Scope: scope, TagValues: domain.TagValuesAsCharged, Period: p, Limit: 100})
}

func (r *refs) trend(scope domain.Scope, p domain.Period, grain domain.Grain) *domain.QueryRef {
	return r.make(domain.QueryTrend, analytics.TrendRequest{QueryOptions: options(scope), Period: p, Grain: grain, TopN: 6})
}

// weeks is a trend of the 7-day weeks from the first day of p, the weeks that a rule sums.
func (r *refs) weeks(scope domain.Scope, p domain.Period) *domain.QueryRef {
	return r.make(domain.QueryTrend, analytics.TrendRequest{
		QueryOptions: options(scope), Period: p, Grain: domain.GrainWeek, RollingWeeks: true, TopN: 6,
	})
}

func (r *refs) summary(scope domain.Scope, p domain.Period) *domain.QueryRef {
	return r.make(domain.QuerySummary, analytics.SummaryRequest{QueryOptions: options(scope), Period: p})
}

func (r *refs) compare(scope domain.Scope, a, b domain.Period) *domain.QueryRef {
	return r.make(domain.QueryCompare, analytics.CompareRequest{QueryOptions: options(scope), PeriodA: a, PeriodB: b, TopN: 10})
}

func options(scope domain.Scope) analytics.QueryOptions {
	return analytics.QueryOptions{Scope: scope, Measure: domain.MeasureEffective, TagValues: domain.TagValuesAsCharged}
}

// spendScope is the scope of the monthly spend of the group: its account, currency, and cost kind.
func spendScope(g group) domain.Scope {
	filters := []domain.Filter{
		{Dimension: domain.DimensionProvider, Values: []string{g.cov.Provider}},
		{Dimension: domain.DimensionBillingAccount, Values: []string{g.cov.ID}},
	}
	return domain.Scope{Filters: append(filters, costFilters(false)...), Currencies: g.scope.Currencies, CostKinds: g.scope.CostKinds}
}

func moneyValue(m domain.Money) domain.ObservedValue { return domain.ObservedValue{Money: &m} }

func numberValue(d domain.Decimal, unit string) domain.ObservedValue {
	d = d.Round(scale)
	return domain.ObservedValue{Number: &d, Unit: unit}
}

func textValue(s string) domain.ObservedValue { return domain.ObservedValue{Text: s} }

// ratio returns (b − a) ÷ a, or nil when a is zero.
func ratio(a, b domain.Decimal) *domain.Decimal {
	if a.IsZero() {
		return nil
	}
	r := b.Sub(a).Quo(a).Round(scale)
	return &r
}

// draft is what a rule knows about one finding before the shared steps.
type draft struct {
	group       group
	event       *domain.Period
	title       string
	why         string
	observation domain.Observation
	evidence    []domain.EvidenceItem
	impact      domain.Money
	label       domain.ImpactLabel
	// strength says why the finding is as sure as it is. Each item of lower lowers the confidence one level.
	strength    string
	lower       []string
	missingData []string
	// riskPeriod holds the days whose tags show if the costs are in production.
	riskPeriod domain.Period
	baseRisk   domain.Risk
	riskReason string
	// savings is the estimate of an optimization finding.
	savings *savings.Estimate
	// steps are the values of the next steps that only some rules have.
	steps stepValues
}

// productionTags are the tag keys and values that mark production costs.
var (
	productionKeys   = []string{"env", "environment"}
	productionValues = []string{"prod", "production"}
)

// finish adds the confidence, the risk, and the next steps (section 5.6).
func finish(ctx context.Context, rc detection.RuleContext, ruleID string, d draft) (detection.Finding, error) {
	risk, riskReasons, err := riskOf(ctx, rc, d)
	if err != nil {
		return detection.Finding{}, err
	}
	steps, err := nextSteps(ruleID, d.group, d.steps)
	if err != nil {
		return detection.Finding{}, err
	}
	f := detection.Finding{
		Scope: d.group.scope, Title: titleText(d.title), Observation: d.observation, WhyItMatters: d.why, Evidence: d.evidence,
		Impact: d.impact, ImpactLabel: d.label, Confidence: confidenceOf(len(d.lower)),
		ConfidenceReasons: append([]string{d.strength}, d.lower...), Risk: risk, RiskReasons: riskReasons,
		MissingData: d.missingData, NextSteps: steps, Savings: d.savings,
	}
	if f.MissingData == nil {
		f.MissingData = []string{}
	}
	if d.event != nil {
		start, end := d.event.From, d.event.To
		f.EventStart, f.EventEnd = &start, &end
	}
	return f, nil
}

// addFinding finishes the draft and adds the finding to the result.
func addFinding(ctx context.Context, rc detection.RuleContext, ruleID string, res *detection.Result, dr draft) error {
	f, err := finish(ctx, rc, ruleID, dr)
	if err != nil {
		return err
	}
	res.Findings = append(res.Findings, f)
	return nil
}

// daysWithNoData lowers the confidence for the days with no data. where
// names the days, for example "in these weeks".
func (dr *draft) daysWithNoData(gaps int, where string) {
	if gaps == 0 {
		return
	}
	dr.lower = append(dr.lower, fmt.Sprintf("%s %s have no data.", sentence(plural(gaps, "day")), where))
	dr.missingData = append(dr.missingData, fmt.Sprintf("Billing data for the %s with no data.", plural(gaps, "day")))
}

// confidenceOf starts at high and lowers one level for each reason.
func confidenceOf(lowered int) domain.Confidence {
	levels := domain.Confidence("").Values()
	return levels[min(lowered, len(levels)-1)]
}

// riskOf raises the base risk one level when the costs have a production tag.
func riskOf(ctx context.Context, rc detection.RuleContext, d draft) (domain.Risk, []string, error) {
	values, err := rc.Analytics.TagValuesIn(ctx, d.group.query, d.riskPeriod, productionKeys)
	if err != nil {
		return "", nil, err
	}
	reasons := []string{d.riskReason}
	i := slices.IndexFunc(values, func(v string) bool { return slices.Contains(productionValues, v) })
	if i < 0 {
		return d.baseRisk, reasons, nil
	}
	levels := domain.Risk("").Values()
	risk := levels[min(slices.Index(levels, d.baseRisk)+1, len(levels)-1)]
	// The reason does not repeat the value, because the key need not be on the tag allowlist of the AI provider.
	reasons = append(reasons, "The costs have a production tag, so a change can affect production.")
	return risk, reasons, nil
}

// titleText keeps a number and its percent sign together, with a no-break space, because the UI shows a title as a heading.
func titleText(title string) string { return strings.ReplaceAll(title, " %", "\u00a0%") }
