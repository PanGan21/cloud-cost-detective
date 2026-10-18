package analytics

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const (
	defaultBreakdownTopN = 10
	defaultTrendTopN     = 6
	defaultCompareTopN   = 10
	defaultContributors  = 5
)

// keyAmount is the amount of one dimension value.
type keyAmount struct {
	key    dimKey
	amount domain.Decimal
}

// rankKeys sorts the values by amount, largest first, and splits them into
// the top n values, the rest, and the amount with no value.
func rankKeys(items []keyAmount, n int) (top, rest []keyAmount, missing *keyAmount) {
	var values []keyAmount
	for i := range items {
		if items[i].key.missing {
			missing = &items[i]
			continue
		}
		values = append(values, items[i])
	}
	slices.SortFunc(values, func(a, b keyAmount) int {
		if c := b.amount.Cmp(&a.amount.Decimal); c != 0 {
			return c
		}
		return cmp.Compare(a.key.value, b.key.value)
	})
	if len(values) <= n {
		return values, nil, missing
	}
	return values[:n], values[n:], missing
}

// Breakdown returns the cost for each value of one dimension. One "other"
// row holds the values below the top N (section 5.3.2).
func (e *Engine) Breakdown(ctx context.Context, req BreakdownRequest) (BreakdownResponse, error) {
	normalizeOptions(&req.QueryOptions)
	if req.TopN == 0 {
		req.TopN = defaultBreakdownTopN
	}
	if err := validateScope(req.Scope); err != nil {
		return BreakdownResponse{}, err
	}
	if err := validateDimension(req.Dimension); err != nil {
		return BreakdownResponse{}, err
	}
	ref, err := domain.NewQueryRef(domain.QueryBreakdown, req)
	if err != nil {
		return BreakdownResponse{}, err
	}
	src, err := e.source(ctx, req.TagValues, req.Scope, req.Dimension)
	if err != nil {
		return BreakdownResponse{}, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return BreakdownResponse{}, err
	}
	status, err := e.periodStatus(ctx, src, req.Scope, req.Period, tl)
	if err != nil {
		return BreakdownResponse{}, err
	}
	amounts, err := e.amountsByKey(ctx, src, req.Scope, req.Period, req.Measure, req.Dimension)
	if err != nil {
		return BreakdownResponse{}, err
	}
	missing, err := e.missingListCost(ctx, req.QueryOptions, req.Period)
	if err != nil {
		return BreakdownResponse{}, err
	}
	groups := make([]BreakdownGroup, 0, len(amounts))
	for _, g := range sortedGroups(amounts) {
		bg := breakdownGroup(g, amounts[g], req.TopN)
		bg.MissingListCost = missing[g]
		groups = append(groups, bg)
	}
	if err := e.labelResources(ctx, req.Dimension, groups); err != nil {
		return BreakdownResponse{}, err
	}
	return BreakdownResponse{
		QueryRef: ref, Measure: req.Measure, Dimension: req.Dimension, Period: status,
		ReadsRecords: src.records, Groups: groups,
	}, nil
}

func breakdownGroup(g groupKey, items []keyAmount, n int) BreakdownGroup {
	total := zero()
	for _, it := range items {
		total = add(total, it.amount)
	}
	top, rest, missing := rankKeys(items, n)
	row := func(key DimensionKey, amount domain.Decimal) BreakdownRow {
		r := BreakdownRow{Key: key, Amount: g.money(amount)}
		if !total.IsZero() {
			share := quotient(amount, total)
			r.Share = &share
		}
		return r
	}
	rows := make([]BreakdownRow, 0, len(top)+2)
	for _, it := range top {
		rows = append(rows, row(it.key.dimensionKey(), it.amount))
	}
	if len(rest) > 0 {
		sum := zero()
		for _, it := range rest {
			sum = add(sum, it.amount)
		}
		rows = append(rows, row(otherKey(len(rest)), sum))
	}
	if missing != nil {
		rows = append(rows, row(missing.key.dimensionKey(), missing.amount))
	}
	return BreakdownGroup{CostGroup: g.costGroup(), Total: g.money(total), Rows: rows}
}

// amountsByKey sums the measure for each group and each value of a dimension.
func (e *Engine) amountsByKey(ctx context.Context, src source, scope domain.Scope, p domain.Period, m domain.Measure, d domain.Dimension) (map[groupKey][]keyAmount, error) {
	var w where
	w.scope(src, scope)
	w.period(p)
	q := "SELECT currency, cost_kind, " + src.expr(d) + ", " + sumSQL(m, "") +
		" FROM " + src.from + w.sql() + " GROUP BY ALL"
	rows, err := e.db.QueryContext(ctx, q, w.args...)
	if err != nil {
		return nil, fmt.Errorf("break down cost by %s: %w", d, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[groupKey][]keyAmount{}
	for rows.Next() {
		var currency, kind, sum string
		var key sql.NullString
		if err := rows.Scan(&currency, &kind, &key, &sum); err != nil {
			return nil, fmt.Errorf("break down cost by %s: %w", d, err)
		}
		amount, err := parseDecimal(sum)
		if err != nil {
			return nil, err
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		out[g] = append(out[g], keyAmount{key: keyOf(key), amount: amount})
	}
	return out, rows.Err()
}

// labelResources adds the resource name to the rows of the resource dimension.
func (e *Engine) labelResources(ctx context.Context, d domain.Dimension, groups []BreakdownGroup) error {
	if d != domain.DimensionResource {
		return nil
	}
	var ids []any
	for _, g := range groups {
		for _, r := range g.Rows {
			if r.Key.Kind == KeyValue {
				ids = append(ids, r.Key.Value)
			}
		}
	}
	names, err := e.resourceNames(ctx, ids)
	if err != nil {
		return err
	}
	for gi := range groups {
		for ri := range groups[gi].Rows {
			r := &groups[gi].Rows[ri]
			if r.Key.Kind == KeyValue {
				r.Key.Label = names[r.Key.Value]
			}
		}
	}
	return nil
}

func (e *Engine) resourceNames(ctx context.Context, ids []any) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := e.db.QueryContext(ctx, `SELECT resource_id, max(resource_name) FROM cost_record
		WHERE superseded_by_import IS NULL AND resource_name IS NOT NULL AND resource_id IN (`+marks(len(ids))+`)
		GROUP BY resource_id`, ids...)
	if err != nil {
		return nil, fmt.Errorf("read resource names: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("read resource names: %w", err)
		}
		out[id] = name
	}
	return out, rows.Err()
}
