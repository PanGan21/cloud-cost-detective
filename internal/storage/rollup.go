package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// defaultFrequencySQL is the charge frequency of a record with no value in the
// source and no recurring pattern.
const defaultFrequencySQL = "CASE WHEN charge_category = 'purchase' THEN 'one_time' ELSE 'usage_based' END"

// refreshDerived updates the values that depend on many records after a
// change to the partitions. These are the inferred charge frequencies of the
// affected accounts, then the daily rollup.
func refreshDerived(ctx context.Context, tx *sql.Tx, affected []PartitionKey) error {
	changed, err := inferRecurring(ctx, tx, accountsOf(affected))
	if err != nil {
		return err
	}
	for _, k := range changed {
		if !containsPartition(affected, k) {
			affected = append(affected, k)
		}
	}
	return rebuildRollup(ctx, tx, affected)
}

type account struct{ provider, id string }

func accountsOf(parts []PartitionKey) []account {
	var out []account
	for _, p := range parts {
		a := account{p.Provider, p.BillingAccountID}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

type seriesKey struct{ provider, account, service, sku string }

// inferRecurring sets the charge frequency of the active records with no
// source value in the accounts (section 5.3.4, rule 5). It returns the
// partitions where a value changed.
func inferRecurring(ctx context.Context, tx *sql.Tx, accounts []account) ([]PartitionKey, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	values := make([]string, len(accounts))
	args := make([]any, 0, 2*len(accounts))
	for i, a := range accounts {
		values[i] = "(?, ?)"
		args = append(args, a.provider, a.id)
	}
	accountCond := "(provider, billing_account_id) IN (SELECT * FROM (VALUES " + strings.Join(values, ", ") + "))"
	series, err := chargeSeries(ctx, tx, accountCond, args)
	if err != nil {
		return nil, err
	}
	recurring := "FALSE"
	var recArgs []any
	var keys []string
	for k, days := range series {
		if analytics.IsRecurring(days) {
			keys = append(keys, "(?, ?, ?, ?)")
			recArgs = append(recArgs, k.provider, k.account, k.service, k.sku)
		}
	}
	if len(keys) > 0 {
		recurring = "(provider, billing_account_id, service_name, COALESCE(sku_id, '')) IN (SELECT * FROM (VALUES " + strings.Join(keys, ", ") + "))"
	}
	expected := "CASE WHEN " + recurring + " THEN 'recurring' ELSE " + defaultFrequencySQL + " END"
	q := "UPDATE cost_record SET charge_frequency = " + expected +
		" WHERE superseded_by_import IS NULL AND charge_frequency_inferred AND " + accountCond +
		" AND charge_frequency <> " + expected +
		" RETURNING provider, billing_account_id, billing_period_start"
	all := append(append(append([]any{}, recArgs...), args...), recArgs...)
	rows, err := tx.QueryContext(ctx, q, all...)
	if err != nil {
		return nil, fmt.Errorf("infer recurring charges: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var changed []PartitionKey
	for rows.Next() {
		var k PartitionKey
		var start time.Time
		if err := rows.Scan(&k.Provider, &k.BillingAccountID, &start); err != nil {
			return nil, fmt.Errorf("infer recurring charges: %w", err)
		}
		k.BillingPeriodStart = domain.DateOf(start)
		if !containsPartition(changed, k) {
			changed = append(changed, k)
		}
	}
	return changed, rows.Err()
}

func chargeSeries(ctx context.Context, tx *sql.Tx, accountCond string, args []any) (map[seriesKey][]analytics.ChargeDay, error) {
	rows, err := tx.QueryContext(ctx, `SELECT provider, billing_account_id, service_name, COALESCE(sku_id, ''),
			charge_date, CAST(SUM(billed_cost) AS VARCHAR)
		FROM cost_record
		WHERE superseded_by_import IS NULL AND charge_frequency_inferred AND `+accountCond+`
		GROUP BY ALL ORDER BY ALL`, args...)
	if err != nil {
		return nil, fmt.Errorf("read charge series: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[seriesKey][]analytics.ChargeDay{}
	for rows.Next() {
		var k seriesKey
		var day time.Time
		var amount string
		if err := rows.Scan(&k.provider, &k.account, &k.service, &k.sku, &day, &amount); err != nil {
			return nil, fmt.Errorf("read charge series: %w", err)
		}
		d, err := domain.ParseDecimal(amount)
		if err != nil {
			return nil, fmt.Errorf("read charge series: %w", err)
		}
		out[k] = append(out[k], analytics.ChargeDay{Date: domain.DateOf(day), Amount: d})
	}
	return out, rows.Err()
}

// rebuildRollup writes the daily rollup rows of the partitions again. If the
// eight most used tag keys changed, it rebuilds the whole rollup, because
// the tag columns then have other keys.
func rebuildRollup(ctx context.Context, tx *sql.Tx, parts []PartitionKey) error {
	top, err := topTagKeys(ctx, tx)
	if err != nil {
		return err
	}
	stored, err := rollupTagKeys(ctx, tx)
	if err != nil {
		return err
	}
	cond, args := partitionFilter("", parts)
	keys := stored
	if !sameKeys(top, stored) {
		keys = top
		if err := putSetting(ctx, tx, analytics.RollupTagKeysSetting, keys); err != nil {
			return err
		}
		cond, args = "TRUE", nil
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM daily_cost WHERE "+cond, args...); err != nil {
		return fmt.Errorf("update daily totals: %w", err)
	}
	tagColumns := make([]string, analytics.RollupTagColumns)
	for i := range tagColumns {
		tagColumns[i] = "NULL"
		if i < len(keys) {
			tagColumns[i] = "tags[" + sqlString(keys[i]) + "]"
		}
	}
	q := `INSERT INTO daily_cost (` + rollupColumns + `)
		SELECT charge_date, provider, billing_account_id, sub_account_id, billing_period_start, service_category,
			service_name, resource_id, region_id, sku_id, charge_category, charge_frequency, pricing_category,
			cost_kind, currency, ` + strings.Join(tagColumns, ", ") + `,
			SUM(billed_cost), SUM(effective_cost), SUM(list_cost), SUM(consumed_quantity), consumed_unit, SUM(record_count),
			` + originKindSQL + `
		FROM cost_part LEFT JOIN (SELECT id AS origin_import, connector FROM import) ON origin_import = import_id
		WHERE ` + cond + ` GROUP BY ALL`
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("update daily totals: %w", err)
	}
	return nil
}

// rollupColumns are the columns of daily_cost in the order of the INSERT of rebuildRollup.
const rollupColumns = `charge_date, provider, billing_account_id, sub_account_id, billing_period_start, service_category,
	service_name, resource_id, region_id, sku_id, charge_category, charge_frequency, pricing_category, cost_kind, currency,
	tag_1, tag_2, tag_3, tag_4, tag_5, tag_6, tag_7, tag_8,
	billed_cost, effective_cost, list_cost, consumed_quantity, consumed_unit, record_count, origin_kind`

// originKindSQL is the origin kind of a record (section 5.4.2): totals for a record of a quick-start import, else line_items.
var originKindSQL = "CASE WHEN connector IN (" + sqlString(billing.AWSCostAPI) + ", " + sqlString(billing.AzureCostAPI) +
	") THEN '" + string(analytics.OriginTotals) + "' ELSE '" + string(analytics.OriginLineItems) + "' END"

func topTagKeys(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT k FROM (
			SELECT unnest(map_keys(tags)) AS k FROM cost_record WHERE superseded_by_import IS NULL)
		GROUP BY k ORDER BY count(*) DESC, k LIMIT ?`, analytics.RollupTagColumns)
	if err != nil {
		return nil, fmt.Errorf("find the most used tag keys: %w", err)
	}
	return scanStrings(rows)
}

func rollupTagKeys(ctx context.Context, q queryer) ([]string, error) {
	var text string
	err := q.QueryRowContext(ctx, "SELECT CAST(value AS VARCHAR) FROM setting WHERE key = ?", analytics.RollupTagKeysSetting).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the rollup tag keys: %w", err)
	}
	var keys []string
	if err := json.Unmarshal([]byte(text), &keys); err != nil {
		return nil, fmt.Errorf("read the rollup tag keys: %w", err)
	}
	return keys, nil
}

func sameKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, k := range a {
		if !slices.Contains(b, k) {
			return false
		}
	}
	return true
}

// sqlString quotes s as an SQL string literal.
func sqlString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
