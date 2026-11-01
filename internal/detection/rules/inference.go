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

// inferenceUnitCost compares the cost for each request or token of a
// resource with its own history. It uses no benchmark prices (section 5.4.3).
type inferenceUnitCost struct{}

func (inferenceUnitCost) ID() string            { return savings.RuleInferenceUnitCost }
func (inferenceUnitCost) Version() string       { return "1.0" }
func (inferenceUnitCost) Kind() domain.RuleKind { return domain.RuleContinuous }
func (inferenceUnitCost) Name() string          { return "Inference unit cost" }
func (inferenceUnitCost) Description() string {
	return "AI inference whose cost for each request or token rose against the 30 days before."
}
func (inferenceUnitCost) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedResourceID, domain.NeedMetricInference, domain.NeedIdentityLinks}
}
func (inferenceUnitCost) DefaultParams() []detection.Param {
	return []detection.Param{
		param("min_rise", "Minimum rise", "The cost for each request or token must rise by at least this part.",
			domain.ParamPercent, "20", "1", "1000"),
		minDaysParam(),
		minSavingsParam(),
	}
}

// driver is the metric that a unit cost divides by, with its fixed scale (section 5.3.2).
type driver struct {
	metric string
	scale  int64
	// per is the text of the scale, for example "1,000 requests". word names the unit in plain words.
	per, word string
}

var (
	requestsDriver = driver{metric: domain.MetricInferenceReqs, scale: 1000, per: "1,000 requests", word: "requests"}
	tokensDriver   = driver{metric: domain.MetricInferenceToks, scale: 1_000_000, per: "1 million tokens", word: "tokens"}
)

// fullDays is the number of days with cost and samples that keeps the confidence high.
const fullDays = 28

// unitWindow is the cost and the volume of the days with cost and samples of one window.
type unitWindow struct {
	period       domain.Period
	cost, volume domain.Decimal
	days         int
}

// rate returns the cost for each scale unit, for example for each 1,000 requests.
func (w unitWindow) rate(d driver) domain.Decimal {
	return w.cost.Mul(domain.DecimalOf(d.scale)).Quo(w.volume)
}

func (r inferenceUnitCost) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	minRise, err1 := decimal(rc.Params, "min_rise")
	minDays, err2 := whole(rc.Params, "min_sample_days")
	minSavings, err3 := decimal(rc.Params, "min_savings")
	if err := errors.Join(err1, err2, err3); err != nil {
		return detection.Result{}, err
	}
	metrics := []string{domain.MetricInferenceReqs, domain.MetricInferenceToks}
	resources, err := metricResources(ctx, rc, metrics, "")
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
	cov := coverage{need: domain.NeedMetricInference}
	res := detection.Result{Status: domain.RuleEvaluated}
	for _, mr := range resources {
		d := requestsDriver
		if slices.Contains(mr.Metrics, domain.MetricInferenceToks) {
			d = tokensDriver
		}
		cov.examineResource(mr.ResourceID)
		for _, t := range costs[mr.ResourceID] {
			if t.cost.Sign() <= 0 {
				cov.examine(t)
				continue
			}
			now, before, err := unitWindows(ctx, rc, t, d)
			if err != nil {
				return detection.Result{}, err
			}
			if now.days < minDays || before.days < minDays {
				cov.omit(t)
				cov.short = appendNew(cov.short, t.resource())
				cov.maxDays = max(cov.maxDays, min(now.days, before.days))
				continue
			}
			u1, u0 := now.rate(d), before.rate(d)
			if u1.CmpTo(u0.Mul(domain.DecimalOf(1).Add(minRise.Quo(hundred)))) < 0 {
				continue
			}
			t, err := named(ctx, rc, t)
			if err != nil {
				return detection.Result{}, err
			}
			dr, ok, err := r.draft(t, d, now, before, minSavings)
			if err != nil {
				return detection.Result{}, err
			}
			if !ok {
				continue
			}
			if err := addFinding(ctx, rc, r.ID(), &res, dr); err != nil {
				return detection.Result{}, err
			}
		}
	}
	unlinked, err := rc.Analytics.UnlinkedMetricAliases(ctx, metrics)
	if err != nil {
		return detection.Result{}, err
	}
	if err := cov.useNames(ctx, rc); err != nil {
		return detection.Result{}, err
	}
	short := cov.short
	cov.short = nil
	notes := cov.notes(minDays, unlinked, "request or token samples")
	if len(short) > 0 {
		notes = append([]string{fmt.Sprintf("%s %s fewer than %d days with cost and samples in one of the two windows: %s.",
			plural(len(short), "resource"), hasHave(len(short)), minDays, nameList(short))}, notes...)
	}
	return cov.result(res, minDays, notes), nil
}

// unitWindows returns the current window, the 30 days that end at the
// reference date, and the earlier window, the 30 days before it. Each uses only the days with cost and samples.
func unitWindows(ctx context.Context, rc detection.RuleContext, t target, d driver) (unitWindow, unitWindow, error) {
	now := unitWindow{period: t.window, cost: zero, volume: zero}
	before := unitWindow{period: domain.Period{From: t.window.From.AddDays(-windowDays), To: t.window.From.AddDays(-1)}, cost: zero, volume: zero}
	hours, err := rc.Analytics.MetricHours(ctx, t.resource(), d.metric, domain.Period{From: before.period.From, To: now.period.To})
	if err != nil {
		return now, before, err
	}
	for _, day := range analytics.MetricDays(hours) {
		i := t.group.days.index(day.Day)
		if i < 0 || i >= t.group.days.len() || day.Count == 0 {
			continue
		}
		cost := t.group.days.cost[i]
		if cost.Sign() <= 0 {
			continue
		}
		w := &before
		if now.period.Contains(day.Day) {
			w = &now
		}
		w.cost, w.volume, w.days = w.cost.Add(cost), w.volume.Add(day.Sum), w.days+1
	}
	if now.volume.Sign() <= 0 {
		now.days = 0
	}
	if before.volume.Sign() <= 0 {
		before.days = 0
	}
	return now, before, nil
}

func (r inferenceUnitCost) draft(t target, d driver, now, before unitWindow, minSavings domain.Decimal) (draft, bool, error) {
	res := t.name
	scale := domain.DecimalOf(d.scale)
	u1, u0 := now.rate(d), before.rate(d)
	// V is the monthly volume, in scale units, so that (u1 − u0) × V is money.
	volume := now.volume.Mul(monthDays).Quo(domain.DecimalOf(int64(now.days))).Quo(scale)
	observed := []savings.Assumption{
		observedMoney(savings.ObservedUnitCostNow, "Cost for each "+d.per+", last 30 days", u1, t.currency()),
		observedMoney(savings.ObservedUnitCostThen, "Cost for each "+d.per+", the 30 days before", u0, t.currency()),
		observedValue(savings.ObservedVolume, "Volume each month, in "+d.per, savings.UnitNumber, volume),
	}
	e, ok, err := estimate(r.ID(), t, observed, minSavings, "")
	if err != nil || !ok {
		return draft{}, false, err
	}
	rise := u1.Sub(u0).Quo(u0)
	riseText := rise.Mul(hundred).Round(0).String() + " %"
	unit := string(t.currency()) + " per " + d.per
	rf := &refs{}
	dr := draft{
		group: t.group, riskPeriod: t.window, baseRisk: domain.RiskLow,
		title: fmt.Sprintf("Cost per %s of %s rose %s", d.per, res, riseText),
		why: fmt.Sprintf("Each %s now costs %s more than in the 30 days before. At the current volume, that is about %s each month.",
			d.per, rateValueText(u1.Sub(u0), string(t.currency()), t.currency()), moneyText(t.money(*e.Expected))),
		riskReason: "A change of the model, the prompt, or the endpoint size can change the cost for each request.",
		strength:   fmt.Sprintf("The cost for each %s rose from %s to %s.", d.per, rateValueText(u0, unit, t.currency()), rateValueText(u1, unit, t.currency())),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("The cost for each %s of %s rose %s, from %s to %s. %s",
			d.per, res, riseText, rateValueText(u0, unit, t.currency()), rateValueText(u1, unit, t.currency()), daysText(before.days, now.days)),
		Observed: cleanValue(u1, unit), Baseline: ptr(cleanValue(u0, unit)), Difference: ptr(cleanValue(u1.Sub(u0), unit)),
		ChangeRatio: ratio(u0, u1), Period: now.period, BaselinePeriod: &before.period,
		Method: "Cost of the days with cost and samples ÷ the sum of their samples, against the 30 days before.",
		Chart:  rf.daily(t.resource(), d.metric, domain.Period{From: before.period.From, To: now.period.To}),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Cost for each " + d.per, Value: cleanValue(u1, unit), Previous: ptr(cleanValue(u0, unit)),
			QueryRef: rf.make(domain.QueryUnitCost, analytics.UnitCostRequest{Scope: t.query, Period: now.period, Driver: d.metric})},
		{ID: "E2", Label: sentence(d.word) + ", last 30 days", Value: cleanValue(now.volume, d.word),
			QueryRef: rf.samples(t.resource(), d.metric, now.period)},
		t.costEvidence(rf, "E3"),
	}
	for _, w := range []unitWindow{before, now} {
		if w.days < fullDays {
			dr.lower = append(dr.lower, fmt.Sprintf("The window from %s to %s has cost and samples on only %d days.",
				dayText(w.period.From), dayText(w.period.To), w.days))
		}
	}
	dr.withSavings(e)
	return dr, true, rf.err
}

func rateValueText(v domain.Decimal, unit string, c domain.Currency) string {
	return v.Round(c.MinorUnits()+2).String() + " " + unit
}

// k8sRequests finds Kubernetes requests much higher than usage. It starts in
// milestone M6 with the Kubernetes and OpenCost connectors, so its data is
// never available and the runner never calls Evaluate.
type k8sRequests struct{}

func (k8sRequests) ID() string            { return "optimize.k8s_requests" }
func (k8sRequests) Version() string       { return "1.0" }
func (k8sRequests) Kind() domain.RuleKind { return domain.RuleContinuous }
func (k8sRequests) Name() string          { return "Kubernetes requests" }
func (k8sRequests) Description() string {
	return "Kubernetes requests much higher than usage. It comes with the Kubernetes connector."
}
func (k8sRequests) Requires() []domain.DataNeed      { return []domain.DataNeed{domain.NeedKubernetes} }
func (k8sRequests) DefaultParams() []detection.Param { return nil }

func (r k8sRequests) Evaluate(context.Context, detection.RuleContext) (detection.Result, error) {
	return detection.MissingData(r, r.Requires()), nil
}

// daysText says on how many days each window has cost and samples.
func daysText(before, now int) string {
	if before == now {
		return fmt.Sprintf("Both windows have cost and samples on %s.", plural(now, "day"))
	}
	return fmt.Sprintf("The last 30 days have cost and samples on %s, and the 30 days before on %s.", plural(now, "day"), plural(before, "day"))
}
