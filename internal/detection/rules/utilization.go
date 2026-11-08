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

// utilizationLimits are the limits of optimize.idle_compute and optimize.oversized.
type utilizationLimits struct {
	cpuP95, cpuMax, memP95, minSavings domain.Decimal
	minDays                            int
}

func readUtilizationLimits(p detection.Params) (utilizationLimits, error) {
	cpuP95, err1 := decimal(p, "cpu_p95_limit")
	cpuMax, err2 := decimal(p, "cpu_max_limit")
	memP95, err3 := decimal(p, "memory_p95_limit")
	minSavings, err4 := decimal(p, "min_savings")
	minDays, err5 := whole(p, "min_sample_days")
	return utilizationLimits{cpuP95: cpuP95, cpuMax: cpuMax, memP95: memP95, minSavings: minSavings, minDays: minDays},
		errors.Join(err1, err2, err3, err4, err5)
}

// below is "below" for a rule that needs values under the limits, or "at or below" for a rule that also accepts the limits.
func utilizationParams(p95, mx, mem, below string) []detection.Param {
	return []detection.Param{
		param("cpu_p95_limit", "CPU p95 limit", "The 95th percentile of the CPU utilization must be "+below+" this value.",
			domain.ParamPercent, p95, "1", "100"),
		param("cpu_max_limit", "CPU maximum limit", "The highest CPU utilization must be "+below+" this value.",
			domain.ParamPercent, mx, "1", "100"),
		param("memory_p95_limit", "Memory p95 limit", "When memory metrics exist, the 95th percentile of the memory utilization must be "+below+" this value.",
			domain.ParamPercent, mem, "1", "100"),
		minDaysParam(),
		minSavingsParam(),
	}
}

// utilization is the CPU and the memory of one resource in its window.
type utilization struct {
	cpu, mem stat
	// cpuSamples tells on how many days and hours the CPU has samples.
	cpuSamples analytics.MetricSummary
	hasMem     bool
}

// under reports whether the utilization is below the limits. With orEqual, a value equal to a limit also passes.
func (u utilization) under(l utilizationLimits, orEqual bool) bool {
	below := func(v, limit domain.Decimal) bool {
		c := v.CmpTo(limit)
		return c < 0 || (orEqual && c == 0)
	}
	return below(u.cpu.p95, l.cpuP95) && below(u.cpu.max, l.cpuMax) && (!u.hasMem || below(u.mem.p95, l.memP95))
}

// idleLimits returns the limits of optimize.idle_compute in the run, also when it is off. optimize.oversized
// omits each resource that they match, so that a resource gets at most one of the two findings.
func idleLimits(rc detection.RuleContext) (utilizationLimits, error) {
	p, ok := rc.RuleParams[savings.RuleIdleCompute]
	if !ok {
		p = detection.Values(idleCompute{}, detection.Setting{})
	}
	return readUtilizationLimits(p)
}

// utilizationRule is the shared part of optimize.idle_compute and optimize.oversized.
type utilizationRule interface {
	detection.Rule
	// matches reports whether the utilization passes the limits l of the rule. idle are the limits of optimize.idle_compute.
	matches(u utilization, l, idle utilizationLimits) bool
	draft(ctx context.Context, rc detection.RuleContext, t target, u utilization, l utilizationLimits) (draft, bool, error)
}

func evaluateUtilization(ctx context.Context, rc detection.RuleContext, r utilizationRule) (detection.Result, error) {
	l, err := readUtilizationLimits(rc.Params)
	if err != nil {
		return detection.Result{}, err
	}
	idle, err := idleLimits(rc)
	if err != nil {
		return detection.Result{}, err
	}
	resources, err := metricResources(ctx, rc, []string{domain.MetricCPU}, domain.MetricGPU)
	if err != nil {
		return detection.Result{}, err
	}
	if len(resources) == 0 {
		return noLinks(r), nil
	}
	costs, err := targets(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	cov := coverage{need: domain.NeedMetricCPU}
	cache := statsCache{}
	res := detection.Result{Status: domain.RuleEvaluated}
	err = cov.sampledTargets(ctx, rc, resources, costs, domain.MetricCPU, l.minDays, func(mr analytics.MetricResource, t target, s analytics.MetricSummary) error {
		u := utilization{cpuSamples: s, hasMem: slices.Contains(mr.Metrics, domain.MetricMemory)}
		var err error
		if u.cpu, err = statOf(s, mr.ResourceID); err != nil {
			return err
		}
		if u.hasMem {
			mem, err := cache.get(ctx, rc, mr.ResourceID, domain.MetricMemory, t.window)
			if err != nil {
				return err
			}
			if u.mem, err = statOf(mem, mr.ResourceID); err != nil {
				return err
			}
			u.hasMem = mem.Samples > 0
		}
		if !r.matches(u, l, idle) {
			return nil
		}
		if t, err = named(ctx, rc, t); err != nil {
			return err
		}
		dr, ok, err := r.draft(ctx, rc, t, u, l)
		if err != nil || !ok {
			return err
		}
		return addFinding(ctx, rc, r.ID(), &res, dr)
	})
	if err != nil {
		return detection.Result{}, err
	}
	unlinked, err := rc.Analytics.UnlinkedMetricAliases(ctx, []string{domain.MetricCPU})
	if err != nil {
		return detection.Result{}, err
	}
	if err := cov.useNames(ctx, rc); err != nil {
		return detection.Result{}, err
	}
	return cov.result(res, l.minDays, cov.notes(l.minDays, unlinked, "CPU samples")), nil
}

// utilizationDraft has the parts that both rules share: the observation, the
// evidence of the metrics, the cost, and the tags, and the confidence points.
func utilizationDraft(ctx context.Context, rc detection.RuleContext, t target, u utilization, limit domain.Decimal) (draft, *refs, error) {
	res := t.name
	rf := &refs{}
	dr := draft{group: t.group, riskPeriod: t.window, baseRisk: domain.RiskMedium}
	summary := fmt.Sprintf("The CPU utilization of %s had a p95 of %s and a maximum of %s %s.",
		res, pctText(u.cpu.p95), pctText(u.cpu.max), fullSpanText(t.window))
	if u.hasMem {
		summary += fmt.Sprintf(" The memory p95 was %s.", pctText(u.mem.p95))
	}
	dr.observation = domain.Observation{
		Summary: summary, Observed: pctValue(u.cpu.p95), Difference: ptr(limitDifference(u.cpu.p95, limit)), Period: t.window,
		Method: "95th percentile and maximum of all CPU samples of the last 30 days, against the CPU p95 limit.",
		Chart:  rf.daily(t.resource(), domain.MetricCPU, t.window), ChartLimit: ptr(cleanValue(limit, "%")),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "CPU p95, last 30 days", Value: pctValue(u.cpu.p95), QueryRef: rf.samples(t.resource(), domain.MetricCPU, t.window)},
		{ID: "E2", Label: "CPU maximum, last 30 days", Value: pctValue(u.cpu.max), QueryRef: rf.samples(t.resource(), domain.MetricCPU, t.window)},
	}
	if u.hasMem {
		dr.evidence = append(dr.evidence, domain.EvidenceItem{
			ID: "E3", Label: "Memory p95, last 30 days", Value: pctValue(u.mem.p95), QueryRef: rf.samples(t.resource(), domain.MetricMemory, t.window),
		})
	} else {
		dr.lower = append(dr.lower, fmt.Sprintf("The tool has no memory metrics of %s.", res))
		dr.missingData = append(dr.missingData, "Memory metrics of "+res)
	}
	samplePoints(&dr, t, u.cpuSamples)
	tags, err := tagPoint(ctx, rc, &dr, t)
	if err != nil {
		return draft{}, nil, err
	}
	if err := containersPoint(ctx, rc, &dr, t); err != nil {
		return draft{}, nil, err
	}
	dr.evidence = append(dr.evidence, t.costEvidence(rf, fmt.Sprintf("E%d", len(dr.evidence)+1)))
	dr.evidence = append(dr.evidence, domain.EvidenceItem{ID: fmt.Sprintf("E%d", len(dr.evidence)+1), Label: "Tags", Value: tagsValue(tags), QueryRef: rf.records(t.query, t.window)})
	return dr, rf, nil
}

func utilizationObserved(u utilization) []savings.Assumption {
	out := []savings.Assumption{
		observedValue("cpu_p95", "CPU p95", savings.UnitPercent, u.cpu.p95),
		observedValue("cpu_max", "CPU maximum", savings.UnitPercent, u.cpu.max),
	}
	if u.hasMem {
		out = append(out, observedValue("memory_p95", "Memory p95", savings.UnitPercent, u.mem.p95))
	}
	return out
}

// idleCompute finds compute with sustained low utilization (section 5.4.3).
type idleCompute struct{}

func (idleCompute) ID() string            { return savings.RuleIdleCompute }
func (idleCompute) Version() string       { return "1.0" }
func (idleCompute) Kind() domain.RuleKind { return domain.RuleContinuous }
func (idleCompute) Name() string          { return "Idle compute" }
func (idleCompute) Description() string {
	return "Servers with almost no CPU use for 30 days, for example a test server that nobody stopped."
}
func (idleCompute) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedResourceID, domain.NeedMetricCPU, domain.NeedIdentityLinks}
}
func (idleCompute) DefaultParams() []detection.Param {
	return utilizationParams("5", "20", "20", "below")
}

func (r idleCompute) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	return evaluateUtilization(ctx, rc, r)
}

func (idleCompute) matches(u utilization, l, _ utilizationLimits) bool { return u.under(l, false) }

func (r idleCompute) draft(ctx context.Context, rc detection.RuleContext, t target, u utilization, l utilizationLimits) (draft, bool, error) {
	e, ok, err := estimate(r.ID(), t, utilizationObserved(u), l.minSavings, "")
	if err != nil || !ok {
		return draft{}, false, err
	}
	dr, rf, err := utilizationDraft(ctx, rc, t, u, l.cpuP95)
	if err != nil {
		return draft{}, false, err
	}
	res := t.name
	dr.title = fmt.Sprintf("Server %s may be idle", res)
	dr.why = fmt.Sprintf("A server with almost no load costs as much as a busy one. The server %s costs about %s a month.",
		res, moneyText(t.money(t.baseline)))
	dr.strength = fmt.Sprintf("The CPU p95 of %s and the maximum of %s are below the limits of %s %% and %s %%.",
		pctText(u.cpu.p95), pctText(u.cpu.max), l.cpuP95, l.cpuMax)
	dr.riskReason = "A stop of the server stops all that runs on it. Make sure that nothing uses it."
	dr.withSavings(e)
	return dr, true, rf.err
}

// oversized finds instances that may be too large (section 5.4.3).
type oversized struct{}

func (oversized) ID() string            { return savings.RuleOversized }
func (oversized) Version() string       { return "1.0" }
func (oversized) Kind() domain.RuleKind { return domain.RuleContinuous }
func (oversized) Name() string          { return "Oversized instances" }
func (oversized) Description() string {
	return "Instances whose CPU and memory use stay low, so that a size of one half is enough. " +
		"The rule omits the servers that the limits of Idle compute find."
}
func (oversized) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedResourceID, domain.NeedMetricCPU, domain.NeedIdentityLinks}
}
func (oversized) DefaultParams() []detection.Param {
	return utilizationParams("40", "80", "40", "at or below")
}

// ReadsLimitsOf names the limits of optimize.idle_compute that decide which resources the rule omits.
func (oversized) ReadsLimitsOf() map[string][]string {
	return map[string][]string{savings.RuleIdleCompute: {"cpu_p95_limit", "cpu_max_limit", "memory_p95_limit"}}
}

func (r oversized) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	return evaluateUtilization(ctx, rc, r)
}

// matches needs the limits and that the idle condition does not match.
func (oversized) matches(u utilization, l, idle utilizationLimits) bool {
	return u.under(l, true) && !u.under(idle, false)
}

func (r oversized) draft(ctx context.Context, rc detection.RuleContext, t target, u utilization, l utilizationLimits) (draft, bool, error) {
	res := t.name
	observed := utilizationObserved(u)
	records, err := inventory(ctx, rc, t.resource())
	if err != nil {
		return draft{}, false, err
	}
	instanceType := ""
	if len(records) > 0 {
		instanceType = records[0].InstanceType
	}
	rate, unit, err := currentRate(ctx, rc, t)
	if err != nil {
		return draft{}, false, err
	}
	detail := ""
	if unit != "" {
		observed = append(observed, observedMoney(savings.ObservedCurrentRate, "Current price for each "+savings.UnitWords(unit, true), rate, t.currency()),
			observedText(savings.ObservedConsumedUnit, "Unit of usage", unit))
		name := instanceType
		if name == "" {
			name = res
		}
		detail = savings.RateDetail(name, rate, t.currency(), unit)
	}
	if instanceType != "" {
		observed = append(observed, observedText(savings.ObservedInstanceType, "Instance type", instanceType))
	}
	e, ok, err := estimate(r.ID(), t, observed, l.minSavings, detail)
	if err != nil || !ok {
		return draft{}, false, err
	}
	dr, rf, err := utilizationDraft(ctx, rc, t, u, l.cpuP95)
	if err != nil {
		return draft{}, false, err
	}
	if instanceType == "" {
		dr.lower = append(dr.lower, fmt.Sprintf("The inventory has no instance type of %s.", res))
		dr.missingData = append(dr.missingData, "The instance type of "+res)
	} else {
		dr.evidence = append(dr.evidence, domain.EvidenceItem{
			ID: fmt.Sprintf("E%d", len(dr.evidence)+1), Label: "Instance type", Value: textValue(instanceType), QueryRef: rf.inventory(t.resource()),
		})
	}
	dr.title = fmt.Sprintf("Instance %s may be oversized", res)
	dr.why = fmt.Sprintf("An instance of half the size keeps the CPU p95 at %s or less. The instance %s costs about %s a month.",
		pctText(u.cpu.p95.Mul(domain.DecimalOf(2))), res, moneyText(t.money(t.baseline)))
	dr.strength = fmt.Sprintf("The CPU p95 of %s and the maximum of %s are at or below the limits of %s %% and %s %%.",
		pctText(u.cpu.p95), pctText(u.cpu.max), l.cpuP95, l.cpuMax)
	dr.riskReason = "A smaller size has less CPU and memory. A peak can then slow the service."
	dr.withSavings(e)
	return dr, true, rf.err
}

// currentRate returns the cost ÷ the consumed quantity of the resource in the
// window, and its unit. The unit is empty when the resource has no quantity in one unit.
func currentRate(ctx context.Context, rc detection.RuleContext, t target) (domain.Decimal, string, error) {
	groups, err := fetchGroups(ctx, rc, optimizeDims, costFilters(false), true)
	if err != nil {
		return zero, "", err
	}
	var found *group
	for i, g := range groups {
		if g.series.Currency != t.series.Currency || g.series.CostKind != t.series.CostKind || !sameValues(g, t.group) {
			continue
		}
		if found != nil {
			return zero, "", nil
		}
		found = &groups[i]
	}
	if found == nil {
		return zero, "", nil
	}
	i, j := found.days.index(t.window.From), found.days.index(t.window.To)
	quantity, cost := sum(found.days.quantity, i, j), sum(found.days.cost, i, j)
	if quantity.Sign() <= 0 {
		return zero, "", nil
	}
	return cost.Quo(quantity), found.series.Unit, nil
}

func sameValues(a, b group) bool {
	for _, d := range optimizeDims {
		if a.value(d) != b.value(d) {
			return false
		}
	}
	return true
}

// dockerConnector is the ID of the Docker connector in the imports of its fetches (section 6).
const dockerConnector = "docker"

// containersPoint lowers the confidence when CPU samples of the window come from the Docker connector. They do not
// include the processes outside the containers (section 5.4.3, point 5).
func containersPoint(ctx context.Context, rc detection.RuleContext, dr *draft, t target) error {
	connectors, err := rc.Analytics.SampleConnectors(ctx, t.resource(), domain.MetricCPU, t.window)
	if err != nil {
		return err
	}
	if slices.Contains(connectors, dockerConnector) {
		dr.lower = append(dr.lower, fmt.Sprintf("The Docker connection counts only the containers on %s.", t.name))
	}
	return nil
}
