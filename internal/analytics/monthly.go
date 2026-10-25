package analytics

import (
	"context"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// MonthDays is the length of one month in impact and savings figures: 365.25 / 12.
var MonthDays = domain.MustDecimal("30.44")

// monthlyWindowDays is the number of days that a monthly spend sums.
const monthlyWindowDays = 30

// MonthlySpend is the spend of one month in one currency and cost kind.
type MonthlySpend struct {
	CostGroup
	Amount domain.Money
	// DaysOfData is the number of days from the first date with data, at most 30, that end at the reference date.
	DaysOfData int
	// Scaled is true when the function scales the amount from DaysOfData days to 30.44 days.
	Scaled bool
}

// MonthlySpends returns the spend of the 30 days that end at the reference
// date, for each currency and cost kind. With less than 30 days of data, it
// scales the sum to 30.44 days (section 5.3.4, rule 6).
func (e *Engine) MonthlySpends(ctx context.Context, scope domain.Scope, m domain.Measure) ([]MonthlySpend, error) {
	m = defaultMeasure(m)
	if err := validateScope(scope); err != nil {
		return nil, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return nil, err
	}
	if !tl.hasData {
		return []MonthlySpend{}, nil
	}
	window := domain.Period{From: maxDate(tl.reference.AddDays(1-monthlyWindowDays), tl.first), To: tl.reference}
	if window.From.Compare(window.To) > 0 {
		return []MonthlySpend{}, nil
	}
	src, err := e.source(ctx, domain.TagValuesAsCharged, scope)
	if err != nil {
		return nil, err
	}
	var w where
	w.scope(src, scope)
	w.period(window)
	rows, err := e.db.QueryContext(ctx, "SELECT currency, cost_kind, "+sumSQL(m, "")+" FROM "+
		src.from+w.sql()+" GROUP BY ALL", w.args...)
	if err != nil {
		return nil, fmt.Errorf("sum monthly spend: %w", err)
	}
	defer func() { _ = rows.Close() }()
	days := window.Days()
	byGroup := map[groupKey]MonthlySpend{}
	for rows.Next() {
		var currency, kind, sum string
		if err := rows.Scan(&currency, &kind, &sum); err != nil {
			return nil, fmt.Errorf("sum monthly spend: %w", err)
		}
		amount, err := parseDecimal(sum)
		if err != nil {
			return nil, err
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		spend := MonthlySpend{CostGroup: g.costGroup(), DaysOfData: days}
		if days < monthlyWindowDays {
			amount = quotient(mul(amount, MonthDays), decimalOf(days))
			spend.Scaled = true
		}
		spend.Amount = g.money(amount)
		byGroup[g] = spend
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sum monthly spend: %w", err)
	}
	out := make([]MonthlySpend, 0, len(byGroup))
	for _, g := range sortedGroups(byGroup) {
		out = append(out, byGroup[g])
	}
	return out, nil
}
