package ai

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// unitCostAnswer is the fixed answer to a unit cost question with no samples of the driver (section 5.8.1).
const unitCostAnswer = "Unit cost needs a metrics file with inference_requests or inference_tokens."

// metricsTools are the unit-cost and metric tools of milestone M5 (section 5.8.2).
var metricsTools = []tool{
	{
		name: "get_unit_cost", description: "The cost for each unit of a driver in each currency in a period: the cost, the driver total, the unit cost with its scale, and the days used. Only days with cost and driver values count.",
		params: map[string]any{
			"period": periodSchema,
			"driver": map[string]any{"type": "string", "description": "inference_requests, inference_tokens, or quantity:<consumed unit>, for example quantity:Hours."},
			"scope":  scopeSchema,
		},
		required: []string{"period", "driver"},
		sends:    "The cost for each request, token, or unit of usage, for each currency",
		label:    "Cost for each unit", run: runUnitCost,
	},
	{
		name: "get_metric_summary", description: "The average, p50, p95, maximum, sample count, and percent of hours with samples of one metric of one resource in a period.",
		params: map[string]any{
			"resource": map[string]any{"type": "string", "description": "A resource from the evidence, for example resource-3."},
			"metric":   map[string]any{"type": "string", "description": "cpu_utilization_pct, memory_utilization_pct, gpu_utilization_pct, storage_used_bytes, log_ingested_bytes, inference_requests, or inference_tokens."},
			"period":   periodSchema,
		},
		required: []string{"resource", "metric", "period"},
		sends:    "The average, percentiles, and maximum of one usage metric of one resource",
		label:    "Usage metrics of a resource", run: runMetricSummary,
	},
}

func runUnitCost(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a struct {
		Period domain.Period `json:"period"`
		Driver string        `json:"driver"`
		Scope  []filterArg   `json:"scope"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if err := checkPeriod("period", a.Period); err != nil {
		return nil, err
	}
	scope, err := env.scope(a.Scope)
	if err != nil {
		return nil, err
	}
	resp, err := env.engine.UnitCost(ctx, analytics.UnitCostRequest{Scope: scope, Period: a.Period, Driver: strings.TrimSpace(a.Driver)})
	if err != nil {
		return nil, asToolError(err)
	}
	refScope, err := env.unitCostScope(ctx, scope, strings.TrimSpace(a.Driver))
	if err != nil {
		return nil, err
	}
	var r rows
	for _, g := range resp.Groups {
		if !r.room() {
			continue
		}
		unit := fmtMoney(g.UnitCost) + " " + g.Scale
		id := env.ev.add("Cost "+g.Scale+", "+days(a.Period)+", in "+string(g.Currency), unit,
			queryRef(domain.QueryUnitCost, analytics.UnitCostRequest{Scope: inCurrency(refScope, g.Currency), Period: a.Period, Driver: a.Driver}))
		r.add(map[string]any{
			"id": id, "currency": g.Currency, "cost": fmtMoney(g.Cost), "driver_total": g.DriverTotal.Round(1).String(),
			"unit_cost": fmtMoney(g.UnitCost), "scale": g.Scale, "days_used": g.DaysUsed,
		})
	}
	out := map[string]any{"period": periodOut(resp.Period), "driver": a.Driver}
	if resp.NotAvailable != "" {
		out["not_available"] = resp.NotAvailable
	}
	r.into(out, "rows")
	return out, nil
}

// unitCostScope is the scope of the evidence of a unit cost. It selects the records that the unit cost reads: the usage
// records, and for a metric driver only those of the resources with samples of the metric. Thus the evidence link opens
// these records and not all records of the scope (section 13.5.7).
func (env *toolEnv) unitCostScope(ctx context.Context, scope domain.Scope, driver string) (domain.Scope, error) {
	out := withFilter(scope, domain.Filter{Dimension: domain.DimensionChargeCategory, Values: []string{string(domain.ChargeCategoryUsage)}})
	metric := driver == domain.MetricInferenceReqs || driver == domain.MetricInferenceToks
	if !metric || slices.ContainsFunc(scope.Filters, func(f domain.Filter) bool { return f.Dimension == domain.DimensionResource }) {
		return out, nil
	}
	resources, err := env.engine.MetricResources(ctx)
	if err != nil {
		return domain.Scope{}, err
	}
	var ids []string
	for _, r := range resources {
		if slices.Contains(r.Metrics, driver) {
			ids = append(ids, r.ResourceID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	return withFilter(out, domain.Filter{Dimension: domain.DimensionResource, Values: ids}), nil
}

func inCurrency(s domain.Scope, c domain.Currency) domain.Scope {
	s.Currencies = []domain.Currency{c}
	return s
}

func runMetricSummary(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a struct {
		Resource string        `json:"resource"`
		Metric   string        `json:"metric"`
		Period   domain.Period `json:"period"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if err := checkPeriod("period", a.Period); err != nil {
		return nil, err
	}
	if _, ok := domain.MetricOf(a.Metric); !ok {
		return nil, toolError{"The argument metric must be a metric name of the tool, for example cpu_utilization_pct."}
	}
	if strings.TrimSpace(a.Resource) == "" {
		return nil, toolError{"The argument resource is required."}
	}
	resource, err := env.filterValue(domain.DimensionResource, strings.TrimSpace(a.Resource))
	if err != nil {
		return nil, err
	}
	s, err := env.engine.MetricSummary(ctx, analytics.MetricSummaryRequest{Resource: resource, Metric: a.Metric, Period: a.Period})
	if err != nil {
		return nil, asToolError(err)
	}
	coverage := "0.0 %"
	if s.Hours > 0 {
		coverage = domain.DecimalOf(100*s.HoursWithSamples).Quo(domain.DecimalOf(s.Hours)).Round(1).String() + " %"
	}
	out := map[string]any{
		"metric": a.Metric, "period": periodArg(a.Period),
		"samples": s.Samples, "hours_with_samples": coverage,
	}
	if s.Samples == 0 {
		return out, nil
	}
	parts := []string{}
	for _, v := range []struct {
		name  string
		value *float64
	}{{"average", s.Average}, {"p50", s.P50}, {"p95", s.P95}, {"max", s.Max}} {
		if v.value == nil {
			continue
		}
		d, err := analytics.FloatDecimal(*v.value)
		if err != nil {
			return nil, toolError{"The samples of this resource have a value that is not a finite number."}
		}
		text := metricText(d, s.Unit)
		out[v.name] = text
		parts = append(parts, v.name+" "+text)
	}
	parts = append(parts, strconv.FormatInt(s.Samples, 10)+" samples", coverage+" of hours with samples")
	label := a.Metric + " of " + resource + ", " + days(a.Period)
	out["id"] = env.ev.add(label, strings.Join(parts, ", "), queryRef(domain.QueryMetricSamples,
		analytics.MetricSamplesRequest{Resource: resource, Metric: a.Metric, Period: a.Period, Limit: 100}))
	return out, nil
}

// metricText shows a metric value with its unit: percent with 1 decimal place, bytes in GB or TB (section 10.3).
func metricText(v domain.Decimal, unit string) string {
	switch unit {
	case domain.UnitPercent:
		// The same rule as the UI: at most 4 decimal places and no zeros at the end.
		return savings.Plain(v.Round(4)) + " %"
	case domain.UnitBytes:
		return savings.BytesText(v)
	}
	return v.Round(1).String() + " " + unit
}

// savingsOut adds the savings range, the price source, and the measured value of an optimization finding to a row of list_findings.
func savingsOut(row map[string]any, sv *storage.Savings) {
	if sv == nil {
		return
	}
	row["savings"] = rangeOut(sv.Estimate)
	row["price_source"] = sv.Estimate.PriceSource
	if m := sv.Measured; m != nil {
		row["measured"] = measuredOut(m, sv.Estimate.Baseline.Currency)
	}
}

// rangeOut is a savings range, for example "90.00 to 150.00 USD a month, expected 150.00 USD", or the text of no estimate.
func rangeOut(e savings.Estimate) string {
	if !e.Estimated() {
		return savings.NotEstimatedText
	}
	c := e.Baseline.Currency
	m := func(d *domain.Decimal) domain.Money { return domain.Money{Amount: *d, Currency: c} }
	return m(e.Low).Rounded().String() + " to " + fmtMoney(m(e.High)) + " a month, expected " + fmtMoney(m(e.Expected))
}

func measuredOut(m *savings.Measurement, c domain.Currency) string {
	switch m.Status {
	case savings.MeasuredWaiting:
		return "waiting: needs complete data up to " + m.NeedsDataTo().String()
	case savings.MeasuredNotMeasurable:
		return "not measurable: " + m.Reason
	}
	text := fmtMoney(domain.Money{Amount: *m.Value, Currency: c}) + " a month, measured, confidence " + string(m.Confidence) + "."
	if len(m.Caveats) > 0 {
		text += " " + strings.Join(m.Caveats, " ")
	}
	return text
}

// savingsEvidence adds the savings range, the formula, the assumptions, and the measured savings of an optimization finding as E-IDs.
func (env *toolEnv) savingsEvidence(title string, sv *storage.Savings) map[string]any {
	e := sv.Estimate
	formula := formulaText(e.Formula)
	out := map[string]any{
		"range":        map[string]any{"id": env.ev.add(title+": Savings range", rangeOut(e), nil), "value": rangeOut(e)},
		"formula":      map[string]any{"id": env.ev.add(title+": Savings formula", formula, nil), "value": formula},
		"price_source": e.PriceSource,
	}
	assumptions := []map[string]any{}
	for _, a := range savings.Shown(e.Assumptions) {
		value := savings.ValueText(a)
		id := env.ev.add(title+": "+a.Text, value, nil)
		assumptions = append(assumptions, map[string]any{"id": id, "text": a.Text, "value": value, "source": a.Source})
	}
	out["assumptions"] = assumptions
	if m := sv.Measured; m != nil {
		text := measuredOut(m, e.Baseline.Currency)
		out["measured"] = map[string]any{"id": env.ev.add(title+": Measured savings", text, nil), "value": text}
	}
	return out
}

// formulaText puts the lines of a savings formula on one line. Redaction deletes line breaks, so without a
// separator the words of two lines run together.
func formulaText(formula string) string {
	var lines []string
	for _, l := range strings.Split(formula, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "; ")
}

// hasDriver reports whether the workspace has samples of the driver metric of a unit cost question.
func (s *Service) hasDriver(ctx context.Context, metric string) (bool, error) {
	n, err := s.engine.Needs(ctx)
	if err != nil {
		return false, err
	}
	return slices.Contains(n.Metrics, metric), nil
}
