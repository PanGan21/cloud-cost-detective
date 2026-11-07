package rules

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// k8sRequests finds Kubernetes workloads whose CPU or memory requests are much higher than their use (section 5.4.3).
// Kubernetes reserves node capacity for each request, so a request that is too high costs money also when the
// workload is idle.
type k8sRequests struct{}

func (k8sRequests) ID() string            { return savings.RuleK8sRequests }
func (k8sRequests) Version() string       { return "2.0" }
func (k8sRequests) Kind() domain.RuleKind { return domain.RuleContinuous }
func (k8sRequests) Name() string          { return "Kubernetes requests" }
func (k8sRequests) Description() string {
	return "Kubernetes workloads that request much more CPU or memory than they use."
}
func (k8sRequests) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedKubernetes, domain.NeedIdentityLinks}
}
func (k8sRequests) DefaultParams() []detection.Param {
	return []detection.Param{
		param("cpu_p95_limit", "CPU p95 limit", "The 95th percentile of the CPU use must be at or below this share of the CPU request.",
			domain.ParamPercent, "50", "1", "100"),
		param("memory_max_limit", "Memory maximum limit", "The highest memory use must be at or below this share of the memory request.",
			domain.ParamPercent, "50", "1", "100"),
		minDaysParam(),
		minSavingsParam(),
	}
}

// k8sLimits are the limits of optimize.k8s_requests.
type k8sLimits struct {
	cpu, memory, minSavings domain.Decimal
	minDays                 int
}

func readK8sLimits(p detection.Params) (k8sLimits, error) {
	cpu, err1 := decimal(p, "cpu_p95_limit")
	memory, err2 := decimal(p, "memory_max_limit")
	minSavings, err3 := decimal(p, "min_savings")
	minDays, err4 := whole(p, "min_sample_days")
	return k8sLimits{cpu: cpu, memory: memory, minSavings: minSavings, minDays: minDays}, errors.Join(err1, err2, err3, err4)
}

// k8sTarget is the allocated cost of a workload in its window, with the parts of the SKUs cpu and memory.
type k8sTarget struct {
	target
	cpuCost, memoryCost domain.Decimal
}

// allocatedFilters keep the usage rows of the SKUs cpu and memory (section 5.4.3, rule 2).
func allocatedFilters() []domain.Filter {
	return append(costFilters(false), domain.Filter{Dimension: domain.DimensionSKU, Values: analytics.AllocatedSKUs})
}

var allocatedKinds = []domain.CostKind{domain.CostKindAllocated}

// k8sTargets returns the allocated CPU and memory cost of each workload in its window, by resource ID.
func k8sTargets(ctx context.Context, rc detection.RuleContext) (map[string][]k8sTarget, error) {
	groups, err := fetchKindGroups(ctx, rc, optimizeDims, allocatedFilters(), false, allocatedKinds)
	if err != nil {
		return nil, err
	}
	skuDims := append(slices.Clone(optimizeDims), domain.DimensionSKU)
	parts, err := fetchKindGroups(ctx, rc, skuDims, allocatedFilters(), false, allocatedKinds)
	if err != nil {
		return nil, err
	}
	out := map[string][]k8sTarget{}
	for id, list := range targetsOf(groups) {
		for _, t := range list {
			kt := k8sTarget{target: t, cpuCost: zero, memoryCost: zero}
			for _, p := range parts {
				if p.series.Currency != t.series.Currency || !sameValues(p, t.group) {
					continue
				}
				part := sum(p.days.cost, p.days.index(t.costStart()), p.days.index(t.window.To))
				switch p.value(domain.DimensionSKU) {
				case analytics.AllocatedSKUs[0]:
					kt.cpuCost = kt.cpuCost.Add(part)
				case analytics.AllocatedSKUs[1]:
					kt.memoryCost = kt.memoryCost.Add(part)
				}
			}
			out[id] = append(out[id], kt)
		}
	}
	return out, nil
}

// k8sUse is the requests and the use of a workload in its window.
type k8sUse struct {
	cpu, memory analytics.RequestShares
	// pc and mm are the CPU p95 share and the memory maximum share, in percent. mm is zero with no memory pairs.
	pc, mm             domain.Decimal
	cpuPass, memPass   bool
	cpuRequest, memReq *domain.Decimal
}

func (u k8sUse) hasMemory() bool { return u.memory.Pairs > 0 }

func (r k8sRequests) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	l, err := readK8sLimits(rc.Params)
	if err != nil {
		return detection.Result{}, err
	}
	resources, err := metricResources(ctx, rc, []string{domain.MetricK8sCPURequest}, "")
	if err != nil {
		return detection.Result{}, err
	}
	if len(resources) == 0 {
		return noLinks(r), nil
	}
	costs, err := k8sTargets(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	cov := coverage{need: domain.NeedKubernetes}
	var noRequest []string
	res := detection.Result{Status: domain.RuleEvaluated}
	for _, mr := range resources {
		cov.examineResource(mr.ResourceID)
		for _, t := range costs[mr.ResourceID] {
			if t.cost.Sign() <= 0 {
				cov.examine(t.target)
				continue
			}
			cpu, err := rc.Analytics.RequestShares(ctx, mr.ResourceID, domain.MetricK8sCPURequest, domain.MetricK8sCPUUsage, t.window)
			if err != nil {
				return detection.Result{}, err
			}
			if !cov.checkPairs(t.target, cpu, l.minDays) {
				if cpu.Requests > 0 && cpu.PositiveRequests == 0 {
					noRequest = appendNew(noRequest, mr.ResourceID)
				}
				continue
			}
			cov.examine(t.target)
			u, err := k8sUseOf(ctx, rc, t, cpu, l)
			if err != nil {
				return detection.Result{}, err
			}
			if !u.cpuPass && !u.memPass {
				continue
			}
			if t.target, err = named(ctx, rc, t.target); err != nil {
				return detection.Result{}, err
			}
			dr, ok, err := r.draft(ctx, rc, t, u, l)
			if err != nil {
				return detection.Result{}, err
			}
			if ok {
				if err := addFinding(ctx, rc, r.ID(), &res, dr); err != nil {
					return detection.Result{}, err
				}
			}
		}
	}
	unlinked, err := rc.Analytics.UnlinkedMetricAliases(ctx, []string{domain.MetricK8sCPURequest})
	if err != nil {
		return detection.Result{}, err
	}
	if err := cov.useNames(ctx, rc); err != nil {
		return detection.Result{}, err
	}
	notes := cov.notes(l.minDays, unlinked, "Kubernetes samples")
	if len(noRequest) > 0 {
		names, err := rc.Analytics.DisplayNames(ctx, noRequest, rc.SharedNames)
		if err != nil {
			return detection.Result{}, err
		}
		short := make([]string, len(noRequest))
		for i, id := range noRequest {
			short[i] = names[id]
		}
		notes = append(notes, fmt.Sprintf("%s %s no CPU request: %s.", plural(len(short), "workload"), hasHave(len(short)), nameList(short)))
	}
	return cov.result(res, l.minDays, notes), nil
}

// checkPairs reports whether the CPU pairs of a workload cover enough days of the window. Else it records why not.
// A workload with no request samples above 0 has no pairs, and the rule omits it.
func (c *coverage) checkPairs(t target, cpu analytics.RequestShares, minDays int) bool {
	if int(cpu.DaysWithPairs) >= minDays {
		return true
	}
	c.maxDays = max(c.maxDays, int(cpu.DaysWithPairs))
	c.omit(t)
	switch {
	case cpu.Requests == 0:
		c.ended = appendNew(c.ended, t.resource())
		c.windowStart = t.window.From
	case cpu.PositiveRequests > 0:
		c.short = appendNew(c.short, t.resource())
	}
	return false
}

// k8sUseOf reads the memory pairs and the current requests of a workload, and checks the conditions.
func k8sUseOf(ctx context.Context, rc detection.RuleContext, t k8sTarget, cpu analytics.RequestShares, l k8sLimits) (k8sUse, error) {
	u := k8sUse{cpu: cpu}
	var err error
	if u.memory, err = rc.Analytics.RequestShares(ctx, t.resource(), domain.MetricK8sMemRequest, domain.MetricK8sMemUsage, t.window); err != nil {
		return k8sUse{}, err
	}
	if u.pc, err = shareDecimal(cpu.P95, t.resource()); err != nil {
		return k8sUse{}, err
	}
	u.cpuPass = u.pc.CmpTo(l.cpu) <= 0
	if u.hasMemory() {
		if u.mm, err = shareDecimal(u.memory.Max, t.resource()); err != nil {
			return k8sUse{}, err
		}
		u.memPass = u.mm.CmpTo(l.memory) <= 0
	}
	// The current request is the median of the request samples of the last 7 days of the window.
	last := domain.Period{From: t.window.To.AddDays(-6), To: t.window.To}
	if u.cpuRequest, err = median(ctx, rc, t.resource(), domain.MetricK8sCPURequest, last); err != nil {
		return k8sUse{}, err
	}
	if u.memReq, err = median(ctx, rc, t.resource(), domain.MetricK8sMemRequest, last); err != nil {
		return k8sUse{}, err
	}
	return u, nil
}

// shareDecimal changes a share into a percent.
func shareDecimal(v *float64, resource string) (domain.Decimal, error) {
	if v == nil {
		return zero, nil
	}
	d, err := analytics.FloatDecimal(*v)
	if err != nil {
		return zero, fmt.Errorf("the samples of %s: %w", resource, err)
	}
	return d.Mul(hundred), nil
}

// median returns the nearest-rank median of the samples of a metric in a period, or nil with no samples.
func median(ctx context.Context, rc detection.RuleContext, resource, metric string, p domain.Period) (*domain.Decimal, error) {
	s, err := rc.Analytics.MetricSummary(ctx, analytics.MetricSummaryRequest{Resource: resource, Metric: metric, Period: p})
	if err != nil || s.P50 == nil {
		return nil, err
	}
	d, err := analytics.FloatDecimal(*s.P50)
	if err != nil {
		return nil, fmt.Errorf("the samples of %s: %w", resource, err)
	}
	return &d, nil
}

// usualStepLimit is the longest usual step of usage samples that shows short peaks: 15 minutes (section 5.4.3, point 4).
const usualStepLimit = 15 * 60

// gib is the number of bytes of one GiB.
var gib = domain.DecimalOf(1 << 30)

func (r k8sRequests) draft(ctx context.Context, rc detection.RuleContext, t k8sTarget, u k8sUse, l k8sLimits) (draft, bool, error) {
	res := t.name
	cpuCost, memCost := t.monthly(t.cpuCost), t.monthly(t.memoryCost)
	observed := []savings.Assumption{
		observedAmount(savings.ObservedCPUCost, "Allocated CPU cost each month", cpuCost, t.currency()),
		observedAmount(savings.ObservedMemoryCost, "Allocated memory cost each month", memCost, t.currency()),
	}
	// A share whose condition does not pass is not an input, so its part of the savings is 0 (section 5.5).
	if u.cpuPass {
		observed = append(observed, observedValue(savings.ObservedCPUShare, "CPU p95, share of the request", savings.UnitPercent, u.pc))
	}
	if u.memPass {
		observed = append(observed, observedValue(savings.ObservedMemoryShare, "Memory maximum, share of the request", savings.UnitPercent, u.mm))
	}
	detail := fmt.Sprintf("Allocated cost of %s: CPU %s and memory %s a month", res, moneyText(t.money(cpuCost)), moneyText(t.money(memCost)))
	e, err := savings.Calculate(savings.Input{
		RuleID: r.ID(), Baseline: t.money(t.baseline), Observed: observed, PriceSource: savings.PriceAllocated, PriceDetail: detail,
	}, nil, nil)
	if err != nil {
		return draft{}, false, err
	}
	if e.Expected.CmpTo(l.minSavings) < 0 {
		return draft{}, false, nil
	}
	rf := &refs{}
	dr := draft{group: t.group, riskPeriod: t.window, baseRisk: domain.RiskMedium}
	dr.title = fmt.Sprintf("Workload %s may request too much %s", res, k8sWords(u.cpuPass, u.memPass))
	dr.why = fmt.Sprintf("Kubernetes reserves node capacity for each request, so a request that is too high costs money also when the "+
		"workload is idle. %s has about %s a month of allocated CPU and memory cost.", res, moneyText(t.money(t.baseline)))
	dr.riskReason = "A lower request can slow the workload when its node is busy. " +
		"A lower memory request can also let Kubernetes stop the pod when the node has no free memory."
	dr.strength = k8sStrength(u, l)
	dr.observation = k8sObservation(rf, t, u, l)
	dr.evidence = k8sEvidence(rf, t, u)
	k8sPoints(&dr, res, u)
	tags, err := rc.Analytics.ResourceTags(ctx, t.query, t.window)
	if err != nil {
		return draft{}, false, err
	}
	dr.evidence = append(dr.evidence, domain.EvidenceItem{ID: fmt.Sprintf("E%d", len(dr.evidence)+1), Label: "Tags", Value: tagsValue(tags),
		QueryRef: rf.records(t.query, t.window)})
	dr.steps = stepValues{Short: res}
	if u.cpuPass {
		dr.steps.CPUShare = newRequestText(u.pc)
	}
	if u.memPass {
		dr.steps.MemoryShare = newRequestText(u.mm)
	}
	dr.withSavings(e)
	return dr, true, rf.err
}

// k8sWords names the requests whose condition passes: "CPU", "memory", or "CPU and memory".
func k8sWords(cpu, memory bool) string {
	switch {
	case cpu && memory:
		return "CPU and memory"
	case cpu:
		return "CPU"
	}
	return "memory"
}

func k8sStrength(u k8sUse, l k8sLimits) string {
	switch {
	case u.cpuPass && u.memPass:
		return fmt.Sprintf("The CPU p95 of %s and the memory maximum of %s of the requests are at or below the limits of %s %% and %s %%.",
			pctText(u.pc), pctText(u.mm), l.cpu, l.memory)
	case u.cpuPass:
		return fmt.Sprintf("The CPU p95 of %s of the request is at or below the limit of %s %%.", pctText(u.pc), l.cpu)
	}
	return fmt.Sprintf("The memory maximum of %s of the request is at or below the limit of %s %%.", pctText(u.mm), l.memory)
}

// k8sObservation compares the CPU p95 share with the CPU limit, or the memory maximum share with the memory limit
// when only the memory condition passes. The chart shows the daily CPU use and the CPU request × the CPU limit.
func k8sObservation(rf *refs, t k8sTarget, u k8sUse, l k8sLimits) domain.Observation {
	summary := fmt.Sprintf("The CPU use of %s had a p95 of %s of its request %s.", t.name, pctText(u.pc), fullSpanText(t.window))
	if u.hasMemory() {
		summary += fmt.Sprintf(" The memory use had a maximum of %s of its request.", pctText(u.mm))
	}
	observed, limit := u.pc, l.cpu
	if !u.cpuPass {
		observed, limit = u.mm, l.memory
	}
	o := domain.Observation{
		Summary: summary, Observed: pctValue(observed), Limit: ptr(pctValue(limit)), Difference: ptr(limitDifference(observed, limit)),
		Period: t.window,
		Method: "The use ÷ the request of each pair of samples with the same time in the last 30 days: " +
			"the 95th percentile for the CPU, and the maximum for the memory.",
		Chart: rf.daily(t.resource(), domain.MetricK8sCPUUsage, t.window),
	}
	if u.cpuRequest != nil {
		o.ChartLimit = ptr(cleanValue(share(*u.cpuRequest, l.cpu), domain.UnitCores))
	}
	return o
}

func k8sEvidence(rf *refs, t k8sTarget, u k8sUse) []domain.EvidenceItem {
	res := t.resource()
	out := []domain.EvidenceItem{{Label: "CPU p95, share of the request", Value: pctValue(u.pc),
		QueryRef: rf.samples(res, domain.MetricK8sCPUUsage, t.window)}}
	if u.hasMemory() {
		out = append(out, domain.EvidenceItem{Label: "Memory maximum, share of the request", Value: pctValue(u.mm),
			QueryRef: rf.samples(res, domain.MetricK8sMemUsage, t.window)})
	}
	last := domain.Period{From: t.window.To.AddDays(-6), To: t.window.To}
	if u.cpuRequest != nil {
		out = append(out, domain.EvidenceItem{Label: "CPU request, last 7 days", Value: cleanValue(*u.cpuRequest, domain.UnitCores),
			QueryRef: rf.samples(res, domain.MetricK8sCPURequest, last)})
	}
	if u.memReq != nil {
		out = append(out, domain.EvidenceItem{Label: "Memory request, last 7 days", Value: cleanValue(u.memReq.Quo(gib), "GiB"),
			QueryRef: rf.samples(res, domain.MetricK8sMemRequest, last)})
	}
	for _, part := range []struct {
		label, sku string
		cost       domain.Decimal
	}{{"Allocated CPU cost", analytics.AllocatedSKUs[0], t.cpuCost}, {"Allocated memory cost", analytics.AllocatedSKUs[1], t.memoryCost}} {
		query := t.scope
		query.Filters = append(append(slices.Clone(t.scope.Filters), costFilters(false)...),
			domain.Filter{Dimension: domain.DimensionSKU, Values: []string{part.sku}})
		out = append(out, domain.EvidenceItem{Label: part.label + ", " + t.costSpan(), Value: moneyValue(t.money(part.cost)),
			QueryRef: rf.records(query, t.window), ValueIsTotal: true})
	}
	for i := range out {
		out[i].ID = fmt.Sprintf("E%d", i+1)
	}
	return out
}

// costSpan is "last 30 days", or the days that the cost scales from.
func (t target) costSpan() string {
	if t.costDays < windowDays {
		return plural(t.costDays, "day")
	}
	return "last 30 days"
}

// k8sPoints lowers the confidence for each point of optimize.k8s_requests (section 5.4.3).
func k8sPoints(dr *draft, name string, u k8sUse) {
	if !u.hasMemory() {
		dr.lower = append(dr.lower, fmt.Sprintf("The tool has no memory metrics of %s.", name))
		dr.missingData = append(dr.missingData, "Memory metrics of "+name)
	}
	if u.cpu.DaysWithPairs < windowDays {
		dr.lower = append(dr.lower, fmt.Sprintf("%s has CPU request and usage samples on %d of the %d days of the window.",
			name, u.cpu.DaysWithPairs, windowDays))
	}
	if u.cpu.Hours > 0 && 10*u.cpu.HoursWithPairs < 9*u.cpu.Hours {
		covered := domain.DecimalOf(100 * u.cpu.HoursWithPairs).Quo(domain.DecimalOf(u.cpu.Hours))
		dr.lower = append(dr.lower, fmt.Sprintf("CPU request and usage samples cover %s of the hours of the window.", pctText(covered)))
	}
	if slowSteps(u.cpu.UsageStep) || slowSteps(u.memory.UsageStep) {
		dr.lower = append(dr.lower, fmt.Sprintf("The usage samples of %s are hourly averages. Short CPU and memory peaks can be higher.", name))
	}
}

func slowSteps(step *float64) bool { return step != nil && *step > usualStepLimit }

// newRequestText is the new request as a share of the current request, with the default headroom of the estimate,
// for example "33 %". It rounds up to a whole percent, so that the new request keeps at least the headroom.
func newRequestText(observed domain.Decimal) string {
	headroom := domain.MustDecimal(savings.Assumptions(savings.RuleK8sRequests)[0].Default)
	v := observed.Mul(hundred.Add(headroom)).Quo(hundred)
	if v.CmpTo(hundred) > 0 {
		v = hundred
	}
	whole := v.Round(0)
	if whole.CmpTo(v) < 0 {
		whole = whole.Add(domain.DecimalOf(1))
	}
	return whole.String() + " %"
}
