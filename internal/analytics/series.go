package analytics

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// SeriesRequest selects daily effective cost series for the detection rules.
type SeriesRequest struct {
	Scope  domain.Scope
	Period domain.Period
	// Dimensions are the dimensions of each series. Series omits the records
	// with no value for one of them.
	Dimensions []domain.Dimension
	// Quantity keeps only records with a consumed quantity and makes one
	// series for each consumed unit.
	Quantity bool
}

// Series is the daily effective cost of one combination of dimension values,
// currency, and cost kind.
type Series struct {
	// Values has the value of each requested dimension, in request order.
	Values   []string
	Currency domain.Currency
	CostKind domain.CostKind
	// Unit is the consumed unit. Only when the request asks for the quantity.
	Unit string
	// Days are the days with records, in date order.
	Days []SeriesDay
}

// SeriesDay is the cost of one series on one day.
type SeriesDay struct {
	Date domain.Date
	Cost domain.Decimal
	// Quantity is the consumed quantity. Only when the request asks for it.
	Quantity domain.Decimal
}

// Series returns the daily effective cost for each combination of the
// dimension values, the currency, and the cost kind, sorted by these keys.
func (e *Engine) Series(ctx context.Context, req SeriesRequest) ([]Series, error) {
	if err := validateScope(req.Scope); err != nil {
		return nil, err
	}
	for _, d := range req.Dimensions {
		if err := validateDimension(d); err != nil {
			return nil, err
		}
	}
	src, err := e.source(ctx, domain.TagValuesAsCharged, req.Scope, req.Dimensions...)
	if err != nil {
		return nil, err
	}
	var w where
	w.scope(src, req.Scope)
	w.period(req.Period)
	keys := make([]string, 0, len(req.Dimensions)+3)
	for _, d := range req.Dimensions {
		expr := src.expr(d)
		w.add(expr + " IS NOT NULL")
		keys = append(keys, "CAST("+expr+" AS VARCHAR)")
	}
	keys = append(keys, "currency", "cost_kind")
	quantity := "CAST(0 AS VARCHAR)"
	if req.Quantity {
		w.add("consumed_quantity IS NOT NULL AND consumed_unit IS NOT NULL")
		keys = append(keys, "consumed_unit")
		quantity = "CAST(SUM(consumed_quantity) AS VARCHAR)"
	}
	q := "SELECT " + strings.Join(keys, ", ") + ", charge_date, " + sumSQL(domain.MeasureEffective, "") + ", " + quantity +
		" FROM " + src.from + w.sql() + " GROUP BY ALL ORDER BY ALL"
	rows, err := e.db.QueryContext(ctx, q, w.args...)
	if err != nil {
		return nil, fmt.Errorf("read daily cost series: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Series
	for rows.Next() {
		texts := make([]string, len(keys)+3)
		var day time.Time
		dest := make([]any, len(texts))
		for i := range texts {
			dest[i] = &texts[i]
		}
		dest[len(keys)] = &day
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("read daily cost series: %w", err)
		}
		s := seriesOf(texts[:len(keys)], len(req.Dimensions), req.Quantity)
		if n := len(out); n == 0 || !sameSeries(out[n-1], s) {
			out = append(out, s)
		}
		d := SeriesDay{Date: domain.DateOf(day)}
		if d.Cost, err = parseDecimal(texts[len(keys)+1]); err != nil {
			return nil, err
		}
		if d.Quantity, err = parseDecimal(texts[len(keys)+2]); err != nil {
			return nil, err
		}
		last := &out[len(out)-1]
		last.Days = append(last.Days, d)
	}
	return out, rows.Err()
}

func seriesOf(keys []string, dims int, quantity bool) Series {
	s := Series{Values: slices.Clone(keys[:dims]), Currency: domain.Currency(keys[dims]), CostKind: domain.CostKind(keys[dims+1])}
	if quantity {
		s.Unit = keys[dims+2]
	}
	return s
}

func sameSeries(a, b Series) bool {
	return slices.Equal(a.Values, b.Values) && a.Currency == b.Currency && a.CostKind == b.CostKind && a.Unit == b.Unit
}

// HasData reports whether the workspace has active cost records.
func (e *Engine) HasData(ctx context.Context) (bool, error) {
	tl, err := e.timeline(ctx)
	if err != nil {
		return false, err
	}
	return tl.hasData, nil
}

// HasQuantity reports whether any active cost record has a consumed quantity.
func (e *Engine) HasQuantity(ctx context.Context) (bool, error) {
	var n int
	if err := e.db.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM daily_cost WHERE consumed_quantity IS NOT NULL LIMIT 1)").Scan(&n); err != nil {
		return false, fmt.Errorf("look for consumed quantities: %w", err)
	}
	return n > 0, nil
}

// TagValuesIn returns the values of the tag keys that the records of the
// scope and the period have, in lowercase, sorted, and with no duplicates.
func (e *Engine) TagValuesIn(ctx context.Context, scope domain.Scope, p domain.Period, keys []string) ([]string, error) {
	if err := validateScope(scope); err != nil {
		return nil, err
	}
	src := partsSource(domain.TagValuesAsCharged)
	var w where
	w.scope(src, scope)
	w.period(p)
	exprs := make([]string, len(keys))
	for i, k := range keys {
		exprs[i] = "lower(tags[" + sqlString(k) + "])"
	}
	q := "SELECT DISTINCT v FROM (SELECT unnest([" + strings.Join(exprs, ", ") + "]) AS v FROM " + src.from + w.sql() + ") WHERE v IS NOT NULL"
	rows, err := e.db.QueryContext(ctx, q, w.args...)
	if err != nil {
		return nil, fmt.Errorf("read tag values: %w", err)
	}
	values, err := scanStrings(rows)
	if err != nil {
		return nil, fmt.Errorf("read tag values: %w", err)
	}
	slices.Sort(values)
	return values, nil
}
