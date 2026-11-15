package analytics

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"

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
	var ks kindChanges
	if req.Dimension != "" {
		if ks, err = e.kindChanges(ctx, src, req.Scope, req.PeriodA, req.PeriodB); err != nil {
			return CompareResponse{}, err
		}
	}
	pairs, err := e.pairs(ctx, src, req.Scope, req.PeriodA, req.PeriodB, req.Measure, req.Dimension, ks)
	if err != nil {
		return CompareResponse{}, err
	}
	settled, err := e.settledPairs(ctx, src, req, tl, pairs, ks)
	if err != nil {
		return CompareResponse{}, err
	}
	missingA, err := e.missingListCost(ctx, req.QueryOptions, req.PeriodA)
	if err != nil {
		return CompareResponse{}, err
	}
	missingB, err := e.missingListCost(ctx, req.QueryOptions, req.PeriodB)
	if err != nil {
		return CompareResponse{}, err
	}
	daysA, daysB := req.PeriodA.Days(), req.PeriodB.Days()
	groups := make([]CompareGroup, 0, len(pairs))
	for _, g := range sortedGroups(pairs) {
		total := sumPairs(pairs[g])
		cg := CompareGroup{CostGroup: g.costGroup(), Rows: []CompareRow{}, MissingListCostA: missingA[g], MissingListCostB: missingB[g]}
		cg.Total = compareValues(g, total.a, total.b, daysA, daysB, total.change())
		s := settled.byGroup[g]
		settledTotal := sumPairs(s)
		cg.DataDayAverages = dataDayAverages(g, settledTotal.a, settledTotal.b, settled.daysA, settled.daysB)
		if req.Dimension != "" {
			cg.Rows = compareRows(g, pairs[g], s, req.TopN, daysA, daysB, settled.daysA, settled.daysB, total.change())
		}
		groups = append(groups, cg)
	}
	return CompareResponse{
		QueryRef: ref, Measure: req.Measure, Dimension: req.Dimension, PeriodA: statusA, PeriodB: statusB,
		ReadsRecords: src.records, Groups: groups, TotalsAccounts: ks.present(pairs, settled.byGroup),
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
	// A tiny amount can have a daily average that rounds to zero, so the function checks the average itself.
	if !avgA.IsZero() {
		d := quotient(sub(avgB, avgA), avgA)
		v.DailyAverageRelativeChange = &d
	}
	if !groupChange.IsZero() {
		s := quotient(change, groupChange)
		v.ShareOfChange = &s
	}
	return v
}

// settledAmounts are the amounts of the settled days of both periods, and the
// number of settled days with data of each period.
type settledAmounts struct {
	byGroup      map[groupKey][]pair
	daysA, daysB int
}

// settledPairs sums both periods without their provisional days. Provisional
// days often have only part of their cost, so they would make a daily
// average too low (section 5.3.4, rule 8). With no provisional day it reuses all.
func (e *Engine) settledPairs(ctx context.Context, src source, req CompareRequest, tl timeline, all map[groupKey][]pair, ks kindChanges) (settledAmounts, error) {
	pa, pb := tl.settled(req.PeriodA), tl.settled(req.PeriodB)
	statusA, err := e.periodStatus(ctx, src, req.Scope, pa, tl)
	if err != nil {
		return settledAmounts{}, err
	}
	statusB, err := e.periodStatus(ctx, src, req.Scope, pb, tl)
	if err != nil {
		return settledAmounts{}, err
	}
	out := settledAmounts{byGroup: all, daysA: statusA.DaysWithData, daysB: statusB.DaysWithData}
	if pa != req.PeriodA || pb != req.PeriodB {
		if out.byGroup, err = e.pairs(ctx, src, req.Scope, pa, pb, req.Measure, req.Dimension, ks); err != nil {
			return settledAmounts{}, err
		}
	}
	deltaA, err := e.recurringShares(ctx, src, req, pa, ks)
	if err != nil {
		return settledAmounts{}, err
	}
	deltaB, err := e.recurringShares(ctx, src, req, pb, ks)
	if err != nil {
		return settledAmounts{}, err
	}
	out.byGroup = withDeltas(out.byGroup, deltaA, deltaB)
	return out, nil
}

// recurringDelta is the change of the amount of one key in one group.
type recurringDelta struct {
	g      groupKey
	key    dimKey
	amount domain.Decimal
}

// monthlyChargesSQL selects the active recurring charges of one day that
// are monthly charges. A series is one account, service, and SKU, with the
// same key as the inference of recurring charges (section 5.3.4, rule 5). A
// month of a series is monthly when the series has cost on 2 or fewer days in
// it. A month of a charge of each day can also have few days, when the charge
// starts or ends near the edge of the month. Such a month is not monthly. Its
// sign is cost on the day before its first day or the day after its last day.
// That day is in a month of the series with more than 2 days.
var monthlyChargesSQL = `WITH d AS (
		SELECT DISTINCT provider, billing_account_id, service_name, COALESCE(sku_id, '') AS sku, charge_date
		FROM cost_record WHERE superseded_by_import IS NULL AND spread IS NULL AND charge_frequency = 'recurring'),
	m AS (
		SELECT provider, billing_account_id, service_name, sku, date_trunc('month', charge_date) AS month,
			count(*) AS days, min(charge_date) AS first, max(charge_date) AS last
		FROM d GROUP BY ALL)
	SELECT r.id FROM cost_record r
	JOIN m ON r.provider = m.provider AND r.billing_account_id = m.billing_account_id AND r.service_name = m.service_name
		AND COALESCE(r.sku_id, '') = m.sku AND date_trunc('month', r.charge_date) = m.month
	WHERE r.superseded_by_import IS NULL AND r.spread IS NULL AND r.charge_frequency = 'recurring'
		AND m.days <= ` + strconv.Itoa(recurringMaxDays) + ` AND NOT EXISTS (
			SELECT 1 FROM m n
			WHERE n.provider = m.provider AND n.billing_account_id = m.billing_account_id AND n.service_name = m.service_name
				AND n.sku = m.sku AND n.days > ` + strconv.Itoa(recurringMaxDays) + `
				AND EXISTS (SELECT 1 FROM d WHERE d.provider = n.provider AND d.billing_account_id = n.billing_account_id
					AND d.service_name = n.service_name AND d.sku = n.sku AND date_trunc('month', d.charge_date) = n.month
					AND d.charge_date IN (CAST(m.first - INTERVAL 1 DAY AS DATE), CAST(m.last + INTERVAL 1 DAY AS DATE))))`

// recurringCharge is the cost of the monthly charges of one key on one day.
type recurringCharge struct {
	recurringDelta
	date domain.Date
}

// recurringShares returns the changes that give each monthly charge of one
// day its daily share in the settled period p. The share is its cost, divided
// by the days of its calendar month, for each day with data in that month and
// in p. The daily rollup does not spread such a charge. Without the shares, a
// monthly fee on the first day would count in full in a month with few days of
// data. It would not count at all in a period that starts after that day
// (section 5.3.4, rule 8).
func (e *Engine) recurringShares(ctx context.Context, src source, req CompareRequest, p domain.Period, ks kindChanges) ([]recurringDelta, error) {
	if p.From.Compare(p.To) > 0 {
		return nil, nil
	}
	charges, err := e.monthlyCharges(ctx, req, p, ks)
	if err != nil {
		return nil, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return nil, err
	}
	dataDays := map[domain.Period]int{}
	out := make([]recurringDelta, 0, len(charges))
	for _, c := range charges {
		t := c.date.Time()
		month := domain.Period{From: domain.NewDate(t.Year(), t.Month(), 1), To: domain.NewDate(t.Year(), t.Month()+1, 1).AddDays(-1)}
		inside := domain.Period{From: maxDate(month.From, p.From), To: minDate(month.To, p.To)}
		days, ok := dataDays[inside]
		if !ok {
			status, err := e.periodStatus(ctx, src, req.Scope, inside, tl)
			if err != nil {
				return nil, err
			}
			days = status.DaysWithData
			dataDays[inside] = days
		}
		share := quotient(mul(c.amount, decimalOf(days)), decimalOf(month.Days()))
		if p.Contains(c.date) {
			share = sub(share, c.amount)
		}
		out = append(out, recurringDelta{c.g, c.key, share})
	}
	return out, nil
}

// monthlyCharges reads the monthly charges of one day from the first day of
// the month of p to the end of p.
func (e *Engine) monthlyCharges(ctx context.Context, req CompareRequest, p domain.Period, ks kindChanges) ([]recurringCharge, error) {
	start := p.From.Time()
	window := domain.Period{From: domain.NewDate(start.Year(), start.Month(), 1), To: p.To}
	rec := partsSource(req.TagValues)
	rec.from = "(SELECT * FROM " + rec.from + " WHERE id IN (" + monthlyChargesSQL + "))"
	keyCols, keyArgs := ks.keyColumns(rec, req.Dimension)
	var w where
	w.scope(rec, req.Scope)
	w.period(window)
	rows, err := e.db.QueryContext(ctx, "SELECT currency, cost_kind, "+keyCols+", charge_date, "+sumSQL(req.Measure, "")+
		" FROM "+rec.from+w.sql()+" GROUP BY ALL", append(keyArgs, w.args...)...)
	if err != nil {
		return nil, fmt.Errorf("share recurring charges: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []recurringCharge
	for rows.Next() {
		var currency, kind, sum string
		var key, account sql.NullString
		var date sql.NullTime
		if err := rows.Scan(&currency, &kind, &key, &account, &date, &sum); err != nil {
			return nil, fmt.Errorf("share recurring charges: %w", err)
		}
		amount, err := parseDecimal(sum)
		if err != nil {
			return nil, err
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		out = append(out, recurringCharge{recurringDelta{g, keyOfColumns(key, account), amount}, domain.DateOf(date.Time)})
	}
	return out, rows.Err()
}

// withDeltas adds the changes to the amounts of periods A and B. It copies
// the pairs, because they can be the totals of the full periods.
func withDeltas(all map[groupKey][]pair, deltaA, deltaB []recurringDelta) map[groupKey][]pair {
	if len(deltaA) == 0 && len(deltaB) == 0 {
		return all
	}
	out := make(map[groupKey][]pair, len(all))
	for g, items := range all {
		out[g] = slices.Clone(items)
	}
	apply := func(d recurringDelta, inA bool) {
		items := out[d.g]
		i := slices.IndexFunc(items, func(p pair) bool { return p.key == d.key })
		if i < 0 {
			items = append(items, pair{key: d.key, a: zero(), b: zero()})
			i = len(items) - 1
		}
		if inA {
			items[i].a = add(items[i].a, d.amount)
		} else {
			items[i].b = add(items[i].b, d.amount)
		}
		out[d.g] = items
	}
	for _, d := range deltaA {
		apply(d, true)
	}
	for _, d := range deltaB {
		apply(d, false)
	}
	return out
}

// dataDayAverages divides each total by the days with data of its period, so
// that periods with missing days compare fairly (section 5.3.4, rule 8).
func dataDayAverages(g groupKey, a, b domain.Decimal, daysA, daysB int) *DataDayAverages {
	if daysA <= 0 || daysB <= 0 {
		return nil
	}
	avgA := quotient(a, decimalOf(daysA))
	avgB := quotient(b, decimalOf(daysB))
	change := sub(avgB, avgA)
	v := &DataDayAverages{DaysA: daysA, DaysB: daysB, A: g.money(avgA), B: g.money(avgB), Change: g.money(change)}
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

func compareRows(g groupKey, items, settled []pair, n, daysA, daysB, settledDaysA, settledDaysB int, groupChange domain.Decimal) []CompareRow {
	// A key with only a share of a monthly fee from before the period has no total, but its row carries the share.
	// Thus the sum of the averages of the rows is equal to the averages of the group.
	items = slices.Clone(items)
	for _, p := range settled {
		if !slices.ContainsFunc(items, func(q pair) bool { return q.key == p.key }) {
			items = append(items, pair{key: p.key, a: zero(), b: zero()})
		}
	}
	top, rest, missing := rankByChange(items, n)
	settledOf := map[dimKey]pair{}
	for _, p := range settled {
		settledOf[p.key] = p
	}
	row := func(key DimensionKey, ps ...pair) CompareRow {
		total, s := sumPairs(ps), pair{a: zero(), b: zero()}
		for _, p := range ps {
			if sp, ok := settledOf[p.key]; ok {
				s.a, s.b = add(s.a, sp.a), add(s.b, sp.b)
			}
		}
		return CompareRow{
			Key: key, Values: compareValues(g, total.a, total.b, daysA, daysB, groupChange),
			DataDayAverages: dataDayAverages(g, s.a, s.b, settledDaysA, settledDaysB),
		}
	}
	rows := make([]CompareRow, 0, len(top)+2)
	for _, p := range top {
		rows = append(rows, row(p.key.dimensionKey(), p))
	}
	if len(rest) > 0 {
		rows = append(rows, row(otherKey(len(rest)), rest...))
	}
	if missing != nil {
		rows = append(rows, row(missing.key.dimensionKey(), *missing))
	}
	return rows
}

// pairs sums the measure in both periods for each group and each value of
// the dimension. With no dimension, each group has one pair. The records of a
// changed account make one pair of its total (kindChanges).
func (e *Engine) pairs(ctx context.Context, src source, scope domain.Scope, pa, pb domain.Period, m domain.Measure, d domain.Dimension, ks kindChanges) (map[groupKey][]pair, error) {
	condA, argsA := periodCond("charge_date", pa)
	condB, argsB := periodCond("charge_date", pb)
	keyCols, keyArgs := ks.keyColumns(src, d)
	var w where
	w.scope(src, scope)
	w.add("("+condA+" OR "+condB+")", append(append([]any{}, argsA...), argsB...)...)
	q := "SELECT currency, cost_kind, " + keyCols + ", " + sumSQL(m, condA) + ", " + sumSQL(m, condB) +
		", count(*) FILTER (WHERE " + condA + "), count(*) FILTER (WHERE " + condB + ")" +
		" FROM " + src.from + w.sql() + " GROUP BY ALL"
	var args []any
	args = append(args, keyArgs...)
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
		var key, account sql.NullString
		var countA, countB int64
		if err := rows.Scan(&currency, &kind, &key, &account, &sumA, &sumB, &countA, &countB); err != nil {
			return nil, fmt.Errorf("compare periods: %w", err)
		}
		p := pair{key: keyOfColumns(key, account), inA: countA > 0, inB: countB > 0}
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

// SameDays returns the periods of the changes between the earlier period a and
// the later period b (section 13.5.3). When b ends after the reference date,
// the changes use only the settled days of b. They compare these days with the
// same number of days from the start of a. Thus a month that is not complete does not look like a fall
// in each value. The UI uses the same rule.
func SameDays(a, b domain.Period, reference domain.Date) (domain.Period, domain.Period, bool) {
	if reference.Compare(b.From) < 0 || reference.Compare(b.To) >= 0 {
		return a, b, false
	}
	end := minDate(a.From.AddDays(b.From.DaysUntil(reference)), a.To)
	return domain.Period{From: a.From, To: end}, domain.Period{From: b.From, To: reference}, true
}
