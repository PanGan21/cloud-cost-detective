package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// RuleTables are the tables of the YAML rule sandbox (section 5.11.4), in the order that WriteRuleTables writes them.
var RuleTables = []string{"daily_cost", "rollup_tag_keys", "account_dates", "metric_daily"}

// WriteRuleTables writes a Parquet file <table>.parquet for each of RuleTables to a new folder
// <workspace>/.rules-<random>/ and returns the folder. The caller deletes it. daily_cost has the rows of each account
// and currency up to its own reference date, so a rule never sees a provisional day. ref is the reference date of the
// workspace, the last day of metric_daily.
func (s *Store) WriteRuleTables(ctx context.Context, accounts []analytics.AccountDates, ref domain.Date) (string, error) {
	dir, err := os.MkdirTemp(s.dir, ".rules-")
	if err != nil {
		return "", fmt.Errorf("make the folder of the rule tables: %w", err)
	}
	if err := s.writeRuleTables(ctx, dir, accounts, ref); err != nil {
		return "", errors.Join(err, os.RemoveAll(dir))
	}
	return dir, nil
}

func (s *Store) writeRuleTables(ctx context.Context, dir string, accounts []analytics.AccountDates, ref domain.Date) error {
	keys, err := rollupTagKeys(ctx, s.db)
	if err != nil {
		return err
	}
	accountsSQL, accountArgs := accountDatesSQL(accounts)
	keysSQL, keyArgs := tagKeysSQL(keys)
	metricsSQL, metricArgs := analytics.MetricDailyRows(ref)
	queries := map[string]struct {
		q    string
		args []any
	}{
		"daily_cost": {`SELECT d.* FROM daily_cost d WHERE EXISTS (SELECT 1 FROM (` + accountsSQL + `) a
			WHERE a.provider = d.provider AND a.billing_account_id = d.billing_account_id AND a.currency = d.currency
				AND d.charge_date <= a.reference_date)`, accountArgs},
		"rollup_tag_keys": {keysSQL, keyArgs},
		"account_dates":   {accountsSQL, accountArgs},
		"metric_daily":    {metricsSQL, metricArgs},
	}
	for _, table := range RuleTables {
		q := queries[table]
		path := filepath.Join(dir, table+".parquet")
		if _, err := s.db.ExecContext(ctx, "COPY ("+q.q+") TO "+sqlString(path)+" (FORMAT parquet)", q.args...); err != nil {
			return fmt.Errorf("write the rule table %s: %w", table, err)
		}
	}
	return nil
}

// accountDatesSQL selects the account_dates rows: an empty typed row set, then one row for each account and currency.
func accountDatesSQL(accounts []analytics.AccountDates) (string, []any) {
	q := `SELECT CAST(NULL AS VARCHAR) AS provider, CAST(NULL AS VARCHAR) AS billing_account_id, CAST(NULL AS VARCHAR) AS currency,
		CAST(NULL AS DATE) AS first_date, CAST(NULL AS DATE) AS data_end_date, CAST(NULL AS DATE) AS reference_date WHERE false`
	var args []any
	for _, a := range accounts {
		q += ` UNION ALL SELECT ?, ?, ?, CAST(? AS DATE), CAST(? AS DATE), CAST(? AS DATE)`
		args = append(args, a.Provider, a.BillingAccountID, string(a.Currency), a.FirstDate.String(), a.DataEndDate.String(),
			a.ReferenceDate.String())
	}
	return q, args
}

// tagKeysSQL selects the rollup_tag_keys rows: the slot of each tag column and its tag key.
func tagKeysSQL(keys []string) (string, []any) {
	q := `SELECT CAST(NULL AS INTEGER) AS slot, CAST(NULL AS VARCHAR) AS tag_key WHERE false`
	var args []any
	for i, k := range keys {
		q += ` UNION ALL SELECT CAST(? AS INTEGER), ?`
		args = append(args, i+1, k)
	}
	return q, args
}
