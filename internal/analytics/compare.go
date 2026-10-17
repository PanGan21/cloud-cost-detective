package analytics

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// pair is the amounts of one key in two periods, and whether the key has
// rows in each period.
type pair struct {
	key      dimKey
	a, b     domain.Decimal
	inA, inB bool
}

func (p pair) change() domain.Decimal { return sub(p.b, p.a) }

// Compare compares two periods: totals, daily averages, and the differences
// (section 5.3.2).
func (e *Engine) Compare(ctx context.Context, req CompareRequest) (CompareResponse, error) {
	normalizeOptions(&req.QueryOptions)
	if req.TopN == 0 {
		req.TopN = defaultCompareTopN
	}
	if err := validateScope(req.Scope); err != nil {
		return CompareResponse{}, err
	}
	if err := validateOptionalDimension(req.Dimension); err != nil {
		return CompareResponse{}, err
	}
	ref, err := domain.NewQueryRef(domain.QueryCompare, req)
	if err != nil {
		return CompareResponse{}, err
	}
	src, err := e.source(ctx, req.TagValues, req.Scope, req.Dimension)
	if err != nil {
		return CompareResponse{}, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return CompareResponse{}, err
	}
	statusA, err := e.periodStatus(ctx, src, req.Scope, req.PeriodA, tl)
	if err != nil {
		return CompareResponse{}, err
	}
	statusB, err := e.periodStatus(ctx, src, req.Scope, req.PeriodB, tl)
	if err != nil {
		return CompareResponse{}, err
	}
	pairs, err := e.pairs(ctx, src, req.Scope, req.PeriodA, req.PeriodB, req.Measure, req.Dimension)
	if err != nil {
		return CompareResponse{}, err
	}
	daysA, daysB := req.PeriodA.Days(), req.PeriodB.Days()
	groups := make([]CompareGroup, 0, len(pairs))
	for _, g := range sortedGroups(pairs) {
		total := sumPairs(pairs[g])
		cg := CompareGroup{CostGroup: g.costGroup(), Rows: []CompareRow{}}
		cg.Total = compareValues(g, total.a, total.b, daysA, daysB, total.change())
		cg.DataDayAverages = dataDayAverages(g, total.a, total.b, statusA.DaysWithData, statusB.DaysWithData)
		if req.Dimension != "" {
			cg.Rows = compareRows(g, pairs[g], req.TopN, daysA, daysB, total.change())
		}
		groups = append(groups, cg)
	}
	return CompareResponse{
		QueryRef: ref, Measure: req.Measure, Dimension: req.Dimension, PeriodA: statusA, PeriodB: statusB,
		ReadsRecords: src.records, Groups: groups,
	}, nil
}

func sumPairs(items []pair) pair {
	t := pair{a: zero(), b: zero()}
	for _, p := range items {
		t.a, t.b = add(t.a, p.a), add(t.b, p.b)
		t.inA, t.inB = t.inA || p.inA, t.inB || p.inB
	}
	return t
}

func compareValues(g groupKey, a, b domain.Decimal, daysA, daysB int, groupChange domain.Decimal) CompareValues {
	avgA := quotient(a, decimalOf(daysA))
	avgB := quotient(b, decimalOf(daysB))
	change := sub(b, a)
	v := CompareValues{
		A: g.money(a), B: g.money(b),
		DailyAverageA: g.money(avgA), DailyAverageB: g.money(avgB),
		Change: g.money(change), DailyAverageChange: g.money(sub(avgB, avgA)),
	}
	if !a.IsZero() {
		r := quotient(change, a)
		v.RelativeChange = &r
	}
	if !groupChange.IsZero() {
		s := quotient(change, groupChange)
		v.ShareOfChange = &s
	}
	return v
}

// dataDayAverages divides each total by the days with data of its period, so
// that periods with missing days compare fairly (section 5.3.4, rule 8).
func dataDayAverages(g groupKey, a, b domain.Decimal, daysA, daysB int) *DataDayAverages {
	if daysA == 0 || daysB == 0 {
		return nil
	}
	avgA := quotient(a, decimalOf(daysA))
	avgB := quotient(b, decimalOf(daysB))
	change := sub(avgB, avgA)
	v := &DataDayAverages{A: g.money(avgA), B: g.money(avgB), Change: g.money(change)}
	if !avgA.IsZero() {
		r := quotient(change, avgA)
		v.RelativeChange = &r
	}
	return v
}

// size is the larger of the two amounts of a pair, by absolute value.
func (p pair) size() domain.Decimal {
	a, b := absolute(p.a), absolute(p.b)
	if a.Cmp(&b.Decimal) > 0 {
		return a
	}
	return b
}

// byLargest sorts by a size, largest first, then by value.
func byLargest(size func(pair) domain.Decimal) func(x, y pair) int {
	return func(x, y pair) int {
		sx, sy := size(x), size(y)
		if c := sy.Cmp(&sx.Decimal); c != 0 {
			return c
		}
		return cmp.Compare(x.key.value, y.key.value)
	}
}

// rankByChange keeps the top n values by the larger of their two amounts, so
// the largest costs never hide in the rest. It sorts them by the size of the
// change, largest first, and also returns the rest and the key with no value.
func rankByChange(items []pair, n int) (top, rest []pair, missing *pair) {
	var values []pair
	for i := range items {
		if items[i].key.missing {
			missing = &items[i]
			continue
		}
		values = append(values, items[i])
	}
	slices.SortFunc(values, byLargest(pair.size))
	if len(values) > n {
		values, rest = values[:n], values[n:]
	}
	slices.SortFunc(values, byLargest(func(p pair) domain.Decimal { return absolute(p.change()) }))
	return values, rest, missing
}

func compareRows(g groupKey, items []pair, n, daysA, daysB int, groupChange domain.Decimal) []CompareRow {
	top, rest, missing := rankByChange(items, n)
	rows := make([]CompareRow, 0, len(top)+2)
	for _, p := range top {
		rows = append(rows, CompareRow{Key: p.key.dimensionKey(), Values: compareValues(g, p.a, p.b, daysA, daysB, groupChange)})
	}
	if len(rest) > 0 {
		r := sumPairs(rest)
		rows = append(rows, CompareRow{Key: otherKey(len(rest)), Values: compareValues(g, r.a, r.b, daysA, daysB, groupChange)})
	}
	if missing != nil {
		rows = append(rows, CompareRow{Key: missing.key.dimensionKey(), Values: compareValues(g, missing.a, missing.b, daysA, daysB, groupChange)})
	}
	return rows
}

// pairs sums the measure in both periods for each group and each value of
// the dimension. With no dimension, each group has one pair.
func (e *Engine) pairs(ctx context.Context, src source, scope domain.Scope, pa, pb domain.Period, m domain.Measure, d domain.Dimension) (map[groupKey][]pair, error) {
	condA, argsA := periodCond("charge_date", pa)
	condB, argsB := periodCond("charge_date", pb)
	keyExpr := "NULL"
	if d != "" {
		keyExpr = src.expr(d)
	}
	var w where
	w.scope(src, scope)
	w.add("("+condA+" OR "+condB+")", append(append([]any{}, argsA...), argsB...)...)
	q := "SELECT currency, cost_kind, " + keyExpr + ", " + sumSQL(m, condA) + ", " + sumSQL(m, condB) +
		", count(*) FILTER (WHERE " + condA + "), count(*) FILTER (WHERE " + condB + ")" +
		" FROM " + src.from + w.sql() + " GROUP BY ALL"
	var args []any
	args = append(args, argsA...)
	args = append(args, argsB...)
	args = append(args, argsA...)
	args = append(args, argsB...)
	args = append(args, w.args...)
	rows, err := e.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("compare periods: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[groupKey][]pair{}
	for rows.Next() {
		var currency, kind, sumA, sumB string
		var key sql.NullString
		var countA, countB int64
		if err := rows.Scan(&currency, &kind, &key, &sumA, &sumB, &countA, &countB); err != nil {
			return nil, fmt.Errorf("compare periods: %w", err)
		}
		p := pair{key: keyOf(key), inA: countA > 0, inB: countB > 0}
		if p.a, err = parseDecimal(sumA); err != nil {
			return nil, err
		}
		if p.b, err = parseDecimal(sumB); err != nil {
			return nil, err
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		out[g] = append(out[g], p)
	}
	return out, rows.Err()
}

func decimalOf(n int) domain.Decimal {
	var d domain.Decimal
	d.SetInt64(int64(n))
	return d
}
