package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Package savings and analytics define these types.
type (
	Assumption          = savings.Assumption
	UnitCostRequest     = analytics.UnitCostRequest
	UnitCostResponse    = analytics.UnitCostResponse
	MetricDailyRequest  = analytics.MetricDailyRequest
	MetricDailyResponse = analytics.MetricDailyResponse
)

// Savings is the savings estimate of an optimization finding (section 5.5).
type Savings struct {
	BaselineCost      domain.Money        `json:"baseline_cost" doc:"The current monthly cost of the resource."`
	Low               *domain.Money       `json:"low,omitempty" doc:"The low end of the monthly cost that the change may avoid. Absent when the price source is none."`
	Expected          *domain.Money       `json:"expected,omitempty" doc:"The expected monthly savings. The impact of the finding. Absent when the price source is none."`
	High              *domain.Money       `json:"high,omitempty" doc:"The high end of the range. Absent when the price source is none."`
	Formula           string              `json:"formula" doc:"The formula with each input value and the reason for each fixed factor, one line for each step. \"Savings not estimated: no price data\" when the price source is none."`
	Assumptions       []Assumption        `json:"assumptions" doc:"The assumptions that the user can change, then the observed values."`
	PriceSource       savings.PriceSource `json:"price_source"`
	PriceSourceDetail string              `json:"price_source_detail,omitempty" doc:"The SKU or the type and its rate, for example \"vm-standard-2 at 0.1150 USD per hour\"."`
	Status            savings.Status      `json:"status" doc:"measured when the measured savings of a resolved finding exist."`
	Measured          *MeasuredSavings    `json:"measured,omitempty" doc:"Absent until the user resolves the finding."`
	TypeSuggestions   []string            `json:"type_suggestions,omitempty" doc:"The types that the assumption smaller_type suggests: the SKUs of the bill in the services of the resource with its consumed unit, and the types of your prices with that unit. The current type is not one of them. Only for optimize.oversized."`
}

// MeasuredSavings is the change of cost after a resolve (section 5.5, measured savings).
type MeasuredSavings struct {
	Status       savings.MeasuredStatus `json:"status"`
	ResolvedOn   domain.Date            `json:"resolved_on" doc:"The resolve date R in the reporting time zone."`
	Before       domain.Period          `json:"before" doc:"R − 30 to R − 1."`
	After        domain.Period          `json:"after" doc:"R + 7 to R + 36."`
	NeedsDataTo  domain.Date            `json:"needs_data_to" doc:"The last day of the after window. The measurement needs complete data up to this day."`
	Value        *domain.Money          `json:"value,omitempty" doc:"The monthly saving: (cost before ÷ 30 − cost after ÷ 30) × 30.44. Only for measured."`
	ValuePerUnit *domain.Money          `json:"value_per_unit,omitempty" doc:"The saving from the change of the rate for each unit. It ignores the change in usage."`
	Unit         string                 `json:"unit,omitempty" doc:"The unit of value_per_unit, in singular lowercase words, for example \"hour\"."`
	Confidence   domain.Confidence      `json:"confidence,omitempty" doc:"high, lowered one level for each caveat. Only for measured."`
	Caveats      []string               `json:"caveats" doc:"For example \"Usage grew 12 % in the same period\"."`
	Reason       string                 `json:"reason,omitempty" doc:"Why the savings are not measurable."`
	MeasuredAt   *time.Time             `json:"measured_at,omitempty"`
}

// SavingsRange is the savings range of a finding in a list.
type SavingsRange struct {
	Low            *domain.Money          `json:"low,omitempty" doc:"Absent when the price source is none."`
	Expected       *domain.Money          `json:"expected,omitempty"`
	High           *domain.Money          `json:"high,omitempty"`
	PriceSource    savings.PriceSource    `json:"price_source"`
	MeasuredStatus savings.MeasuredStatus `json:"measured_status,omitempty" doc:"Absent until the user resolves the finding."`
	MeasuredValue  *domain.Money          `json:"measured_value,omitempty"`
}

// SavingsTotal is the potential savings total of one currency (section 5.5).
type SavingsTotal struct {
	Currency        domain.Currency `json:"currency"`
	Low             domain.Money    `json:"low" doc:"The sum of the low values. Each resource counts one time."`
	High            domain.Money    `json:"high" doc:"The sum of the high values."`
	FindingsCounted int             `json:"findings_counted" minimum:"0" doc:"The open, active findings in the total."`
	NotEstimated    int             `json:"not_estimated" minimum:"0" doc:"The open, active optimization findings with no estimate."`
	Overlap         bool            `json:"overlap" doc:"True when the counted findings include node findings and Kubernetes workload findings. The line then adds \"Node and workload savings can overlap.\""`
}

func moneyPtr(d *domain.Decimal, c domain.Currency) *domain.Money {
	if d == nil {
		return nil
	}
	return &domain.Money{Amount: *d, Currency: c}
}

func savingsOf(sv *storage.Savings) *Savings {
	if sv == nil {
		return nil
	}
	e := sv.Estimate
	c := e.Baseline.Currency
	out := &Savings{
		BaselineCost: e.Baseline, Low: moneyPtr(e.Low, c), Expected: moneyPtr(e.Expected, c), High: moneyPtr(e.High, c),
		Formula: e.Formula, Assumptions: savings.Shown(e.Assumptions), PriceSource: e.PriceSource, PriceSourceDetail: e.PriceDetail, Status: e.Status,
	}
	if out.Assumptions == nil {
		out.Assumptions = []Assumption{}
	}
	if m := sv.Measured; m != nil {
		out.Measured = &MeasuredSavings{
			Status: m.Status, ResolvedOn: m.ResolvedOn, Before: m.Before, After: m.After, NeedsDataTo: m.NeedsDataTo(),
			Value: moneyPtr(m.Value, c), ValuePerUnit: moneyPtr(m.ValuePerUnit, c), Unit: savings.UnitWords(m.Unit, true), Confidence: m.Confidence,
			Caveats: m.Caveats, Reason: m.Reason, MeasuredAt: m.MeasuredAt,
		}
		if out.Measured.Caveats == nil {
			out.Measured.Caveats = []string{}
		}
	}
	return out
}

func rangeOf(sv *storage.Savings) *SavingsRange {
	if sv == nil {
		return nil
	}
	e := sv.Estimate
	c := e.Baseline.Currency
	out := &SavingsRange{Low: moneyPtr(e.Low, c), Expected: moneyPtr(e.Expected, c), High: moneyPtr(e.High, c), PriceSource: e.PriceSource}
	if m := sv.Measured; m != nil {
		out.MeasuredStatus, out.MeasuredValue = m.Status, moneyPtr(m.Value, c)
	}
	return out
}

func totalsOf(list []savings.Total) []SavingsTotal {
	out := make([]SavingsTotal, len(list))
	for i, t := range list {
		out[i] = SavingsTotal{
			Currency: t.Currency, Low: domain.Money{Amount: t.Low, Currency: t.Currency}, High: domain.Money{Amount: t.High, Currency: t.Currency},
			FindingsCounted: t.Counted, NotEstimated: t.NotEstimated, Overlap: t.Overlap,
		}
	}
	return out
}

// FindingTypeFilter selects the findings of one type in a list: cost increases or potential savings.
type FindingTypeFilter string

const (
	TypeIncrease FindingTypeFilter = "increase"
	TypeSavings  FindingTypeFilter = "savings"
)

func (FindingTypeFilter) Values() []FindingTypeFilter {
	return []FindingTypeFilter{TypeIncrease, TypeSavings}
}

// findingType returns the finding type that the filter selects, or "" for all types.
func (f FindingTypeFilter) findingType() domain.FindingType {
	switch f {
	case TypeIncrease:
		return domain.FindingAnomaly
	case TypeSavings:
		return domain.FindingOptimize
	}
	return ""
}

// AssumptionRequest is the new value of an assumption.
type AssumptionRequest struct {
	Value string `json:"value" maxLength:"200" doc:"A decimal for percent and days, for example \"30\", or a name for text, for example \"vm-standard-2\"."`
}

// AssumptionResult is the estimate, the impact, and the priority after a change of an assumption.
type AssumptionResult struct {
	Savings  Savings        `json:"savings"`
	Impact   domain.Money   `json:"impact" doc:"The expected value of the new estimate."`
	Priority domain.Decimal `json:"priority"`
}

// Price is a unit price that the user entered (section 5.5, user prices).
type Price struct {
	ID        string       `json:"id"`
	Provider  string       `json:"provider" doc:"The cloud provider, as in the bill."`
	SKUOrType string       `json:"sku_or_type" doc:"The SKU ID or the instance type. The comparison is case-sensitive."`
	RegionID  string       `json:"region_id,omitempty" doc:"Absent for a price that applies to all regions. A price with the region wins."`
	Unit      string       `json:"unit" doc:"The consumed unit, for example Hours. The comparison ignores case and the spaces at the ends."`
	Amount    domain.Money `json:"amount" doc:"The price for each unit. More than 0."`
	Note      string       `json:"note,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
}

// PriceRequest is a new or changed price.
type PriceRequest struct {
	Provider  string       `json:"provider" minLength:"1" maxLength:"200"`
	SKUOrType string       `json:"sku_or_type" minLength:"1" maxLength:"200"`
	RegionID  string       `json:"region_id,omitempty" maxLength:"200" doc:"Absent or empty for all regions."`
	Unit      string       `json:"unit" minLength:"1" maxLength:"100"`
	Amount    domain.Money `json:"amount"`
	Note      string       `json:"note,omitempty" maxLength:"500"`
}

// PriceList is the list of user prices.
type PriceList struct {
	Prices []Price `json:"prices"`
}

// PriceChange is the answer to a change of a price.
type PriceChange struct {
	Price *Price `json:"price,omitempty" doc:"The saved price. Absent after a delete."`
	Job   *Job   `json:"job,omitempty" doc:"The analysis run that the change started. Absent when the workspace has no data."`
}

type assumptionInput struct {
	Key          string `path:"key" doc:"The finding key. A key that names no finding, or an anomaly finding, gives 404."`
	AssumptionID string `path:"assumption_id" doc:"The ID of the assumption, for example keep_logs_days."`
	Body         AssumptionRequest
}

type assumptionPath struct {
	Key          string `path:"key" doc:"The finding key. A key that names no finding, or an anomaly finding, gives 404."`
	AssumptionID string `path:"assumption_id"`
}

type priceInput struct{ Body PriceRequest }
type pricePath struct {
	ID string `path:"id"`
}
type priceUpdateInput struct {
	ID   string `path:"id"`
	Body PriceRequest
}

type assumptionOutput struct{ Body AssumptionResult }
type priceListOutput struct{ Body PriceList }
type priceChangeOutput struct{ Body PriceChange }
type unitCostInput struct{ Body UnitCostRequest }
type unitCostOutput struct{ Body UnitCostResponse }
type metricDailyInput struct{ Body MetricDailyRequest }
type metricDailyOutput struct{ Body MetricDailyResponse }

func registerSavings(api huma.API, s *server) {
	errs := []int{http.StatusNotFound, http.StatusUnprocessableEntity}
	huma.Register(api, operation(http.MethodPut, "/findings/{key}/assumptions/{assumption_id}", "change-assumption", "Findings",
		"Change an assumption of a savings estimate",
		"Stores the value for the finding. The answer has the new estimate, impact, and priority at once. A value outside the allowed range gives 422.", errs),
		s.changeAssumption)
	huma.Register(api, operation(http.MethodDelete, "/findings/{key}/assumptions/{assumption_id}", "reset-assumption", "Findings",
		"Reset an assumption",
		"Deletes the value of the user, so that the estimate uses the default again. The answer has the new estimate, impact, and priority.", errs),
		s.resetAssumption)
	huma.Register(api, operation(http.MethodGet, "/prices", "list-prices", "Prices",
		"List prices", "The unit prices that the user entered for savings estimates.", nil),
		s.listPrices)
	huma.Register(api, created(operation(http.MethodPost, "/prices", "create-price", "Prices",
		"Add a price",
		"Adds a unit price and starts an analysis run. A second price with the same provider, SKU or type, region, unit, and currency gives 409.",
		[]int{http.StatusConflict, http.StatusUnprocessableEntity})),
		s.createPrice)
	huma.Register(api, operation(http.MethodPut, "/prices/{id}", "update-price", "Prices",
		"Change a price", "Replaces a price and starts an analysis run.",
		[]int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.updatePrice)
	huma.Register(api, operation(http.MethodDelete, "/prices/{id}", "delete-price", "Prices",
		"Delete a price", "Deletes a price and starts an analysis run.", []int{http.StatusNotFound}),
		s.deletePrice)
	huma.Register(api, operation(http.MethodPost, "/query/unit-cost", "query-unit-cost", "Analytics",
		"Cost for each unit",
		"The cost for each unit of a driver in each currency. Only days with cost and driver values count. Without such days, not_available says why.",
		[]int{http.StatusUnprocessableEntity}),
		s.queryUnitCost)
	huma.Register(api, operation(http.MethodPost, "/query/metric-daily", "query-metric-daily", "Analytics",
		"Daily metric of a resource",
		"The p95, the maximum, and the average of the samples of each day, for the chart of an optimization finding. The observation.chart of the finding has this query.",
		[]int{http.StatusUnprocessableEntity}),
		s.queryMetricDaily)
}

func (s *server) queryMetricDaily(ctx context.Context, in *metricDailyInput) (*metricDailyOutput, error) {
	out, err := s.Analytics.MetricDaily(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &metricDailyOutput{Body: out}, nil
}

func (s *server) assumptionResult(c findings.SavingsChange) *assumptionOutput {
	return &assumptionOutput{Body: AssumptionResult{Savings: *savingsOf(&c.Savings), Impact: c.Impact, Priority: c.Priority}}
}

func (s *server) changeAssumption(ctx context.Context, in *assumptionInput) (*assumptionOutput, error) {
	value := in.Body.Value
	c, err := s.Findings.ChangeAssumption(ctx, in.Key, in.AssumptionID, &value)
	if err != nil {
		return nil, problemOf(err)
	}
	return s.assumptionResult(c), nil
}

func (s *server) resetAssumption(ctx context.Context, in *assumptionPath) (*assumptionOutput, error) {
	c, err := s.Findings.ChangeAssumption(ctx, in.Key, in.AssumptionID, nil)
	if err != nil {
		return nil, problemOf(err)
	}
	return s.assumptionResult(c), nil
}

func priceOf(p savings.Price) Price {
	return Price{
		ID: p.ID, Provider: p.Provider, SKUOrType: p.SKUOrType, RegionID: p.Region, Unit: p.Unit, Amount: p.Amount, Note: p.Note, CreatedAt: p.CreatedAt,
	}
}

func (s *server) listPrices(ctx context.Context, _ *struct{}) (*priceListOutput, error) {
	list, err := s.Store.Prices(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &priceListOutput{Body: PriceList{Prices: make([]Price, len(list))}}
	for i, p := range list {
		out.Body.Prices[i] = priceOf(p)
	}
	return out, nil
}

func (s *server) savePrice(ctx context.Context, id string, body PriceRequest) (*priceChangeOutput, error) {
	p := savings.Price{
		ID: id, Provider: strings.TrimSpace(body.Provider), SKUOrType: strings.TrimSpace(body.SKUOrType), Region: strings.TrimSpace(body.RegionID),
		Unit: strings.TrimSpace(body.Unit), Amount: body.Amount, Note: strings.TrimSpace(body.Note), CreatedAt: time.Now().UTC(),
	}
	if err := savings.ValidatePrice(p); err != nil {
		return nil, problemOf(err)
	}
	if err := s.Store.SavePrice(ctx, p); err != nil {
		return nil, problemOf(err)
	}
	saved, err := s.Store.GetPrice(ctx, id)
	if err != nil {
		return nil, problemOf(err)
	}
	v := priceOf(saved)
	return s.priceChanged(ctx, &v)
}

// priceChanged starts the analysis run of a price change (section 5.5, user prices).
func (s *server) priceChanged(ctx context.Context, p *Price) (*priceChangeOutput, error) {
	job, err := s.startAnalysis(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &priceChangeOutput{Body: PriceChange{Price: p, Job: job}}, nil
}

func (s *server) createPrice(ctx context.Context, in *priceInput) (*priceChangeOutput, error) {
	return s.savePrice(ctx, storage.NewID(), in.Body)
}

func (s *server) updatePrice(ctx context.Context, in *priceUpdateInput) (*priceChangeOutput, error) {
	if _, err := s.Store.GetPrice(ctx, in.ID); err != nil {
		return nil, problemOf(err)
	}
	return s.savePrice(ctx, in.ID, in.Body)
}

func (s *server) deletePrice(ctx context.Context, in *pricePath) (*priceChangeOutput, error) {
	if err := s.Store.DeletePrice(ctx, in.ID); err != nil {
		return nil, problemOf(err)
	}
	return s.priceChanged(ctx, nil)
}

func (s *server) queryUnitCost(ctx context.Context, in *unitCostInput) (*unitCostOutput, error) {
	out, err := s.Analytics.UnitCost(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &unitCostOutput{Body: out}, nil
}
