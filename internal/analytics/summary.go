package analytics

import (
	"context"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Summary returns gross cost, credits, refunds, net cost, and record count
// for each currency and cost kind (section 5.3.2).
func (e *Engine) Summary(ctx context.Context, req SummaryRequest) (SummaryResponse, error) {
	normalizeOptions(&req.QueryOptions)
	if err := validateScope(req.Scope); err != nil {
		return SummaryResponse{}, err
	}
	ref, err := domain.NewQueryRef(domain.QuerySummary, req)
	if err != nil {
		return SummaryResponse{}, err
	}
	src, err := e.source(ctx, req.TagValues, req.Scope)
	if err != nil {
		return SummaryResponse{}, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return SummaryResponse{}, err
	}
	status, err := e.periodStatus(ctx, src, req.Scope, req.Period, tl)
	if err != nil {
		return SummaryResponse{}, err
	}
	groups, err := e.summaryGroups(ctx, src, req.Scope, req.Period, req.Measure)
	if err != nil {
		return SummaryResponse{}, err
	}
	missing, err := e.missingListCost(ctx, req.QueryOptions, req.Period)
	if err != nil {
		return SummaryResponse{}, err
	}
	for i := range groups {
		groups[i].MissingListCost = missing[groups[i].key()]
	}
	return SummaryResponse{
		QueryRef:     ref,
		Measure:      req.Measure,
		Period:       status,
		MainCurrency: mainCurrency(groups),
		Groups:       groups,
	}, nil
}

func (e *Engine) summaryGroups(ctx context.Context, src source, scope domain.Scope, p domain.Period, m domain.Measure) ([]SummaryGroup, error) {
	var w where
	w.scope(src, scope)
	w.period(p)
	q := "SELECT currency, cost_kind, " +
		sumSQL(m, "charge_category NOT IN ('credit', 'refund')") + ", " +
		sumSQL(m, "charge_category = 'credit'") + ", " +
		sumSQL(m, "charge_category = 'refund'") + ", " +
		sumSQL(m, "") + ", SUM(record_count) FROM " + src.from + w.sql() + " GROUP BY currency, cost_kind"
	rows, err := e.db.QueryContext(ctx, q, w.args...)
	if err != nil {
		return nil, fmt.Errorf("summarize cost: %w", err)
	}
	defer func() { _ = rows.Close() }()
	byGroup := map[groupKey]SummaryGroup{}
	for rows.Next() {
		var currency, kind string
		var sums [4]string
		var count int64
		if err := rows.Scan(&currency, &kind, &sums[0], &sums[1], &sums[2], &sums[3], &count); err != nil {
			return nil, fmt.Errorf("summarize cost: %w", err)
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		var amounts [4]domain.Money
		for i, s := range sums {
			d, err := parseDecimal(s)
			if err != nil {
				return nil, err
			}
			amounts[i] = g.money(d)
		}
		byGroup[g] = SummaryGroup{
			CostGroup: g.costGroup(), Gross: amounts[0], Credits: amounts[1], Refunds: amounts[2], Net: amounts[3], RecordCount: count,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("summarize cost: %w", err)
	}
	out := make([]SummaryGroup, 0, len(byGroup))
	for _, g := range sortedGroups(byGroup) {
		out = append(out, byGroup[g])
	}
	return out, nil
}

// mainCurrency is the currency with the largest net actual cost, or with the
// largest net cost of any kind when no group is actual. Ties go to the first
// currency in code order.
func mainCurrency(groups []SummaryGroup) domain.Currency {
	var best *SummaryGroup
	for i := range groups {
		g := &groups[i]
		if best == nil || betterMain(g, best) {
			best = g
		}
	}
	if best == nil {
		return ""
	}
	return best.Currency
}

func betterMain(g, best *SummaryGroup) bool {
	gActual, bestActual := g.CostKind == domain.CostKindActual, best.CostKind == domain.CostKindActual
	if gActual != bestActual {
		return gActual
	}
	return g.Net.Amount.Cmp(&best.Net.Amount.Decimal) > 0
}

func (g CostGroup) key() groupKey { return groupKey{g.Currency, g.CostKind} }

// missingListCost returns the effective cost and the number of the records in
// p that have no list cost, for each group. It is only for the measure list.
// The list cost sums do not include these records, so the UI tells the user.
func (e *Engine) missingListCost(ctx context.Context, o QueryOptions, p domain.Period) (map[groupKey]*MissingListCost, error) {
	if o.Measure != domain.MeasureList {
		return nil, nil
	}
	// The rollup sums list costs with SQL SUM, which skips a missing value, so only the records can tell.
	src, err := e.untilEnd(ctx, partsSource(o.TagValues))
	if err != nil {
		return nil, err
	}
	var w where
	w.scope(src, o.Scope)
	w.period(p)
	w.add("list_cost IS NULL")
	rows, err := e.db.QueryContext(ctx, "SELECT currency, cost_kind, "+sumSQL(domain.MeasureEffective, "")+", count(DISTINCT id) FROM "+
		src.from+w.sql()+" GROUP BY ALL", w.args...)
	if err != nil {
		return nil, fmt.Errorf("find the records with no list cost: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[groupKey]*MissingListCost{}
	for rows.Next() {
		var currency, kind, sum string
		var count int64
		if err := rows.Scan(&currency, &kind, &sum, &count); err != nil {
			return nil, fmt.Errorf("find the records with no list cost: %w", err)
		}
		amount, err := parseDecimal(sum)
		if err != nil {
			return nil, err
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		out[g] = &MissingListCost{EffectiveCost: g.money(amount), RecordCount: count}
	}
	return out, rows.Err()
}
