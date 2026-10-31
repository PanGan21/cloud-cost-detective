package domain

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Filter selects the records whose value of one dimension is in Values. If
// Missing is true, it also selects the records that have no value. If
// Exclude is true, it selects all other records instead.
type Filter struct {
	Dimension Dimension `json:"dimension" doc:"The dimension to filter on."`
	Values    []string  `json:"values,omitempty" doc:"The values to keep. A record matches if its value is one of them."`
	Missing   bool      `json:"missing,omitempty" doc:"Also keep the records with no value for this dimension, for example costs with no resource ID."`
	Exclude   bool      `json:"exclude,omitempty" doc:"Keep all other records instead: the records whose value is not in values, and, unless missing is true, the records with no value. The \"other\" row of a result uses it."`
}

// Validate reports why a filter cannot select records.
func (f Filter) Validate() error {
	if err := f.Dimension.Validate(); err != nil {
		return err
	}
	if len(f.Values) == 0 && !f.Missing {
		return fmt.Errorf("filter on %q selects nothing: give at least one value, or set missing to true", f.Dimension)
	}
	return nil
}

// Scope is a set of filters that selects cost records. A record is in the
// scope when it matches every filter. An empty scope selects all records.
type Scope struct {
	Filters    []Filter   `json:"filters,omitempty" doc:"All filters must match."`
	CostKinds  []CostKind `json:"cost_kinds,omitempty" doc:"The cost kinds to keep. Empty keeps all cost kinds."`
	Currencies []Currency `json:"currencies,omitempty" doc:"The currencies to keep. Empty keeps all currencies."`
}

// Validate reports why a scope is not valid.
func (s Scope) Validate() error {
	seen := make(map[Dimension]bool, len(s.Filters))
	for _, f := range s.Filters {
		if err := f.Validate(); err != nil {
			return err
		}
		if seen[f.Dimension] {
			return fmt.Errorf("scope has two filters on %q: put all values in one filter", f.Dimension)
		}
		seen[f.Dimension] = true
	}
	for _, k := range s.CostKinds {
		if !k.Valid() {
			return fmt.Errorf("%q is not a cost kind: use one of %v", k, CostKind("").Values())
		}
	}
	for _, c := range s.Currencies {
		if !c.Known() {
			return fmt.Errorf("%q is not an ISO 4217 currency code: use an active code, for example \"USD\"", c)
		}
	}
	return nil
}

// QueryFunction names an analytics function (section 5.3.2).
type QueryFunction string

const (
	QuerySummary      QueryFunction = "summary"
	QueryBreakdown    QueryFunction = "breakdown"
	QueryTrend        QueryFunction = "trend"
	QueryCompare      QueryFunction = "compare"
	QueryContributors QueryFunction = "contributors"
	QueryRecords      QueryFunction = "records"
	// The metrics functions of milestone M5. Metric evidence opens the samples, and inventory evidence opens the records.
	QueryMetricSamples    QueryFunction = "metric_samples"
	QueryMetricSummary    QueryFunction = "metric_summary"
	QueryInventoryRecords QueryFunction = "inventory_records"
	QueryUnitCost         QueryFunction = "unit_cost"
	// QueryMetricDaily is the daily p95 and maximum of one metric of one resource, for the chart of an optimization finding.
	QueryMetricDaily QueryFunction = "metric_daily"
)

func (QueryFunction) Values() []QueryFunction {
	return []QueryFunction{
		QuerySummary, QueryBreakdown, QueryTrend, QueryCompare, QueryContributors, QueryRecords, QueryMetricSamples,
		QueryInventoryRecords, QueryUnitCost, QueryMetricSummary, QueryMetricDaily,
	}
}
func (f QueryFunction) Valid() bool { return slices.Contains(f.Values(), f) }

// QueryRef is the function name and its parameters. Params is the request
// body of that function with a value for each default, so the same request to
// POST /query/<function> repeats the query.
type QueryRef struct {
	Function QueryFunction   `json:"function" doc:"The analytics function."`
	Params   json.RawMessage `json:"params" doc:"The request body of the function, with a value for each default. Send it to POST /api/v1/query/<function> to repeat the query."`
}

// NewQueryRef makes the query reference for a function and its request.
func NewQueryRef(f QueryFunction, params any) (QueryRef, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return QueryRef{}, fmt.Errorf("make query reference for %s: %w", f, err)
	}
	return QueryRef{Function: f, Params: b}, nil
}
