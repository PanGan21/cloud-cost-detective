package analytics

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Coverage describes the data of the workspace: dates, accounts, currencies,
// time zones, and the part of the cost with resource IDs and tags (section 5.3.2).
func (e *Engine) Coverage(ctx context.Context) (Coverage, error) {
	tl, err := e.timeline(ctx)
	if err != nil {
		return Coverage{}, err
	}
	keys, err := e.rollupKeys(ctx)
	if err != nil {
		return Coverage{}, err
	}
	c := Coverage{
		Empty: !tl.hasData, SettleWindowDays: tl.settle, MissingDays: []domain.Date{}, Accounts: []AccountCoverage{},
		Currencies: []CurrencyCoverage{}, TimeZones: []string{}, TagKeys: []string{}, RollupTagKeys: keys,
	}
	if !tl.hasData {
		return c, nil
	}
	first, end, ref := tl.first, tl.end, tl.reference
	c.FirstDate, c.DataEndDate, c.ReferenceDate = &first, &end, &ref
	steps := []func(context.Context, *Coverage, timeline) error{
		e.coverageDays, e.coverageAccounts, e.coverageCurrencies, e.coverageTimeZones, e.coverageTagKeys, e.coverageFlags,
	}
	for _, step := range steps {
		if err := step(ctx, &c, tl); err != nil {
			return Coverage{}, err
		}
	}
	return c, nil
}

func (e *Engine) coverageDays(ctx context.Context, c *Coverage, tl timeline) error {
	rows, err := e.db.QueryContext(ctx, "SELECT DISTINCT charge_date FROM daily_cost ORDER BY 1")
	if err != nil {
		return fmt.Errorf("read days with data: %w", err)
	}
	days, err := scanDates(rows)
	if err != nil {
		return fmt.Errorf("read days with data: %w", err)
	}
	c.MissingDays = missingDays(days, tl.first, tl.end)
	for _, d := range days {
		if tl.provisional(d) {
			c.ProvisionalDays++
		}
	}
	return nil
}

// missingDays returns the dates from first to last that are not in days. Days must be sorted.
func missingDays(days []domain.Date, first, last domain.Date) []domain.Date {
	out := []domain.Date{}
	i := 0
	for d := first; d.Compare(last) <= 0; d = d.AddDays(1) {
		for i < len(days) && days[i].Compare(d) < 0 {
			i++
		}
		if i == len(days) || days[i].Compare(d) != 0 {
			out = append(out, d)
		}
	}
	return out
}

func (e *Engine) coverageAccounts(ctx context.Context, c *Coverage, _ timeline) error {
	rows, err := e.db.QueryContext(ctx, `SELECT provider, billing_account_id, charge_date, string_agg(DISTINCT currency, ',' ORDER BY currency)
		FROM daily_cost GROUP BY ALL ORDER BY provider, billing_account_id, charge_date`)
	if err != nil {
		return fmt.Errorf("read account coverage: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var days []domain.Date
	var current *AccountCoverage
	finish := func() {
		if current != nil {
			current.FirstDate, current.LastDate = days[0], days[len(days)-1]
			current.MissingDays = missingDays(days, days[0], days[len(days)-1])
			c.Accounts = append(c.Accounts, *current)
		}
	}
	for rows.Next() {
		var provider, account, currencies string
		var day time.Time
		if err := rows.Scan(&provider, &account, &day, &currencies); err != nil {
			return fmt.Errorf("read account coverage: %w", err)
		}
		if current == nil || current.Provider != provider || current.BillingAccountID != account {
			finish()
			current = &AccountCoverage{Provider: provider, BillingAccountID: account, Currencies: []domain.Currency{}}
			days = nil
		}
		days = append(days, domain.DateOf(day))
		for _, cur := range strings.Split(currencies, ",") {
			if !slices.Contains(current.Currencies, domain.Currency(cur)) {
				current.Currencies = append(current.Currencies, domain.Currency(cur))
			}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read account coverage: %w", err)
	}
	finish()
	for i := range c.Accounts {
		slices.Sort(c.Accounts[i].Currencies)
	}
	return nil
}

// coverageCurrencies calculates, for each currency, the part of the cost with
// a resource ID and with each rollup tag key. The parts use absolute amounts
// of effective cost, so credits do not cancel costs.
func (e *Engine) coverageCurrencies(ctx context.Context, c *Coverage, _ timeline) error {
	tagCols := ""
	for _, k := range c.RollupTagKeys {
		tagCols += ", CAST(SUM(abs(effective_cost)) FILTER (WHERE tags[" + sqlString(k) + "] IS NOT NULL) AS VARCHAR)"
	}
	rows, err := e.db.QueryContext(ctx, `SELECT currency,
			CAST(SUM(effective_cost) FILTER (WHERE cost_kind = 'actual') AS VARCHAR),
			CAST(SUM(abs(effective_cost)) AS VARCHAR),
			CAST(SUM(abs(effective_cost)) FILTER (WHERE resource_id IS NOT NULL) AS VARCHAR)`+tagCols+`
		FROM cost_record WHERE superseded_by_import IS NULL GROUP BY currency`)
	if err != nil {
		return fmt.Errorf("read currency coverage: %w", err)
	}
	defer func() { _ = rows.Close() }()
	type entry struct {
		coverage CurrencyCoverage
		actual   domain.Decimal
	}
	var entries []entry
	for rows.Next() {
		texts := make([]*string, 4+len(c.RollupTagKeys))
		dest := make([]any, len(texts))
		for i := range texts {
			dest[i] = &texts[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return fmt.Errorf("read currency coverage: %w", err)
		}
		values := make([]domain.Decimal, len(texts))
		for i := 1; i < len(texts); i++ {
			values[i] = zero()
			if texts[i] != nil {
				v, err := parseDecimal(*texts[i])
				if err != nil {
					return err
				}
				values[i] = v
			}
		}
		total := values[2]
		cc := CurrencyCoverage{Currency: domain.Currency(*texts[0]), ResourceIDShare: share(values[3], total), TagShares: []TagShare{}}
		for i, k := range c.RollupTagKeys {
			cc.TagShares = append(cc.TagShares, TagShare{Key: k, Share: share(values[4+i], total)})
		}
		slices.SortStableFunc(cc.TagShares, func(a, b TagShare) int { return b.Share.Cmp(&a.Share.Decimal) })
		entries = append(entries, entry{coverage: cc, actual: values[1]})
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read currency coverage: %w", err)
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if r := b.actual.Cmp(&a.actual.Decimal); r != 0 {
			return r
		}
		return cmp.Compare(a.coverage.Currency, b.coverage.Currency)
	})
	for _, en := range entries {
		c.Currencies = append(c.Currencies, en.coverage)
	}
	return nil
}

func share(part, total domain.Decimal) domain.Decimal {
	if total.IsZero() {
		return zero()
	}
	return quotient(part, total)
}

func (e *Engine) coverageTimeZones(ctx context.Context, c *Coverage, _ timeline) error {
	rows, err := e.db.QueryContext(ctx, "SELECT DISTINCT source_time_zone FROM cost_record WHERE superseded_by_import IS NULL ORDER BY 1")
	if err != nil {
		return fmt.Errorf("read time zones: %w", err)
	}
	zones, err := scanStrings(rows)
	if err != nil {
		return fmt.Errorf("read time zones: %w", err)
	}
	c.TimeZones = zones
	return nil
}

func (e *Engine) coverageTagKeys(ctx context.Context, c *Coverage, _ timeline) error {
	rows, err := e.db.QueryContext(ctx, `SELECT k FROM (
			SELECT unnest(map_keys(tags)) AS k FROM cost_record WHERE superseded_by_import IS NULL)
		GROUP BY k ORDER BY count(*) DESC, k`)
	if err != nil {
		return fmt.Errorf("read tag keys: %w", err)
	}
	keys, err := scanStrings(rows)
	if err != nil {
		return fmt.Errorf("read tag keys: %w", err)
	}
	c.TagKeys = keys
	return nil
}

func (e *Engine) coverageFlags(ctx context.Context, c *Coverage, _ timeline) error {
	err := e.db.QueryRowContext(ctx, `SELECT
			count(*) FILTER (WHERE charge_category = 'purchase' AND list_contains(missing_fields, 'EffectiveCost')) > 0,
			count(*) > 0 AND count(*) FILTER (WHERE NOT list_contains(missing_fields, 'EffectiveCost')) = 0
		FROM cost_record WHERE superseded_by_import IS NULL`).Scan(&c.PurchasesNotSpread, &c.EffectiveCostMissing)
	if err != nil {
		return fmt.Errorf("read coverage flags: %w", err)
	}
	return nil
}

func scanStrings(rows *sql.Rows) ([]string, error) {
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanDates(rows *sql.Rows) ([]domain.Date, error) {
	defer func() { _ = rows.Close() }()
	var out []domain.Date
	for rows.Next() {
		var t time.Time
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, domain.DateOf(t))
	}
	return out, rows.Err()
}
