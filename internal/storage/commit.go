package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Progress receives the percent done and the current step of a long operation.
type Progress func(percent int, message string)

// CommitImport writes the staged rows of an import in the committing state
// and updates the daily rollup, in one transaction (section 5.1, step 8).
// It compares the rows with the active records again, because other imports
// can have changed them since the validation. If the import has conflicts,
// choice must be replace or skip.
func (s *Store) CommitImport(ctx context.Context, id string, choice domain.ConflictChoice, progress Progress) error {
	return s.inMatchTx(ctx, func(tx *sql.Tx) error {
		imp, err := getImport(ctx, tx, id)
		if err != nil {
			return err
		}
		if imp.State != domain.ImportCommitting {
			return domain.Errorf(domain.KindConflict, stateFix(imp.State), "Import %s is %s, not committing.", id, imp.State)
		}
		if imp.Kind != domain.KindBilling {
			if err := commitObservations(ctx, tx, imp, progress); err != nil {
				return err
			}
			return finishCommit(ctx, tx, id)
		}
		progress(10, "Comparing rows with the workspace")
		parts, counts, err := compare(ctx, tx, id)
		if err != nil {
			return err
		}
		replaced := conflictPartitions(parts)
		if len(replaced) > 0 && choice != domain.ConflictReplace && choice != domain.ConflictSkip {
			return domain.Errorf(domain.KindInvalid, "Commit again with the conflict choice replace or skip.",
				"%d rows conflict with records in the workspace.", counts.rowsConflict)
		}
		if choice != domain.ConflictReplace {
			replaced = nil
		}
		progress(30, "Writing cost records")
		if err := supersede(ctx, tx, id, replaced); err != nil {
			return err
		}
		if err := insertRecords(ctx, tx, id, replaced); err != nil {
			return err
		}
		progress(60, "Updating daily totals")
		keys := make([]PartitionKey, len(parts))
		for i := range parts {
			keys[i] = parts[i].PartitionKey
			parts[i].Replaced = containsPartition(replaced, parts[i].PartitionKey)
		}
		if err := refreshDerived(ctx, tx, keys); err != nil {
			return err
		}
		progress(90, "Finishing the import")
		if err := saveCommit(ctx, tx, imp, parts, choice); err != nil {
			return err
		}
		if err := rematch(ctx, tx); err != nil {
			return err
		}
		return finishCommit(ctx, tx, id)
	})
}

func finishCommit(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := moveImport(ctx, tx, id, domain.ImportCommitted, ""); err != nil {
		return err
	}
	return deleteStaged(ctx, tx, id)
}

func conflictPartitions(parts []Partition) []PartitionKey {
	var out []PartitionKey
	for _, p := range parts {
		if p.RowsConflict > 0 {
			out = append(out, p.PartitionKey)
		}
	}
	return out
}

func containsPartition(keys []PartitionKey, k PartitionKey) bool {
	for _, x := range keys {
		if x.Provider == k.Provider && x.BillingAccountID == k.BillingAccountID && x.BillingPeriodStart.Compare(k.BillingPeriodStart) == 0 {
			return true
		}
	}
	return false
}

// supersede marks the active records of other imports in the replaced partitions as superseded by import id.
func supersede(ctx context.Context, tx *sql.Tx, id string, replaced []PartitionKey) error {
	if len(replaced) == 0 {
		return nil
	}
	cond, args := partitionFilter("", replaced)
	q := "UPDATE cost_record SET superseded_by_import = ? WHERE superseded_by_import IS NULL AND import_id <> ? AND " + cond
	if _, err := tx.ExecContext(ctx, q, append([]any{id, id}, args...)...); err != nil {
		return fmt.Errorf("replace partitions: %w", err)
	}
	return nil
}

// insertRecords adds the new rows, and all rows of the replaced partitions.
// A record with no charge frequency in the source gets a default value here
// and the recurring inference later.
func insertRecords(ctx context.Context, tx *sql.Tx, id string, replaced []PartitionKey) error {
	cond, args := partitionFilter("s.", replaced)
	q := `INSERT INTO cost_record
		SELECT s.import_id || '-' || s.ordinal, s.import_id, s.source_file, s.source_row, s.row_key, s.row_fingerprint,
			s.line_item_id, s.occurrence, NULL, s.provider, s.billing_account_id, s.sub_account_id,
			s.billing_period_start, s.charge_period_start, s.charge_period_end, s.charge_date, s.last_charge_date,
			s.source_time_zone, s.service_category, s.service_name, s.resource_id, s.resource_name, s.region_id,
			s.sku_id, s.sku_price_id, s.pricing_category, s.consumed_quantity, s.consumed_unit, s.charge_category,
			COALESCE(s.charge_frequency, ` + defaultFrequencySQL + `), s.charge_frequency IS NULL,
			s.cost_kind, s.billed_cost, s.effective_cost, s.list_cost, s.currency, s.tags, s.tags_raw,
			s.missing_fields, s.spread
		FROM staged_row s
		WHERE s.import_id = ? AND (s.result = 'new' OR (s.result IN ('duplicate', 'conflict') AND ` + cond + `))`
	if _, err := tx.ExecContext(ctx, q, append([]any{id}, args...)...); err != nil {
		return fmt.Errorf("write cost records: %w", err)
	}
	return nil
}

func saveCommit(ctx context.Context, tx *sql.Tx, imp Import, parts []Partition, choice domain.ConflictChoice) error {
	c := countRows(parts)
	partsText, err := jsonText(parts)
	if err != nil {
		return err
	}
	var storedChoice any
	if c.rowsConflict > 0 {
		storedChoice = string(choice)
	}
	_, err = tx.ExecContext(ctx, `UPDATE import SET rows_new = ?, rows_duplicate = ?, rows_conflict = ?,
		partitions = CAST(? AS JSON), conflict_choice = ? WHERE id = ?`,
		c.rowsNew, c.rowsDuplicate, c.rowsConflict, partsText, storedChoice, imp.ID)
	if err != nil {
		return fmt.Errorf("save commit of import %s: %w", imp.ID, err)
	}
	return nil
}

// DeleteImport deletes the records of a committed import and makes the
// records that it superseded active again. It also rebuilds the daily rollup
// of the affected partitions. It does this in one transaction (section 5.1.7).
// The deletion of a metrics or an inventory import deletes only its own
// samples or records. Then the aliases are linked again (section 5.1.10).
func (s *Store) DeleteImport(ctx context.Context, id string, progress Progress) error {
	return s.inMatchTx(ctx, func(tx *sql.Tx) error {
		imp, err := moveImport(ctx, tx, id, domain.ImportDeleted, "user deleted the import")
		if err != nil {
			return err
		}
		if table := observationTable(imp.Kind); table != "" {
			progress(30, "Deleting rows")
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE import_id = ?", id); err != nil {
				return fmt.Errorf("delete rows of import %s: %w", id, err)
			}
			progress(80, "Matching resources")
			return rematch(ctx, tx)
		}
		progress(10, "Finding the affected partitions")
		affected, err := queryPartitions(ctx, tx, `SELECT DISTINCT provider, billing_account_id, billing_period_start
			FROM cost_record WHERE import_id = ? OR superseded_by_import = ?`, id, id)
		if err != nil {
			return err
		}
		progress(30, "Restoring replaced records")
		if err := restoreSuperseded(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM cost_record WHERE import_id = ?", id); err != nil {
			return fmt.Errorf("delete records of import %s: %w", id, err)
		}
		progress(60, "Updating daily totals")
		if err := refreshDerived(ctx, tx, affected); err != nil {
			return err
		}
		return rematch(ctx, tx)
	})
}

// restoreSuperseded returns the records that import id superseded to their
// state before import id. In a partition where a later import superseded
// the records of import id, that later import now supersedes them.
// Elsewhere they become active again.
func restoreSuperseded(ctx context.Context, tx *sql.Tx, id string) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT provider, billing_account_id, billing_period_start, superseded_by_import
		FROM cost_record WHERE import_id = ? AND superseded_by_import IS NOT NULL`, id)
	if err != nil {
		return fmt.Errorf("find later replacements: %w", err)
	}
	type next struct {
		key PartitionKey
		by  string
	}
	var later []next
	for rows.Next() {
		var n next
		var start time.Time
		if err := rows.Scan(&n.key.Provider, &n.key.BillingAccountID, &start, &n.by); err != nil {
			_ = rows.Close()
			return fmt.Errorf("find later replacements: %w", err)
		}
		n.key.BillingPeriodStart = domain.DateOf(start)
		later = append(later, n)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("find later replacements: %w", err)
	}
	for _, n := range later {
		cond, args := partitionFilter("", []PartitionKey{n.key})
		q := "UPDATE cost_record SET superseded_by_import = ? WHERE superseded_by_import = ? AND " + cond
		if _, err := tx.ExecContext(ctx, q, append([]any{n.by, id}, args...)...); err != nil {
			return fmt.Errorf("restore replaced records: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE cost_record SET superseded_by_import = NULL WHERE superseded_by_import = ?", id); err != nil {
		return fmt.Errorf("restore replaced records: %w", err)
	}
	return nil
}

func queryPartitions(ctx context.Context, q queryer, query string, args ...any) ([]PartitionKey, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("find partitions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []PartitionKey
	for rows.Next() {
		var k PartitionKey
		var start time.Time
		if err := rows.Scan(&k.Provider, &k.BillingAccountID, &start); err != nil {
			return nil, fmt.Errorf("find partitions: %w", err)
		}
		k.BillingPeriodStart = domain.DateOf(start)
		out = append(out, k)
	}
	return out, rows.Err()
}
