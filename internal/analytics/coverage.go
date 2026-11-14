package analytics

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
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
	if err := e.coverageMetrics(ctx, &c); err != nil {
		return Coverage{}, err
	}
	if !tl.hasData {
		return c, nil
	}
	first, end, ref := tl.first, tl.end, tl.reference
	c.FirstDate, c.DataEndDate, c.ReferenceDate = &first, &end, &ref
	accounts, err := e.AccountDates(ctx)
	if err != nil {
		return Coverage{}, err
	}
	coverageDays(&c, tl, accounts)
	coverageAccounts(&c, accounts)
	steps := []func(context.Context, *Coverage, timeline) error{
		e.coverageCurrencies, e.coverageTimeZones, e.coverageTagKeys, e.coverageFlags,
	}
	for _, step := range steps {
		if err := step(ctx, &c, tl); err != nil {
			return Coverage{}, err
		}
	}
	return c, nil
}

// coverageDays finds the days with no data in any account, and counts the
// provisional days with data. The days with data are the charge dates of the
// records. Thus the parts of a monthly charge do not hide a day with no usage.
func coverageDays(c *Coverage, tl timeline, accounts []AccountDates) {
	var days []domain.Date
	for _, a := range accounts {
		days = append(days, a.Days...)
	}
	slices.SortFunc(days, domain.Date.Compare)
	days = slices.Compact(days)
	c.MissingDays = missingDays(days, tl.first, tl.end)
	for _, d := range days {
		if tl.provisional(d) {
			c.ProvisionalDays++
		}
	}
}

// missingDays returns the dates from first to last that are not in days. days must be in date order.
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

// coverageAccounts joins the currencies and the days with data of each billing account.
func coverageAccounts(c *Coverage, accounts []AccountDates) {
	var days [][]domain.Date
	for _, a := range accounts {
		n := len(c.Accounts)
		if n == 0 || c.Accounts[n-1].Provider != a.Provider || c.Accounts[n-1].BillingAccountID != a.BillingAccountID {
			c.Accounts = append(c.Accounts, AccountCoverage{Provider: a.Provider, BillingAccountID: a.BillingAccountID, Currencies: []domain.Currency{}, TotalsMonths: []string{}})
			days = append(days, nil)
		}
		last := &c.Accounts[len(c.Accounts)-1]
		last.Currencies = append(last.Currencies, a.Currency)
		for _, d := range a.TotalsDays {
			if m := d.Time().Format("2006-01"); !slices.Contains(last.TotalsMonths, m) {
				last.TotalsMonths = append(last.TotalsMonths, m)
			}
		}
		days[len(days)-1] = append(days[len(days)-1], a.Days...)
	}
	for i := range c.Accounts {
		d := days[i]
		slices.SortFunc(d, domain.Date.Compare)
		d = slices.Compact(d)
		c.Accounts[i].FirstDate, c.Accounts[i].LastDate = d[0], d[len(d)-1]
		c.Accounts[i].MissingDays = missingDays(d, d[0], d[len(d)-1])
		slices.Sort(c.Accounts[i].TotalsMonths)
	}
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

// AccountDates are the dates of the data of one billing account in one currency.
type AccountDates struct {
	Provider         string
	BillingAccountID string
	Currency         domain.Currency
	FirstDate        domain.Date
	DataEndDate      domain.Date
	ReferenceDate    domain.Date
	// Days are the days with data, sorted: the charge dates of the records. A long charge counts with its first day.
	Days []domain.Date
	// TotalsDays are the days with records of the origin kind totals, sorted (section 5.4.2, "Origin kind").
	TotalsDays []domain.Date
}

// AccountDates returns the dates of each account and currency, sorted by
// account and currency. It uses the rules of the workspace (section 5.3.4).
// The data end date is the newest charge date of a record, where a long charge
// counts with its first day. The reference date follows the closed-month rule.
// Coverage and detection both use it, so they agree on the days with data.
func (e *Engine) AccountDates(ctx context.Context) ([]AccountDates, error) {
	settle, err := e.settleWindow(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := e.db.QueryContext(ctx, `SELECT DISTINCT provider, billing_account_id, currency, charge_date
		FROM cost_record WHERE superseded_by_import IS NULL ORDER BY ALL`)
	if err != nil {
		return nil, fmt.Errorf("read the days with data of each account: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AccountDates
	for rows.Next() {
		var a AccountDates
		var currency string
		var day time.Time
		if err := rows.Scan(&a.Provider, &a.BillingAccountID, &currency, &day); err != nil {
			return nil, fmt.Errorf("read the days with data of each account: %w", err)
		}
		a.Currency = domain.Currency(currency)
		if n := len(out); n == 0 || out[n-1].Provider != a.Provider || out[n-1].BillingAccountID != a.BillingAccountID || out[n-1].Currency != a.Currency {
			out = append(out, a)
		}
		last := &out[len(out)-1]
		last.Days = append(last.Days, domain.DateOf(day))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the days with data of each account: %w", err)
	}
	for i := range out {
		a := &out[i]
		a.FirstDate, a.DataEndDate = a.Days[0], a.Days[len(a.Days)-1]
		a.ReferenceDate = referenceDate(a.DataEndDate, settle)
	}
	return out, e.addTotalsDays(ctx, out)
}

// addTotalsDays gives each account its days with records of a quick start.
func (e *Engine) addTotalsDays(ctx context.Context, accounts []AccountDates) error {
	rows, err := e.db.QueryContext(ctx, `SELECT DISTINCT provider, billing_account_id, currency, charge_date
		FROM daily_cost WHERE origin_kind = ? ORDER BY ALL`, string(OriginTotals))
	if err != nil {
		return fmt.Errorf("read the days of the quick starts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var provider, account, currency string
		var day time.Time
		if err := rows.Scan(&provider, &account, &currency, &day); err != nil {
			return fmt.Errorf("read the days of the quick starts: %w", err)
		}
		for i := range accounts {
			if a := &accounts[i]; a.Provider == provider && a.BillingAccountID == account && a.Currency == domain.Currency(currency) {
				a.TotalsDays = append(a.TotalsDays, domain.DateOf(day))
			}
		}
	}
	return rows.Err()
}

// CurrencyOrder sorts currencies like the coverage: the main currency, the one
// with the most cost, first. A currency that the coverage does not list comes
// last, in alphabetical order.
func (c Coverage) CurrencyOrder() func(a, b domain.Currency) int {
	position := func(x domain.Currency) int {
		if i := slices.IndexFunc(c.Currencies, func(cc CurrencyCoverage) bool { return cc.Currency == x }); i >= 0 {
			return i
		}
		return len(c.Currencies)
	}
	return func(a, b domain.Currency) int {
		return cmp.Or(cmp.Compare(position(a), position(b)), cmp.Compare(a, b))
	}
}
