package analytics

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const (
	// RollupTagColumns is the number of tag keys in the daily rollup.
	RollupTagColumns = 8
	// RollupTagKeysSetting is the setting that holds the tag keys of the rollup columns tag_1 to tag_8.
	RollupTagKeysSetting = "rollup_tag_keys"
	// SettleWindowSetting is the setting that holds the settle window in days.
	SettleWindowSetting = "settle_window_days"
	// DefaultSettleWindowDays is the settle window when the setting has no value.
	DefaultSettleWindowDays = 2
)

// Engine answers cost questions with SQL on the workspace database. It only reads.
type Engine struct {
	db *sql.DB
}

// New returns an engine that reads db.
func New(db *sql.DB) *Engine { return &Engine{db: db} }

var dimensionColumns = map[domain.Dimension]string{
	domain.DimensionProvider:        "provider",
	domain.DimensionBillingAccount:  "billing_account_id",
	domain.DimensionSubAccount:      "sub_account_id",
	domain.DimensionServiceCategory: "service_category",
	domain.DimensionService:         "service_name",
	domain.DimensionResource:        "resource_id",
	domain.DimensionRegion:          "region_id",
	domain.DimensionSKU:             "sku_id",
	domain.DimensionChargeCategory:  "charge_category",
	domain.DimensionChargeFrequency: "charge_frequency",
	domain.DimensionPricingCategory: "pricing_category",
}

func measureColumn(m domain.Measure) string {
	switch m {
	case domain.MeasureBilled:
		return "billed_cost"
	case domain.MeasureList:
		return "list_cost"
	}
	return "effective_cost"
}

// latestTagsSQL holds the tags of the newest active record of each resource.
const latestTagsSQL = `(SELECT resource_id, max_by(tags, (charge_period_start, id)) AS tags
	FROM cost_record WHERE superseded_by_import IS NULL AND resource_id IS NOT NULL GROUP BY resource_id)`

// source is the table that a query reads: the daily rollup, or the daily
// parts of the cost records when the rollup cannot answer.
type source struct {
	from    string
	records bool
	tagCols map[string]string
}

// expr returns the SQL expression of a dimension in the source.
func (s source) expr(d domain.Dimension) string {
	key, isTag := d.TagKey()
	if !isTag {
		return dimensionColumns[d]
	}
	if s.records {
		return "tags[" + sqlString(key) + "]"
	}
	return s.tagCols[key]
}

// readSetting decodes the JSON value of a setting into dst. It reports false
// when the setting has no value.
func (e *Engine) readSetting(ctx context.Context, key string, dst any) (bool, error) {
	var text string
	err := e.db.QueryRowContext(ctx, "SELECT CAST(value AS VARCHAR) FROM setting WHERE key = ?", key).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(text), dst)
}

func (e *Engine) rollupKeys(ctx context.Context) ([]string, error) {
	var keys []string
	found, err := e.readSetting(ctx, RollupTagKeysSetting, &keys)
	if err != nil {
		return nil, fmt.Errorf("read the rollup tag keys: %w", err)
	}
	if !found {
		return []string{}, nil
	}
	return keys, nil
}

// source picks the rollup if it has every dimension of the query, and the
// cost records otherwise (section 5.3.3, rule 7). It ends at the data end
// date. Thus it does not read the parts of a long charge after that date yet
// (section 5.3.4, rule 3).
func (e *Engine) source(ctx context.Context, tagValues domain.TagValues, scope domain.Scope, dims ...domain.Dimension) (source, error) {
	keys, err := e.rollupKeys(ctx)
	if err != nil {
		return source{}, err
	}
	tagCols := make(map[string]string, len(keys))
	for i, k := range keys {
		tagCols[k] = fmt.Sprintf("tag_%d", i+1)
	}
	for _, f := range scope.Filters {
		dims = append(dims, f.Dimension)
	}
	useRecords := tagValues == domain.TagValuesLatest
	for _, d := range dims {
		if key, isTag := d.TagKey(); isTag && tagCols[key] == "" {
			useRecords = true
		}
	}
	src := partsSource(tagValues)
	if !useRecords {
		src = source{from: "daily_cost", tagCols: tagCols}
	}
	return e.untilEnd(ctx, src)
}

// untilEnd limits a source to the days up to the data end date.
func (e *Engine) untilEnd(ctx context.Context, src source) (source, error) {
	_, end, err := e.dataDates(ctx)
	if err != nil {
		return source{}, err
	}
	if end != nil {
		src.from = "(SELECT * FROM " + src.from + " WHERE charge_date <= CAST(" + sqlString(end.String()) + " AS DATE))"
	}
	return src, nil
}

// partsSource reads the daily parts of the active cost records.
func partsSource(tagValues domain.TagValues) source {
	if tagValues == domain.TagValuesLatest {
		return source{records: true, from: `(SELECT p.* REPLACE (COALESCE(l.tags, p.tags) AS tags)
			FROM cost_part p LEFT JOIN ` + latestTagsSQL + ` l ON p.resource_id = l.resource_id)`}
	}
	return source{records: true, from: "cost_part"}
}

// where collects the conditions of a query.
type where struct {
	conds []string
	args  []any
}

func (w *where) add(cond string, args ...any) {
	w.conds = append(w.conds, cond)
	w.args = append(w.args, args...)
}

func (w *where) scope(s source, sc domain.Scope) {
	for _, f := range sc.Filters {
		expr := s.expr(f.Dimension)
		var parts []string
		if len(f.Values) > 0 {
			parts = append(parts, expr+" IN ("+marks(len(f.Values))+")")
		}
		if f.Missing {
			parts = append(parts, expr+" IS NULL")
		}
		args := make([]any, len(f.Values))
		for i, v := range f.Values {
			args[i] = v
		}
		cond := "(" + strings.Join(parts, " OR ") + ")"
		if f.Exclude {
			// A record with no value has a NULL comparison, so COALESCE keeps it unless missing is set.
			cond = "NOT COALESCE(" + cond + ", false)"
		}
		w.add(cond, args...)
	}
	if len(sc.CostKinds) > 0 {
		args := make([]any, len(sc.CostKinds))
		for i, k := range sc.CostKinds {
			args[i] = string(k)
		}
		w.add("cost_kind IN ("+marks(len(args))+")", args...)
	}
	if len(sc.Currencies) > 0 {
		args := make([]any, len(sc.Currencies))
		for i, c := range sc.Currencies {
			args[i] = string(c)
		}
		w.add("currency IN ("+marks(len(args))+")", args...)
	}
}

// marks returns n comma-separated SQL placeholders.
func marks(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func periodCond(column string, p domain.Period) (string, []any) {
	return column + " BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)", []any{p.From.String(), p.To.String()}
}

func (w *where) period(p domain.Period) {
	cond, args := periodCond("charge_date", p)
	w.add(cond, args...)
}

func (w where) sql() string {
	if len(w.conds) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.conds, " AND ")
}

// timeline is the data end date and the settle window of the workspace (section 5.3.4).
type timeline struct {
	hasData   bool
	first     domain.Date
	end       domain.Date
	reference domain.Date
	settle    int
}

// provisional reports whether d is inside the settle window.
func (t timeline) provisional(d domain.Date) bool {
	return t.hasData && d.Compare(t.reference) > 0 && d.Compare(t.end) <= 0
}

// provisionalDays counts the days of p inside the settle window.
func (t timeline) provisionalDays(p domain.Period) int {
	if !t.hasData {
		return 0
	}
	from := maxDate(p.From, t.reference.AddDays(1))
	to := minDate(p.To, t.end)
	if from.Compare(to) > 0 {
		return 0
	}
	return from.DaysUntil(to) + 1
}

// settled is the part of p up to the reference date. It is empty when p
// starts after the reference date.
func (t timeline) settled(p domain.Period) domain.Period {
	if t.hasData && p.To.Compare(t.reference) > 0 {
		p.To = t.reference
	}
	return p
}

// referenceDate is the last settled day (section 5.3.4, rule 2). Data that
// ends on the last day of a month is a closed bill, so no day is provisional.
func referenceDate(end domain.Date, settle int) domain.Date {
	if end.AddDays(1).Time().Day() == 1 {
		return end
	}
	return end.AddDays(-settle)
}

func maxDate(a, b domain.Date) domain.Date {
	if a.Compare(b) > 0 {
		return a
	}
	return b
}

func minDate(a, b domain.Date) domain.Date {
	if a.Compare(b) < 0 {
		return a
	}
	return b
}

func (e *Engine) settleWindow(ctx context.Context) (int, error) {
	var days int
	found, err := e.readSetting(ctx, SettleWindowSetting, &days)
	if err != nil {
		return 0, fmt.Errorf("read the settle window: %w", err)
	}
	if !found {
		return DefaultSettleWindowDays, nil
	}
	return days, nil
}

// dataDates returns the first and the last charge date of the active
// records, or nil when there are none. A charge longer than one day counts
// with its first day only. Thus a monthly charge does not move the data end
// date into the future (section 5.3.4, rule 3).
func (e *Engine) dataDates(ctx context.Context) (*domain.Date, *domain.Date, error) {
	var first, end sql.NullTime
	err := e.db.QueryRowContext(ctx, "SELECT min(charge_date), max(charge_date) FROM cost_record WHERE superseded_by_import IS NULL").
		Scan(&first, &end)
	if err != nil {
		return nil, nil, fmt.Errorf("read the data end date: %w", err)
	}
	if !first.Valid || !end.Valid {
		return nil, nil, nil
	}
	f, l := domain.DateOf(first.Time), domain.DateOf(end.Time)
	return &f, &l, nil
}

func (e *Engine) timeline(ctx context.Context) (timeline, error) {
	settle, err := e.settleWindow(ctx)
	if err != nil {
		return timeline{}, err
	}
	first, end, err := e.dataDates(ctx)
	if err != nil {
		return timeline{}, err
	}
	t := timeline{settle: settle}
	if first != nil {
		t.hasData = true
		t.first, t.end = *first, *end
		t.reference = referenceDate(t.end, settle)
	}
	return t, nil
}

func (e *Engine) periodStatus(ctx context.Context, src source, scope domain.Scope, p domain.Period, tl timeline) (PeriodStatus, error) {
	var w where
	w.scope(src, scope)
	w.period(p)
	var days int
	if err := e.db.QueryRowContext(ctx, "SELECT count(DISTINCT charge_date) FROM "+src.from+w.sql(), w.args...).Scan(&days); err != nil {
		return PeriodStatus{}, fmt.Errorf("count days with data: %w", err)
	}
	st := PeriodStatus{Period: p, DayCount: p.Days(), DaysWithData: days, ProvisionalDays: tl.provisionalDays(p)}
	st.Partial = st.DaysWithData < st.DayCount || st.ProvisionalDays > 0
	return st, nil
}

// groupKey is the currency and the cost kind of a result group.
type groupKey struct {
	currency domain.Currency
	kind     domain.CostKind
}

func (g groupKey) costGroup() CostGroup { return CostGroup{Currency: g.currency, CostKind: g.kind} }

func (g groupKey) money(d domain.Decimal) domain.Money {
	return domain.Money{Amount: d, Currency: g.currency}
}

func compareGroups(a, b groupKey) int {
	if c := cmp.Compare(a.currency, b.currency); c != 0 {
		return c
	}
	kinds := domain.CostKind("").Values()
	return cmp.Compare(slices.Index(kinds, a.kind), slices.Index(kinds, b.kind))
}

func sortedGroups[V any](m map[groupKey]V) []groupKey {
	keys := make([]groupKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareGroups)
	return keys
}

// dimKey is the value of a dimension, or no value.
type dimKey struct {
	value   string
	missing bool
	// account is true for the total of a changed account (kindChanges). The value is then its billing account ID.
	account bool
}

func keyOf(v sql.NullString) dimKey { return dimKey{value: v.String, missing: !v.Valid} }

func (k dimKey) dimensionKey() DimensionKey {
	if k.missing {
		return DimensionKey{Kind: KeyMissing}
	}
	if k.account {
		return DimensionKey{Kind: KeyAccount, Value: k.value}
	}
	return DimensionKey{Kind: KeyValue, Value: k.value}
}

func otherKey(count int) DimensionKey { return DimensionKey{Kind: KeyOther, OtherCount: count} }

func validateScope(s domain.Scope) error {
	if err := s.Validate(); err != nil {
		return domain.Errorf(domain.KindInvalid, "Correct the scope and send the request again.", "%s", err.Error())
	}
	return nil
}

func validateDimension(d domain.Dimension) error {
	if err := d.Validate(); err != nil {
		return domain.Errorf(domain.KindInvalid, "Choose a different dimension.", "%s", err.Error())
	}
	return nil
}

func validateOptionalDimension(d domain.Dimension) error {
	if d == "" {
		return nil
	}
	return validateDimension(d)
}

func defaultMeasure(m domain.Measure) domain.Measure {
	if m == "" {
		return domain.MeasureEffective
	}
	return m
}

func defaultTagValues(t domain.TagValues) domain.TagValues {
	if t == "" {
		return domain.TagValuesAsCharged
	}
	return t
}

func normalizeOptions(o *QueryOptions) {
	o.Measure = defaultMeasure(o.Measure)
	o.TagValues = defaultTagValues(o.TagValues)
}

// sumSQL is the SQL sum of the measure, zero when no rows match.
func sumSQL(measure domain.Measure, filter string) string {
	agg := "SUM(" + measureColumn(measure) + ")"
	if filter != "" {
		agg += " FILTER (WHERE " + filter + ")"
	}
	return "CAST(COALESCE(" + agg + ", CAST(0 AS DECIMAL(38, 10))) AS VARCHAR)"
}

// sqlString quotes s as an SQL string literal.
func sqlString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
