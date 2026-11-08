package rules

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// gpuUtilization finds GPU resources that are idle for many hours (section 5.4.3).
type gpuUtilization struct{}

func (gpuUtilization) ID() string            { return savings.RuleGPUUtilization }
func (gpuUtilization) Version() string       { return "1.0" }
func (gpuUtilization) Kind() domain.RuleKind { return domain.RuleContinuous }
func (gpuUtilization) Name() string          { return "Idle GPUs" }
func (gpuUtilization) Description() string {
	return "GPU resources that are idle for many hours, for example at night."
}
func (gpuUtilization) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedResourceID, domain.NeedMetricGPU, domain.NeedIdentityLinks}
}
func (gpuUtilization) DefaultParams() []detection.Param {
	return []detection.Param{
		param("idle_gpu_limit", "Idle GPU limit", "An hour is idle when the average GPU utilization of the hour is below this value.",
			domain.ParamPercent, "10", "1", "100"),
		param("min_idle_share", "Minimum idle share", "The idle hours must be at least this part of the hours with samples.",
			domain.ParamPercent, "30", "1", "100"),
		minDaysParam(),
		minSavingsParam(),
	}
}

// idleHours is the idle hours of a GPU resource in its window.
type idleHours struct {
	idle, total int
	// byHour counts the idle hours and the hours with samples for each hour of the day in the time zone of the resource.
	idleByHour, totalByHour [24]int
}

func (h idleHours) share() domain.Decimal {
	return domain.DecimalOf(int64(h.idle)).Mul(hundred).Quo(domain.DecimalOf(int64(h.total)))
}

func countIdle(hours []analytics.MetricHour, limit domain.Decimal) idleHours {
	var out idleHours
	for _, h := range hours {
		out.total++
		out.totalByHour[h.HourOfDay]++
		if h.Average().CmpTo(limit) < 0 {
			out.idle++
			out.idleByHour[h.HourOfDay]++
		}
	}
	return out
}

// profile names the hours of the day that are idle on most days, for example "20:00 to 08:00".
func (h idleHours) profile() string {
	var mostly [24]bool
	for i := range mostly {
		mostly[i] = h.totalByHour[i] > 0 && 2*h.idleByHour[i] > h.totalByHour[i]
	}
	var ranges []string
	for start := 0; start < 24; start++ {
		// A range starts at an idle hour after a hour that is not idle. Hours wrap at midnight.
		if !mostly[start] || mostly[(start+23)%24] {
			continue
		}
		end := start
		for mostly[(end+1)%24] && (end+1)%24 != start {
			end = (end + 1) % 24
		}
		ranges = append(ranges, fmt.Sprintf("%02d:00 to %02d:00", start, (end+1)%24))
	}
	switch {
	case len(ranges) == 0 && mostly[0]:
		return "All hours"
	case len(ranges) == 0:
		return "No hour is idle on most days"
	}
	return strings.Join(ranges, ", ")
}

func (r gpuUtilization) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	limit, err1 := decimal(rc.Params, "idle_gpu_limit")
	minShare, err2 := decimal(rc.Params, "min_idle_share")
	minDays, err3 := whole(rc.Params, "min_sample_days")
	minSavings, err4 := decimal(rc.Params, "min_savings")
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return detection.Result{}, err
	}
	resources, err := metricResources(ctx, rc, []string{domain.MetricGPU}, "")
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
	cov := coverage{need: domain.NeedMetricGPU}
	res := detection.Result{Status: domain.RuleEvaluated}
	err = cov.sampledTargets(ctx, rc, resources, costs, domain.MetricGPU, minDays, func(mr analytics.MetricResource, t target, s analytics.MetricSummary) error {
		hours, err := rc.Analytics.MetricHours(ctx, mr.ResourceID, domain.MetricGPU, t.window)
		if err != nil {
			return err
		}
		idle := countIdle(hours, limit)
		if idle.total == 0 || idle.share().CmpTo(minShare) < 0 {
			return nil
		}
		if t, err = named(ctx, rc, t); err != nil {
			return err
		}
		dr, ok, err := r.draft(ctx, rc, t, s, idle, limit, minShare, minSavings)
		if err != nil || !ok {
			return err
		}
		return addFinding(ctx, rc, r.ID(), &res, dr)
	})
	if err != nil {
		return detection.Result{}, err
	}
	unlinked, err := rc.Analytics.UnlinkedMetricAliases(ctx, []string{domain.MetricGPU})
	if err != nil {
		return detection.Result{}, err
	}
	if err := cov.useNames(ctx, rc); err != nil {
		return detection.Result{}, err
	}
	return cov.result(res, minDays, cov.notes(minDays, unlinked, "GPU samples")), nil
}

func (r gpuUtilization) draft(ctx context.Context, rc detection.RuleContext, t target, s analytics.MetricSummary, idle idleHours,
	limit, minShare, minSavings domain.Decimal) (draft, bool, error) {
	res := t.name
	share := idle.share()
	st, err := statOf(s, t.resource())
	if err != nil {
		return draft{}, false, err
	}
	observed := []savings.Assumption{
		observedValue(savings.ObservedIdleShare, "Share of idle hours", savings.UnitPercent, share),
		observedValue("gpu_p95", "GPU p95", savings.UnitPercent, st.p95),
		observedValue("gpu_max", "GPU maximum", savings.UnitPercent, st.max),
	}
	e, ok, err := estimate(r.ID(), t, observed, minSavings, "")
	if err != nil || !ok {
		return draft{}, false, err
	}
	loc, err := rc.Analytics.ResourceLocation(ctx, t.resource())
	if err != nil {
		return draft{}, false, err
	}
	rf := &refs{}
	shareText := share.Round(0).String() + " %"
	dr := draft{
		group: t.group, riskPeriod: t.window, baseRisk: domain.RiskMedium,
		title: fmt.Sprintf("GPU %s is idle in %s of its hours", res, shareText),
		why: fmt.Sprintf("A GPU costs the same when it is idle. The GPU %s costs about %s a month, and it is idle in %d of %d hours with samples.",
			res, moneyText(t.money(t.baseline)), idle.idle, idle.total),
		riskReason: "Jobs at night or at weekends can need the GPU. Check the schedule of the jobs first.",
		strength:   fmt.Sprintf("The GPU average is below %s %% in %d of %d hours with samples.", limit, idle.idle, idle.total),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("The GPU utilization of %s was below %s %% in %s of its hours %s. The GPU p95 was %s and the maximum %s.",
			res, limit, shareText, fullSpanText(t.window), pctText(st.p95), pctText(st.max)),
		Observed: cleanValue(share, "%"), Difference: ptr(limitDifference(share, minShare)),
		Period: t.window, Method: "Average GPU utilization of each whole UTC hour with samples in the last 30 days.",
		Chart: rf.idleDaily(t.resource(), t.window, limit), ChartLimit: ptr(cleanValue(minShare, "%")),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Idle hours, last 30 days", Value: cleanValue(share, "%"), QueryRef: rf.samples(t.resource(), domain.MetricGPU, t.window)},
		{ID: "E2", Label: "Hours that are idle on most days (" + loc.String() + ")", Value: textValue(idle.profile()),
			QueryRef: rf.samples(t.resource(), domain.MetricGPU, t.window)},
		{ID: "E3", Label: "GPU p95, last 30 days", Value: pctValue(st.p95), QueryRef: rf.samples(t.resource(), domain.MetricGPU, t.window)},
		t.costEvidence(rf, "E4"),
	}
	samplePoints(&dr, t, s)
	tags, err := tagPoint(ctx, rc, &dr, t)
	if err != nil {
		return draft{}, false, err
	}
	dr.evidence = append(dr.evidence, domain.EvidenceItem{ID: "E5", Label: "Tags", Value: tagsValue(tags), QueryRef: rf.records(t.query, t.window)})
	dr.withSavings(e)
	return dr, true, rf.err
}
