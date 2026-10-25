package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// bucket is one time bucket of a trend, clipped to the period.
type bucket struct {
	start, end domain.Date
}

// buckets splits a period into days, ISO weeks (Monday to Sunday), or
// calendar months. With rolling, weeks are 7-day buckets from the first day of the period.
func buckets(p domain.Period, g domain.Grain, rolling bool) []bucket {
	var out []bucket
	for start := p.From; start.Compare(p.To) <= 0; {
		end := bucketEnd(start, g)
		if rolling {
			end = start.AddDays(6)
		}
		if end.Compare(p.To) > 0 {
			end = p.To
		}
		out = append(out, bucket{start, end})
		start = end.AddDays(1)
	}
	return out
}

func bucketEnd(d domain.Date, g domain.Grain) domain.Date {
	t := d.Time()
	switch g {
	case domain.GrainWeek:
		return d.AddDays((7 - int(t.Weekday())) % 7)
	case domain.GrainMonth:
		return domain.NewDate(t.Year(), t.Month()+1, 0)
	}
	return d
}

// series is the daily amounts of one trend series.
type series struct {
	key   *DimensionKey
	total domain.Decimal
	days  map[int64]domain.Decimal
}

// dayNumber identifies a date as a map key: the days since 1970-01-01.
func dayNumber(d domain.Date) int64 { return d.Time().Unix() / 86400 }

func newSeries(key *DimensionKey) *series {
	return &series{key: key, total: zero(), days: map[int64]domain.Decimal{}}
}

func (s *series) add(day int64, amount domain.Decimal) {
	s.total = add(s.total, amount)
	if v, ok := s.days[day]; ok {
		s.days[day] = add(v, amount)
		return
	}
	s.days[day] = amount
}

// Trend returns the cost for each day, week, or month (section 5.3.2).
// Provisional buckets have a flag.
func (e *Engine) Trend(ctx context.Context, req TrendRequest) (TrendResponse, error) {
	normalizeOptions(&req.QueryOptions)
	if req.Grain == "" {
		req.Grain = domain.GrainDay
	}
	if req.TopN == 0 {
		req.TopN = defaultTrendTopN
	}
	if err := validateScope(req.Scope); err != nil {
		return TrendResponse{}, err
	}
	if err := validateOptionalDimension(req.Dimension); err != nil {
		return TrendResponse{}, err
	}
	if req.RollingWeeks && req.Grain != domain.GrainWeek {
		return TrendResponse{}, domain.Errorf(domain.KindInvalid, "Use rolling_weeks only with the grain week.",
			"The grain %s has no rolling weeks.", req.Grain)
	}
	ref, err := domain.NewQueryRef(domain.QueryTrend, req)
	if err != nil {
		return TrendResponse{}, err
	}
	src, err := e.source(ctx, req.TagValues, req.Scope, req.Dimension)
	if err != nil {
		return TrendResponse{}, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return TrendResponse{}, err
	}
	status, err := e.periodStatus(ctx, src, req.Scope, req.Period, tl)
	if err != nil {
		return TrendResponse{}, err
	}
	daily, err := e.dailyAmounts(ctx, src, req)
	if err != nil {
		return TrendResponse{}, err
	}
	bs := buckets(req.Period, req.Grain, req.RollingWeeks)
	groups := make([]TrendGroup, 0, len(daily))
	for _, g := range sortedGroups(daily) {
		var list []*series
		if req.Dimension == "" {
			list = daily[g][:1]
		} else {
			list = topSeries(daily[g], req.TopN, req.Values)
		}
		tg := TrendGroup{CostGroup: g.costGroup(), Series: make([]TrendSeries, 0, len(list))}
		for _, s := range list {
			tg.Series = append(tg.Series, TrendSeries{Key: s.key, Points: points(g, s, bs, tl)})
		}
		groups = append(groups, tg)
	}
	return TrendResponse{
		QueryRef: ref, Measure: req.Measure, Grain: req.Grain, Dimension: req.Dimension,
		Period: status, ReadsRecords: src.records, Groups: groups,
	}, nil
}

// dailyAmounts returns, for each group, the daily amounts of each dimension
// value. Without a dimension each group has one series.
func (e *Engine) dailyAmounts(ctx context.Context, src source, req TrendRequest) (map[groupKey][]*series, error) {
	var w where
	w.scope(src, req.Scope)
	w.period(req.Period)
	keyExpr := "NULL"
	if req.Dimension != "" {
		keyExpr = src.expr(req.Dimension)
	}
	q := "SELECT currency, cost_kind, " + keyExpr + ", charge_date, " + sumSQL(req.Measure, "") +
		" FROM " + src.from + w.sql() + " GROUP BY ALL"
	rows, err := e.db.QueryContext(ctx, q, w.args...)
	if err != nil {
		return nil, fmt.Errorf("read cost over time: %w", err)
	}
	defer func() { _ = rows.Close() }()
	byGroup := map[groupKey]map[dimKey]*series{}
	out := map[groupKey][]*series{}
	for rows.Next() {
		var currency, kind, sum string
		var key sql.NullString
		var day time.Time
		if err := rows.Scan(&currency, &kind, &key, &day, &sum); err != nil {
			return nil, fmt.Errorf("read cost over time: %w", err)
		}
		amount, err := parseDecimal(sum)
		if err != nil {
			return nil, err
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		if byGroup[g] == nil {
			byGroup[g] = map[dimKey]*series{}
		}
		k := keyOf(key)
		s := byGroup[g][k]
		if s == nil {
			var dk *DimensionKey
			if req.Dimension != "" {
				v := k.dimensionKey()
				dk = &v
			}
			s = newSeries(dk)
			byGroup[g][k] = s
			out[g] = append(out[g], s)
		}
		s.add(dayNumber(domain.DateOf(day)), amount)
	}
	return out, rows.Err()
}

// topSeries keeps the n series with the largest totals, or the series of
// the chosen values in their order. Then it adds one "other" series for the
// rest, and then the series with no value.
func topSeries(list []*series, n int, chosen []string) []*series {
	items := make([]keyAmount, len(list))
	byKey := map[dimKey]*series{}
	for i, s := range list {
		k := keyOfDimensionKey(*s.key)
		items[i] = keyAmount{key: k, amount: s.total}
		byKey[k] = s
	}
	top, rest, missing := rankKeys(items, n)
	if len(chosen) > 0 {
		top, rest = pickKeys(items, chosen)
	}
	out := make([]*series, 0, len(top)+2)
	for _, it := range top {
		out = append(out, byKey[it.key])
	}
	if len(rest) > 0 {
		key := otherKey(len(rest))
		other := newSeries(&key)
		for _, it := range rest {
			for d, v := range byKey[it.key].days {
				other.add(d, v)
			}
		}
		out = append(out, other)
	}
	if missing != nil {
		out = append(out, byKey[missing.key])
	}
	return out
}

// pickKeys returns the items of the chosen values in their order, and the
// other items that have a value.
func pickKeys(items []keyAmount, chosen []string) (picked, rest []keyAmount) {
	for _, v := range chosen {
		if i := slices.IndexFunc(items, func(it keyAmount) bool { return !it.key.missing && it.key.value == v }); i >= 0 {
			picked = append(picked, items[i])
		}
	}
	for _, it := range items {
		if !it.key.missing && !slices.Contains(chosen, it.key.value) {
			rest = append(rest, it)
		}
	}
	return picked, rest
}

func points(g groupKey, s *series, bs []bucket, tl timeline) []TrendPoint {
	out := make([]TrendPoint, len(bs))
	for i, b := range bs {
		amount := zero()
		provisional := false
		for d := b.start; d.Compare(b.end) <= 0; d = d.AddDays(1) {
			if v, ok := s.days[dayNumber(d)]; ok {
				amount = add(amount, v)
			}
			provisional = provisional || tl.provisional(d)
		}
		out[i] = TrendPoint{
			Start: b.start, End: b.end, DayCount: b.start.DaysUntil(b.end) + 1,
			Provisional: provisional, Amount: g.money(amount),
		}
	}
	return out
}
