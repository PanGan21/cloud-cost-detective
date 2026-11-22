package analytics

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// UnitCostRequest selects the cost for each unit of a driver (section 5.3.2).
type UnitCostRequest struct {
	Scope  domain.Scope  `json:"scope,omitempty" doc:"The records to include. An empty scope includes all active records."`
	Period domain.Period `json:"period"`
	Driver string        `json:"driver" minLength:"1" doc:"inference_requests, inference_tokens, or quantity:<consumed unit>, for example quantity:Hours."`
}

// UnitCostGroup is the unit cost of one currency.
type UnitCostGroup struct {
	Currency domain.Currency `json:"currency"`
	Cost     domain.Money    `json:"cost" doc:"The usage cost of the days used."`
	// DriverTotal is the sum of the driver on the days used.
	DriverTotal domain.Decimal `json:"driver_total"`
	UnitCost    domain.Money   `json:"unit_cost" doc:"The cost for each scale unit of the driver."`
	Scale       string         `json:"scale" doc:"The scale of the unit cost as text, for example \"per 1,000 requests\"."`
	DaysUsed    int            `json:"days_used" minimum:"1" doc:"The days with cost and driver values. Only these days count."`
}

// UnitCostResponse is the unit cost of each currency, or the reason why it is not available.
type UnitCostResponse struct {
	QueryRef domain.QueryRef `json:"query_ref"`
	Period   PeriodStatus    `json:"period"`
	Groups   []UnitCostGroup `json:"groups"`
	// NotAvailable says why no currency has a unit cost. Empty when Groups has rows.
	NotAvailable string `json:"not_available,omitempty" doc:"Why no day has cost and driver values. Absent when groups has rows."`
}

// unitDriver is a parsed driver: a metric name or a consumed unit, with the scale.
type unitDriver struct {
	metric, unit string
	scale        int64
	text         string
}

func parseDriver(s string) (unitDriver, error) {
	switch s {
	case domain.MetricInferenceReqs:
		return unitDriver{metric: s, scale: 1000, text: "per 1,000 requests"}, nil
	case domain.MetricInferenceToks:
		return unitDriver{metric: s, scale: 1_000_000, text: "per 1 million tokens"}, nil
	}
	if unit, ok := strings.CutPrefix(s, "quantity:"); ok && strings.TrimSpace(unit) != "" {
		return unitDriver{unit: unit, scale: 1, text: "per 1 " + unit}, nil
	}
	return unitDriver{}, domain.Errorf(domain.KindInvalid, "Use inference_requests, inference_tokens, or quantity:<unit>, for example quantity:Hours.",
		"The driver is not valid.")
}

// dayAmount is the cost and the driver of one currency on one day.
type dayAmount struct{ cost, driver domain.Decimal }

// UnitCost returns the cost for each unit of a driver in each currency. For
// a metric, the cost is the usage cost of the linked billing resources in the
// scope, and the driver is the sum of the samples of their aliases on the same
// days. Only days with cost and driver values count.
func (e *Engine) UnitCost(ctx context.Context, req UnitCostRequest) (UnitCostResponse, error) {
	if err := validateScope(req.Scope); err != nil {
		return UnitCostResponse{}, err
	}
	d, err := parseDriver(req.Driver)
	if err != nil {
		return UnitCostResponse{}, err
	}
	out := UnitCostResponse{Groups: []UnitCostGroup{}}
	if out.QueryRef, err = domain.NewQueryRef(domain.QueryUnitCost, req); err != nil {
		return UnitCostResponse{}, err
	}
	src, err := e.source(ctx, domain.TagValuesAsCharged, req.Scope)
	if err != nil {
		return UnitCostResponse{}, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return UnitCostResponse{}, err
	}
	if out.Period, err = e.periodStatus(ctx, src, req.Scope, req.Period, tl); err != nil {
		return UnitCostResponse{}, err
	}
	var days map[domain.Currency]map[domain.Date]dayAmount
	if d.metric != "" {
		days, err = e.metricDays(ctx, req, d)
	} else {
		days, err = e.quantityDays(ctx, req, d)
	}
	if err != nil {
		return UnitCostResponse{}, err
	}
	for _, c := range slices.Sorted(maps.Keys(days)) {
		g := UnitCostGroup{Currency: c, Cost: domain.Money{Amount: domain.DecimalOf(0), Currency: c}, DriverTotal: domain.DecimalOf(0), Scale: d.text}
		for _, a := range days[c] {
			if a.cost.Sign() <= 0 || a.driver.Sign() <= 0 {
				continue
			}
			g.Cost.Amount, g.DriverTotal, g.DaysUsed = g.Cost.Amount.Add(a.cost), g.DriverTotal.Add(a.driver), g.DaysUsed+1
		}
		if g.DaysUsed == 0 {
			continue
		}
		g.UnitCost = domain.Money{Amount: g.Cost.Amount.Mul(domain.DecimalOf(d.scale)).Quo(g.DriverTotal).Round(10), Currency: c}
		out.Groups = append(out.Groups, g)
	}
	if len(out.Groups) == 0 {
		out.NotAvailable = fmt.Sprintf("No day of the period has cost and %s.", driverWords(d))
	}
	return out, nil
}

func driverWords(d unitDriver) string {
	if d.metric != "" {
		return d.metric + " samples of a linked resource"
	}
	return "a usage quantity in " + d.unit
}

// quantityDays returns the daily usage cost and consumed quantity of the rows with the unit.
func (e *Engine) quantityDays(ctx context.Context, req UnitCostRequest, d unitDriver) (map[domain.Currency]map[domain.Date]dayAmount, error) {
	src, err := e.source(ctx, domain.TagValuesAsCharged, req.Scope)
	if err != nil {
		return nil, err
	}
	var w where
	w.scope(src, req.Scope)
	w.period(req.Period)
	w.add("charge_category = 'usage' AND consumed_unit = ?", d.unit)
	rows, err := e.db.QueryContext(ctx, "SELECT currency, charge_date, "+sumSQL(domain.MeasureEffective, "")+
		", CAST(COALESCE(SUM(consumed_quantity), 0) AS VARCHAR) FROM "+src.from+w.sql()+" GROUP BY ALL", w.args...)
	if err != nil {
		return nil, fmt.Errorf("read the unit cost: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[domain.Currency]map[domain.Date]dayAmount{}
	for rows.Next() {
		var currency, cost, quantity string
		var date time.Time
		if err := rows.Scan(&currency, &date, &cost, &quantity); err != nil {
			return nil, fmt.Errorf("read the unit cost: %w", err)
		}
		c, err1 := domain.ParseDecimal(cost)
		q, err2 := domain.ParseDecimal(quantity)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("read the unit cost: %v %v", err1, err2)
		}
		cur := domain.Currency(currency)
		if out[cur] == nil {
			out[cur] = map[domain.Date]dayAmount{}
		}
		out[cur][domain.DateOf(date)] = dayAmount{cost: c, driver: q}
	}
	return out, rows.Err()
}

// metricDays returns the daily usage cost of each linked resource of the scope
// and the sum of its samples on the same day.
func (e *Engine) metricDays(ctx context.Context, req UnitCostRequest, d unitDriver) (map[domain.Currency]map[domain.Date]dayAmount, error) {
	resources, err := e.MetricResources(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range resources {
		if slices.Contains(r.Metrics, d.metric) {
			ids = append(ids, r.ResourceID)
		}
	}
	out := map[domain.Currency]map[domain.Date]dayAmount{}
	if len(ids) == 0 {
		return out, nil
	}
	scope := req.Scope
	scope.Filters = append(slices.Clone(scope.Filters), domain.Filter{Dimension: domain.DimensionChargeCategory, Values: []string{string(domain.ChargeCategoryUsage)}})
	if i := slices.IndexFunc(scope.Filters, func(f domain.Filter) bool { return f.Dimension == domain.DimensionResource }); i < 0 {
		scope.Filters = append(scope.Filters, domain.Filter{Dimension: domain.DimensionResource, Values: ids})
	}
	series, err := e.Series(ctx, SeriesRequest{Scope: scope, Period: req.Period, Dimensions: []domain.Dimension{domain.DimensionResource}})
	if err != nil {
		return nil, err
	}
	// One resource can have more than one series, for example 2 cost kinds, so the cost of a day adds up first.
	// The samples of the day then count one time for each currency.
	type day struct {
		currency domain.Currency
		resource string
		date     domain.Date
	}
	costs := map[day]domain.Decimal{}
	for _, s := range series {
		if !slices.Contains(ids, s.Values[0]) {
			continue
		}
		for _, d := range s.Days {
			k := day{s.Currency, s.Values[0], d.Date}
			costs[k] = costs[k].Add(d.Cost)
		}
	}
	samples := map[string]map[domain.Date]domain.Decimal{}
	for k, cost := range costs {
		if samples[k.resource] == nil {
			hours, err := e.MetricHours(ctx, k.resource, d.metric, req.Period)
			if err != nil {
				return nil, err
			}
			samples[k.resource] = map[domain.Date]domain.Decimal{}
			for _, md := range MetricDays(hours) {
				samples[k.resource][md.Day] = md.Sum
			}
		}
		v, ok := samples[k.resource][k.date]
		if !ok || cost.Sign() <= 0 {
			continue
		}
		if out[k.currency] == nil {
			out[k.currency] = map[domain.Date]dayAmount{}
		}
		a := out[k.currency][k.date]
		a.cost = a.cost.Add(cost)
		a.driver = a.driver.Add(v)
		out[k.currency][k.date] = a
	}
	return out, nil
}
