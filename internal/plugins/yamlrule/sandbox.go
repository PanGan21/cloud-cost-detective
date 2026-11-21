package yamlrule

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// sandbox is the separate in-memory DuckDB database of the YAML rules of one analysis run (section 5.11.4). It
// holds only the rule tables. External access is off, and the configuration is locked.
type sandbox struct {
	db *sql.DB
	// conn is the only connection. A new connection would run the SET of storage.Open, which the lock refuses.
	conn *sql.Conn
	// pol is the policy of the statement checks. The first compile makes it.
	pol *policy
}

// lockStatements make the sandbox. They run in this order, after the load of the tables.
var lockStatements = []string{
	"SET threads = 2",
	"SET memory_limit = '1GB'",
	"SET temp_directory = ''",
	// A fixed folder keeps the home folder of the user out of the settings.
	"SET home_directory = '/nonexistent'",
	"SET secret_directory = '/nonexistent'",
	"SET autoinstall_known_extensions = false",
	"SET autoload_known_extensions = false",
	"SET enable_external_access = false",
	"SET lock_configuration = true",
}

// emptyTables are the rule tables with no rows. The validation prepares the query on them, before any data exists.
// They have the columns and the types of the Parquet copies of storage.WriteRuleTables.
var emptyTables = []string{
	`CREATE TABLE daily_cost (
		charge_date DATE, provider VARCHAR, billing_account_id VARCHAR, sub_account_id VARCHAR, billing_period_start DATE,
		service_category VARCHAR, service_name VARCHAR, resource_id VARCHAR, region_id VARCHAR, sku_id VARCHAR,
		charge_category VARCHAR, charge_frequency VARCHAR, pricing_category VARCHAR, cost_kind VARCHAR, currency VARCHAR,
		tag_1 VARCHAR, tag_2 VARCHAR, tag_3 VARCHAR, tag_4 VARCHAR, tag_5 VARCHAR, tag_6 VARCHAR, tag_7 VARCHAR, tag_8 VARCHAR,
		billed_cost DECIMAL(38, 10), effective_cost DECIMAL(38, 10), list_cost DECIMAL(38, 10),
		consumed_quantity DECIMAL(38, 10), consumed_unit VARCHAR, record_count BIGINT, origin_kind VARCHAR)`,
	`CREATE TABLE rollup_tag_keys (slot INTEGER, tag_key VARCHAR)`,
	`CREATE TABLE account_dates (provider VARCHAR, billing_account_id VARCHAR, currency VARCHAR, first_date DATE,
		data_end_date DATE, reference_date DATE)`,
	`CREATE TABLE metric_daily (billing_resource_id VARCHAR, metric_name VARCHAR, day DATE, unit VARCHAR, samples BIGINT,
		average DOUBLE, p95 DOUBLE, maximum DOUBLE)`,
}

// openEmpty opens a sandbox with the empty rule tables.
func openEmpty(ctx context.Context) (*sandbox, error) {
	return open(ctx, emptyTables)
}

// openFiles opens a sandbox with the rule tables of the Parquet files in dir.
func openFiles(ctx context.Context, dir string) (*sandbox, error) {
	load := make([]string, len(storage.RuleTables))
	for i, t := range storage.RuleTables {
		path := filepath.Join(dir, t+".parquet")
		load[i] = "CREATE TABLE " + t + " AS FROM read_parquet(" + sqlString(path) + ")"
	}
	return open(ctx, load)
}

func open(ctx context.Context, load []string) (*sandbox, error) {
	db, err := storage.Open(ctx, "")
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the rule sandbox: %w", err), db.Close())
	}
	s := &sandbox{db: db, conn: conn}
	for _, q := range append(load, lockStatements...) {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return nil, errors.Join(fmt.Errorf("make the rule sandbox: %w", err), s.close())
		}
	}
	return s, nil
}

func (s *sandbox) close() error {
	return errors.Join(s.conn.Close(), s.db.Close())
}

// sqlString quotes s as an SQL string literal.
func sqlString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
