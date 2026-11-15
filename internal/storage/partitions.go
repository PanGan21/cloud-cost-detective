package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// HolderKind is the origin of the active records of a source partition (sections 5.1.7, 5.12.2, and 5.12.11).
type HolderKind string

const (
	HolderFile              HolderKind = "file"
	HolderBillingConnection HolderKind = "billing_connection"
	HolderQuickStart        HolderKind = "quick_start"
	// HolderConnection is a connection of milestone M6.
	HolderConnection HolderKind = "connection"
)

func (HolderKind) Values() []HolderKind {
	return []HolderKind{HolderFile, HolderBillingConnection, HolderQuickStart, HolderConnection}
}

// holderRank orders the kinds when a partition has records of more than one import. A billing connection comes
// first, because a fetch never replaces it.
var holderRank = map[HolderKind]int{HolderBillingConnection: 0, HolderQuickStart: 1, HolderFile: 2, HolderConnection: 3}

// Holder is another import with active records in a source partition of an import. The imports of the connection of
// the import itself do not count, because its fetches replace them.
type Holder struct {
	Kind HolderKind `json:"kind"`
	// Name is the name of the connection, or the source name of a file.
	Name         string `json:"name"`
	ConnectionID string `json:"connection_id,omitempty"`
	ImportID     string `json:"import_id"`
}

// Phrase names the holder in a sentence, for example "the connection AWS billing" or "the file billing-sep.csv".
func (h Holder) Phrase() string {
	switch h.Kind {
	case HolderFile:
		return "the file " + h.Name
	case HolderQuickStart:
		return "the quick start " + h.Name
	}
	return "the connection " + h.Name
}

// holderKindOf gives the kind of a holder. The imports of a deleted billing connection are the same as user files,
// so that a new connection of the account can replace them (section 5.12.2).
func holderKindOf(connectionID, connector string, live bool) HolderKind {
	switch {
	case connectionID == "":
		return HolderFile
	case billing.IsSource(connector):
		if !live {
			return HolderFile
		}
		return HolderBillingConnection
	case billing.IsQuickStart(connector):
		return HolderQuickStart
	}
	return HolderConnection
}

// partitionHolders returns the holder of each source partition of cond with active records of imports other than id
// and the imports of connectionID. A partition is in the map only when such records exist.
func partitionHolders(ctx context.Context, q queryer, id, connectionID string, cond string, args []any) (map[PartitionKey]Holder, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT c.provider, c.billing_account_id, c.billing_period_start, i.id, i.source_name,
			COALESCE(i.connection_id, ''), COALESCE(i.connector, ''), COALESCE(n.name, i.source_name),
			n.id IS NOT NULL AND n.deleted_at IS NULL
		FROM cost_record c JOIN import i ON i.id = c.import_id
		LEFT JOIN connection n ON n.id = i.connection_id
		WHERE c.superseded_by_import IS NULL AND c.import_id <> ? AND `+cond, append([]any{id}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("find the origins of the partitions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[PartitionKey]Holder{}
	for rows.Next() {
		var k PartitionKey
		var start time.Time
		var h Holder
		var connector, connName string
		var live bool
		if err := rows.Scan(&k.Provider, &k.BillingAccountID, &start, &h.ImportID, &h.Name, &h.ConnectionID, &connector, &connName, &live); err != nil {
			return nil, fmt.Errorf("find the origins of the partitions: %w", err)
		}
		if connectionID != "" && h.ConnectionID == connectionID {
			continue
		}
		k.BillingPeriodStart = domain.DateOf(start)
		h.Kind = holderKindOf(h.ConnectionID, connector, live)
		if h.Kind != HolderFile {
			h.Name = connName
		}
		if old, ok := out[k]; !ok || holderRank[h.Kind] < holderRank[old.Kind] ||
			holderRank[h.Kind] == holderRank[old.Kind] && h.ImportID < old.ImportID {
			out[k] = h
		}
	}
	return out, rows.Err()
}

// stagedHolders returns the holders of the partitions of the staged rows of an import.
func stagedHolders(ctx context.Context, q queryer, id, connectionID string) (map[PartitionKey]Holder, error) {
	cond := `(c.provider, c.billing_account_id, c.billing_period_start) IN (SELECT DISTINCT provider, billing_account_id,
		billing_period_start FROM staged_row WHERE import_id = ? AND result <> 'rejected')`
	return partitionHolders(ctx, q, id, connectionID, cond, []any{id})
}

// markHeld applies the partition rule of section 5.1.7 for the quick starts to a file of the user. Each row of a
// partition of a quick start is new, because the commit always replaces the totals.
func markHeld(ctx context.Context, q queryer, id string, holders map[PartitionKey]Holder) error {
	var fresh []PartitionKey
	for k, h := range holders {
		if h.Kind == HolderQuickStart {
			fresh = append(fresh, k)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	cond, args := partitionFilter("", fresh)
	query := "UPDATE staged_row SET result = 'new' WHERE import_id = ? AND result <> 'rejected' AND " + cond
	if _, err := q.ExecContext(ctx, query, append([]any{id}, args...)...); err != nil {
		return fmt.Errorf("mark the partitions of quick starts: %w", err)
	}
	return nil
}

// HeldByConnection reports whether p is a partition of a file of the user whose active records come from a billing
// connection. Such a partition is a conflict partition, also with no conflict row (section 5.1.7).
func (imp Import) HeldByConnection(p Partition) bool {
	return imp.Origin == nil && p.HeldBy != nil && p.HeldBy.Kind == HolderBillingConnection
}

// ConnectionPartitions returns the partitions of the import that HeldByConnection reports.
func (imp Import) ConnectionPartitions() []Partition {
	var out []Partition
	for _, p := range imp.Partitions {
		if imp.HeldByConnection(p) {
			out = append(out, p)
		}
	}
	return out
}

// NeedsChoice reports whether a commit of the import needs the conflict choice replace or skip.
func (imp Import) NeedsChoice() bool {
	return imp.RowsConflict > 0 || len(imp.ConnectionPartitions()) > 0
}

// ConflictDetail says why the import needs the conflict choice, for example "3 rows conflict with records in the
// workspace." or "September 2026 of account 111122223333 comes from the connection AWS billing."
func (imp Import) ConflictDetail() string {
	if imp.RowsConflict > 0 {
		return fmt.Sprintf("%d rows conflict with records in the workspace.", imp.RowsConflict)
	}
	if held := imp.ConnectionPartitions(); len(held) > 0 {
		p := held[0]
		return fmt.Sprintf("%s of account %s comes from the connection %s.", billing.MonthName(p.BillingPeriodStart.Time()),
			p.BillingAccountID, p.HeldBy.Name)
	}
	return ""
}

// importConnection returns the connection of an import, or "" for a file of the user.
func importConnection(ctx context.Context, q queryer, id string) (string, error) {
	var connectionID string
	err := q.QueryRowContext(ctx, "SELECT COALESCE(connection_id, '') FROM import WHERE id = ?", id).Scan(&connectionID)
	if err != nil {
		return "", fmt.Errorf("read the origin of import %s: %w", id, err)
	}
	return connectionID, nil
}

// PartitionTotal is the effective cost of the active records of a source partition in one currency.
type PartitionTotal struct {
	PartitionKey
	Currency domain.Currency
	Amount   domain.Decimal
}

// PartitionTotals returns the effective cost of the active records of the partitions for each currency.
func (s *Store) PartitionTotals(ctx context.Context, keys []PartitionKey) ([]PartitionTotal, error) {
	cond, args := partitionFilter("", keys)
	rows, err := s.db.QueryContext(ctx, `SELECT provider, billing_account_id, billing_period_start, currency,
			CAST(SUM(effective_cost) AS VARCHAR)
		FROM cost_record WHERE superseded_by_import IS NULL AND `+cond+` GROUP BY ALL ORDER BY ALL`, args...)
	if err != nil {
		return nil, fmt.Errorf("read the totals of the partitions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []PartitionTotal
	for rows.Next() {
		var t PartitionTotal
		var start time.Time
		var currency, amount string
		if err := rows.Scan(&t.Provider, &t.BillingAccountID, &start, &currency, &amount); err != nil {
			return nil, fmt.Errorf("read the totals of the partitions: %w", err)
		}
		if t.Amount, err = domain.ParseDecimal(amount); err != nil {
			return nil, fmt.Errorf("read the totals of the partitions: %w", err)
		}
		t.BillingPeriodStart, t.Currency = domain.DateOf(start), domain.Currency(currency)
		out = append(out, t)
	}
	return out, rows.Err()
}

// HeldMonth returns the holder of a source partition when another import than those of the connection has active
// records in it (section 5.12.11, rule 3).
func (s *Store) HeldMonth(ctx context.Context, connectionID string, key PartitionKey) (Holder, bool, error) {
	cond, args := partitionFilter("c.", []PartitionKey{key})
	holders, err := partitionHolders(ctx, s.db, "", connectionID, cond, args)
	if err != nil {
		return Holder{}, false, err
	}
	h, ok := holders[key]
	return h, ok, nil
}

// dropEarlierVersions keeps at most two imports of each month of a connection: the active import and the import
// that it replaced (section 5.12.2, "Earlier versions of a month"). It returns the IDs of the imports that it deleted.
// The caller deletes their archive copies after the transaction.
func dropEarlierVersions(ctx context.Context, tx *sql.Tx, imp Import) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT i.id FROM import i
		WHERE i.connection_id = ? AND i.id <> ? AND i.kind = 'billing' AND i.state = 'committed'
		  AND EXISTS (SELECT 1 FROM cost_record r WHERE r.import_id = i.id)
		  AND NOT EXISTS (SELECT 1 FROM cost_record r WHERE r.import_id = i.id AND r.superseded_by_import IS NULL)
		  AND NOT EXISTS (SELECT 1 FROM cost_record r JOIN cost_record y
		      ON y.import_id = r.superseded_by_import AND y.superseded_by_import IS NULL
		    WHERE r.import_id = i.id)
		ORDER BY i.created_at, i.id`, imp.Origin.ConnectionID, imp.ID)
	if err != nil {
		return nil, fmt.Errorf("find earlier versions of the months: %w", err)
	}
	ids, err := scanStrings(rows)
	if err != nil {
		return nil, fmt.Errorf("find earlier versions of the months: %w", err)
	}
	for _, id := range ids {
		// The records that id replaced move to the import that replaced id, so that a later deletion still restores them.
		_, err := tx.ExecContext(ctx, `UPDATE cost_record s SET superseded_by_import = x.next
			FROM (SELECT provider, billing_account_id, billing_period_start, ANY_VALUE(superseded_by_import) AS next
				FROM cost_record WHERE import_id = ? GROUP BY ALL) x
			WHERE s.superseded_by_import = ? AND s.provider = x.provider AND s.billing_account_id = x.billing_account_id
			  AND s.billing_period_start = x.billing_period_start`, id, id)
		if err != nil {
			return nil, fmt.Errorf("move the replaced records of import %s: %w", id, err)
		}
		if err := moveDropped(ctx, tx, id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM cost_record WHERE import_id = ?", id); err != nil {
			return nil, fmt.Errorf("delete the records of import %s: %w", id, err)
		}
		if _, err := moveImport(ctx, tx, id, domain.ImportDeleted, "Replaced by a later fetch"); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// moveDropped moves the records that import id replaced in a partition with no records of id, when no record of id
// is active in that billing period. They go to the import that replaced id in the billing period. id replaced them
// because the provider removed the partition from the month (section 5.12.2).
func moveDropped(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE cost_record s SET superseded_by_import = x.next
		FROM (SELECT billing_period_start, ANY_VALUE(superseded_by_import) AS next FROM cost_record WHERE import_id = ?
			GROUP BY billing_period_start HAVING count(*) = count(superseded_by_import)) x
		WHERE s.superseded_by_import = ? AND s.billing_period_start = x.billing_period_start
		  AND NOT EXISTS (SELECT 1 FROM cost_record r WHERE r.import_id = ? AND r.provider = s.provider
		    AND r.billing_account_id = s.billing_account_id AND r.billing_period_start = s.billing_period_start)`, id, id, id)
	if err != nil {
		return fmt.Errorf("move the records that import %s replaced: %w", id, err)
	}
	return nil
}

// removeArchives deletes the archive copies of imports.
func (s *Store) removeArchives(ids []string) error {
	for _, id := range ids {
		if err := os.RemoveAll(s.ImportArchiveDir(id)); err != nil {
			return fmt.Errorf("delete the archive of import %s: %w", id, err)
		}
	}
	return nil
}

// forgetEmptyMonths removes a month from the state of a billing or quick-start connection when a deletion leaves the
// partitions of the month with no active records. The month must come from an import of that connection that has
// one of these partitions. Thus the next fetch reads the month again (section 5.12.2, "Deletion of a fetch import").
// It runs after the deletion of the records of the deleted import. It returns the months that it removed, sorted.
func forgetEmptyMonths(ctx context.Context, tx *sql.Tx, affected []PartitionKey) ([]time.Time, error) {
	var empty []PartitionKey
	for _, key := range affected {
		cond, args := partitionFilter("", []PartitionKey{key})
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM cost_record WHERE superseded_by_import IS NULL AND "+cond+")",
			args...).Scan(&active); err != nil {
			return nil, fmt.Errorf("find empty months: %w", err)
		}
		if !active {
			empty = append(empty, key)
		}
	}
	if len(empty) == 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, connector, CAST(state AS VARCHAR) FROM connection WHERE state IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("read the connection states: %w", err)
	}
	type connState struct{ id, connector, state string }
	var list []connState
	for rows.Next() {
		var c connState
		if err := rows.Scan(&c.id, &c.connector, &c.state); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read the connection states: %w", err)
		}
		list = append(list, c)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("read the connection states: %w", err)
	}
	var forgotten []time.Time
	for _, c := range list {
		if !billing.IsSource(c.connector) && !billing.IsQuickStart(c.connector) {
			continue
		}
		months, err := forgetMonths(ctx, tx, c.id, c.state, empty)
		if err != nil {
			return nil, err
		}
		for _, m := range months {
			if !slices.ContainsFunc(forgotten, m.Equal) {
				forgotten = append(forgotten, m)
			}
		}
	}
	slices.SortFunc(forgotten, time.Time.Compare)
	return forgotten, nil
}

// forgetMonths removes from a stored state each month whose import has one of the empty partitions. It returns the
// removed months.
func forgetMonths(ctx context.Context, tx *sql.Tx, id, raw string, empty []PartitionKey) ([]time.Time, error) {
	state, err := billing.DecodeState(json.RawMessage(raw))
	if err != nil {
		return nil, err
	}
	var kept []billing.Item
	var gone []time.Time
	for _, it := range state.Months {
		emptied, err := monthEmptied(ctx, tx, it, empty)
		if err != nil {
			return nil, err
		}
		if !emptied {
			kept = append(kept, it)
			continue
		}
		m, err := time.Parse("2006-01", it.Month)
		if err != nil {
			return nil, fmt.Errorf("read the month %s of connection %s: %w", it.Month, id, err)
		}
		gone = append(gone, m)
	}
	if len(gone) == 0 {
		return nil, nil
	}
	state.Months = kept
	b, err := state.Encode()
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE connection SET state = CAST(? AS JSON) WHERE id = ?", string(b), id); err != nil {
		return nil, fmt.Errorf("save the state of connection %s: %w", id, err)
	}
	return gone, nil
}

// monthEmptied reports whether the import of a state item has a partition of the item month among the empty partitions.
func monthEmptied(ctx context.Context, tx *sql.Tx, it billing.Item, empty []PartitionKey) (bool, error) {
	if it.ImportID == "" {
		return false, nil
	}
	imp, err := getImport(ctx, tx, it.ImportID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, p := range imp.Partitions {
		if billing.MonthKey(p.BillingPeriodStart.Time()) == it.Month && slices.Contains(empty, p.PartitionKey) {
			return true, nil
		}
	}
	return false, nil
}
