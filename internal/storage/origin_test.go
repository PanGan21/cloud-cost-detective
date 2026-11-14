package storage

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 10 gives each existing row of the daily rollup the origin kind line_items and keeps its values.
func TestOriginKindMigrationKeepsTheRollup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), DatabaseFile)
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	all, err := migrations()
	if err != nil || len(all) < 10 {
		t.Fatalf("got %d migrations, %v", len(all), err)
	}
	if err := runMigrations(ctx, db, path, all[:9]); err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO daily_cost (charge_date, provider, billing_account_id, billing_period_start, service_name,
		charge_category, charge_frequency, cost_kind, currency, tag_1, billed_cost, effective_cost, record_count)
		VALUES (DATE '2026-09-02', 'AWS', '222', DATE '2026-09-01', 'Compute', 'usage', 'usage_based', 'actual', 'USD', 'web', 5, 5, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := runMigrations(ctx, db, path, all); err != nil {
		t.Fatal(err)
	}
	var got string
	err = db.QueryRowContext(ctx, `SELECT string_agg(billing_account_id || ' ' || tag_1 || ' ' || origin_kind || ' ' || CAST(effective_cost AS VARCHAR))
		FROM daily_cost`).Scan(&got)
	if err != nil || got != "222 web line_items 5.0000000000" {
		t.Fatalf("got %q, %v", got, err)
	}
}
