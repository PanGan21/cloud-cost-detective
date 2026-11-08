package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Report is one row of the report table.
type Report struct {
	ID            string
	CreatedAt     time.Time
	Format        domain.ReportFormat
	Period        domain.Period
	ComparePeriod domain.Period
	Statuses      []domain.ReviewStatus
	Redacted      bool
	// AIText is true when the report has AI explanations.
	AIText bool
	// FindingCount is the length of the findings list of the snapshot. Reports and GetReport set it.
	FindingCount int
	// Snapshot is empty except in the result of GetReport.
	Snapshot json.RawMessage
}

const reportColumns = `id, created_at, format, CAST(period AS VARCHAR), CAST(compare_period AS VARCHAR),
	CAST(statuses AS VARCHAR), redacted, COALESCE(ai_text, false), COALESCE(json_array_length(snapshot, '$.findings'), 0)`

// CreateReport stores a new report.
func (s *Store) CreateReport(ctx context.Context, r Report) error {
	texts := make([]any, 0, 3)
	for _, v := range []any{r.Period, r.ComparePeriod, r.Statuses} {
		t, err := jsonText(v)
		if err != nil {
			return fmt.Errorf("save report: %w", err)
		}
		texts = append(texts, t)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO report (id, created_at, format, period, compare_period, statuses, redacted, snapshot, ai_text)
		VALUES (?, ?, ?, CAST(? AS JSON), CAST(? AS JSON), CAST(? AS JSON), ?, CAST(? AS JSON), ?)`,
		r.ID, r.CreatedAt, string(r.Format), texts[0], texts[1], texts[2], r.Redacted, string(r.Snapshot), r.AIText)
	if err != nil {
		return fmt.Errorf("save report: %w", err)
	}
	return nil
}

// Reports returns the reports that the user did not delete, newest first, with no snapshots.
func (s *Store) Reports(ctx context.Context) ([]Report, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+reportColumns+" FROM report WHERE deleted_at IS NULL ORDER BY created_at DESC, id")
	if err != nil {
		return nil, fmt.Errorf("list reports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Report{}
	for rows.Next() {
		r, err := scanReport(rows)
		if err != nil {
			return nil, fmt.Errorf("list reports: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetReport returns one report that the user did not delete, with its snapshot, or ErrNotFound.
func (s *Store) GetReport(ctx context.Context, id string) (Report, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+reportColumns+", CAST(snapshot AS VARCHAR) FROM report WHERE id = ? AND deleted_at IS NULL", id)
	var snapshot string
	r, err := scanReport(row, &snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return Report{}, fmt.Errorf("report %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Report{}, fmt.Errorf("read report %s: %w", id, err)
	}
	r.Snapshot = json.RawMessage(snapshot)
	return r, nil
}

func scanReport(r rowScanner, extra ...any) (Report, error) {
	var out Report
	var format, period, compare, statuses string
	var count int64
	dest := append([]any{&out.ID, &out.CreatedAt, &format, &period, &compare, &statuses, &out.Redacted, &out.AIText, &count}, extra...)
	if err := r.Scan(dest...); err != nil {
		return Report{}, err
	}
	out.Format, out.FindingCount = domain.ReportFormat(format), int(count)
	for _, x := range []struct {
		text string
		dst  any
	}{{period, &out.Period}, {compare, &out.ComparePeriod}, {statuses, &out.Statuses}} {
		if err := json.Unmarshal([]byte(x.text), x.dst); err != nil {
			return Report{}, err
		}
	}
	return out, nil
}

// purgeReportsSQL removes the deleted reports permanently.
const purgeReportsSQL = "DELETE FROM report WHERE deleted_at IS NOT NULL"

// DeleteReport marks a report as deleted at the time. The user can undo only
// the latest delete, so it first removes the reports of earlier deletes permanently.
func (s *Store) DeleteReport(ctx context.Context, id string, at time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, purgeReportsSQL); err != nil {
			return fmt.Errorf("delete report %s: %w", id, err)
		}
		res, err := tx.ExecContext(ctx, "UPDATE report SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL", at, id)
		if err != nil {
			return fmt.Errorf("delete report %s: %w", id, err)
		}
		return requireOne(res, "report", id)
	})
}

// RestoreReport undoes DeleteReport.
func (s *Store) RestoreReport(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var deleted bool
		err := tx.QueryRowContext(ctx, "SELECT deleted_at IS NOT NULL FROM report WHERE id = ?", id).Scan(&deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("report %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("restore report %s: %w", id, err)
		}
		if !deleted {
			return domain.Errorf(domain.KindConflict, "Nothing to do. You can restore only a deleted report.", "Report %s is not deleted.", id)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE report SET deleted_at = NULL WHERE id = ?", id); err != nil {
			return fmt.Errorf("restore report %s: %w", id, err)
		}
		return nil
	})
}

// PurgeDeletedReports removes the deleted reports permanently.
func (s *Store) PurgeDeletedReports(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, purgeReportsSQL); err != nil {
		return fmt.Errorf("remove deleted reports: %w", err)
	}
	return nil
}

// PseudonymKind is the kind of identifier that a pseudonym replaces.
type PseudonymKind string

const (
	PseudonymAccount  PseudonymKind = "account"
	PseudonymResource PseudonymKind = "resource"
	// PseudonymConnection replaces the name and the target of a connection in the question of the user (section 5.8.3).
	PseudonymConnection PseudonymKind = "connection"
)

// Pseudonyms returns the pseudonym of each value, for example "account-1". A
// value with no pseudonym gets the next free number, in the order of values.
// With save false, it does not store the new pseudonyms.
func (s *Store) Pseudonyms(ctx context.Context, kind PseudonymKind, values []string, save bool) (map[string]string, error) {
	s.pseudonymMu.Lock()
	defer s.pseudonymMu.Unlock()
	out := make(map[string]string, len(values))
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT real_value, pseudonym FROM pseudonym WHERE kind = ?", string(kind))
		if err != nil {
			return fmt.Errorf("read pseudonyms: %w", err)
		}
		known := map[string]string{}
		for rows.Next() {
			var real, pseudonym string
			if err := rows.Scan(&real, &pseudonym); err != nil {
				_ = rows.Close()
				return fmt.Errorf("read pseudonyms: %w", err)
			}
			known[real] = pseudonym
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return fmt.Errorf("read pseudonyms: %w", err)
		}
		// The next number follows the largest number in use. With no gaps, this is the count plus one.
		next := 1
		for _, p := range known {
			if n, err := strconv.Atoi(strings.TrimPrefix(p, string(kind)+"-")); err == nil && n >= next {
				next = n + 1
			}
		}
		for _, v := range values {
			if p, ok := known[v]; ok {
				out[v] = p
				continue
			}
			p := string(kind) + "-" + strconv.Itoa(next)
			next++
			known[v], out[v] = p, p
			if !save {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO pseudonym VALUES (?, ?, ?)", string(kind), v, p); err != nil {
				return fmt.Errorf("save pseudonym: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PseudonymTable returns the real value of each pseudonym in the table.
func (s *Store) PseudonymTable(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT pseudonym, real_value FROM pseudonym")
	if err != nil {
		return nil, fmt.Errorf("read pseudonyms: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var pseudonym, real string
		if err := rows.Scan(&pseudonym, &real); err != nil {
			return nil, fmt.Errorf("read pseudonyms: %w", err)
		}
		out[pseudonym] = real
	}
	return out, rows.Err()
}

// Identifiers are the identifiers that redaction replaces.
type Identifiers struct {
	// Accounts holds the billing account IDs and the sub-account IDs.
	Accounts []string
	// Resources holds the resource IDs.
	Resources []string
	// ResourceNames maps each resource name to a resource ID that has it.
	ResourceNames map[string]string
	// Connections holds the names and the targets of the connections. Identifiers does not set them.
	Connections []string
}

// Identifiers returns the account IDs, resource IDs, and resource names that a
// report can show. They come from these sources:
//   - all cost records, also the superseded ones
//   - the scopes of all findings, because a reviewed finding stays after the
//     deletion of its import
//   - the pseudonym map
//   - the aliases of the metrics and the inventory, and the AttachedTo values (section 5.7)
func (s *Store) Identifiers(ctx context.Context) (Identifiers, error) {
	out := Identifiers{ResourceNames: map[string]string{}}
	var err error
	if out.Accounts, err = s.identifierList(ctx, `SELECT billing_account_id FROM cost_record UNION
		SELECT sub_account_id FROM cost_record WHERE sub_account_id IS NOT NULL UNION
		SELECT real_value FROM pseudonym WHERE kind = 'account'`); err != nil {
		return Identifiers{}, err
	}
	// A linked alias gets the pseudonym of its billing resource, like a resource name, so it is not in this list.
	if out.Resources, err = s.identifierList(ctx, `SELECT * FROM (SELECT resource_id FROM cost_record WHERE resource_id IS NOT NULL UNION
		SELECT real_value FROM pseudonym WHERE kind = 'resource' UNION
		SELECT alias FROM resource_identity UNION SELECT alias FROM metric_sample UNION
		SELECT alias FROM inventory_record UNION SELECT attached_to FROM inventory_record WHERE attached_to IS NOT NULL)
		WHERE resource_id NOT IN (SELECT alias FROM resource_identity WHERE billing_resource_id IS NOT NULL AND alias <> billing_resource_id)`); err != nil {
		return Identifiers{}, err
	}
	if err := s.findingIdentifiers(ctx, &out); err != nil {
		return Identifiers{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT resource_name, min(resource_id) FROM cost_record
		WHERE resource_name IS NOT NULL AND resource_id IS NOT NULL GROUP BY resource_name`)
	if err != nil {
		return Identifiers{}, fmt.Errorf("read resource names: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			return Identifiers{}, fmt.Errorf("read resource names: %w", err)
		}
		out.ResourceNames[name] = id
	}
	if err := rows.Err(); err != nil {
		return Identifiers{}, fmt.Errorf("read resource names: %w", err)
	}
	return out, s.aliasNames(ctx, &out)
}

// aliasNames adds each linked alias with its billing resource ID, so that the alias gets the pseudonym of the resource.
func (s *Store) aliasNames(ctx context.Context, out *Identifiers) error {
	rows, err := s.db.QueryContext(ctx, `SELECT alias, min(billing_resource_id) FROM resource_identity
		WHERE billing_resource_id IS NOT NULL AND alias <> billing_resource_id GROUP BY alias`)
	if err != nil {
		return fmt.Errorf("read the links of the aliases: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var alias, id string
		if err := rows.Scan(&alias, &id); err != nil {
			return fmt.Errorf("read the links of the aliases: %w", err)
		}
		if _, ok := out.ResourceNames[alias]; !ok {
			out.ResourceNames[alias] = id
		}
	}
	return rows.Err()
}

func (s *Store) identifierList(ctx context.Context, query string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY 1")
	if err != nil {
		return nil, fmt.Errorf("read identifiers: %w", err)
	}
	out, err := scanStrings(rows)
	if err != nil {
		return nil, fmt.Errorf("read identifiers: %w", err)
	}
	return out, nil
}

// findingIdentifiers adds the account and resource values of the scopes of all findings.
func (s *Store) findingIdentifiers(ctx context.Context, out *Identifiers) error {
	rows, err := s.db.QueryContext(ctx, "SELECT CAST(scope AS VARCHAR) FROM finding")
	if err != nil {
		return fmt.Errorf("read the scopes of the findings: %w", err)
	}
	scopes, err := scanStrings(rows)
	if err != nil {
		return fmt.Errorf("read the scopes of the findings: %w", err)
	}
	for _, text := range scopes {
		var scope domain.Scope
		if err := json.Unmarshal([]byte(text), &scope); err != nil {
			return fmt.Errorf("read the scopes of the findings: %w", err)
		}
		for _, f := range scope.Filters {
			switch f.Dimension {
			case domain.DimensionBillingAccount, domain.DimensionSubAccount:
				out.Accounts = append(out.Accounts, f.Values...)
			case domain.DimensionResource:
				out.Resources = append(out.Resources, f.Values...)
			}
		}
	}
	return nil
}
