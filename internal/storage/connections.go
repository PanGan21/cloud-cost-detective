package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Connection is one row of the connection table (section 6).
type Connection struct {
	ID            string
	Connector     string
	Name          string
	Config        json.RawMessage
	IntervalHours int
	// TestResult is the stored test as JSON, or nil before a test and after a change.
	TestResult json.RawMessage
	TestedAt   *time.Time
	// FetchedTo is the exclusive end of the newest committed period, or nil before the first fetch.
	FetchedTo *time.Time
	State     json.RawMessage
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}

// ErrNameTaken is the error of a connection name that a connection that is not deleted has.
var ErrNameTaken = errors.New("a connection that is not deleted has this name")

const connectionColumns = `id, connector, name, CAST(config AS VARCHAR), interval_hours, CAST(test_result AS VARCHAR), tested_at,
	fetched_to, CAST(state AS VARCHAR), created_at, updated_at, deleted_at`

func scanConnection(r rowScanner) (Connection, error) {
	var c Connection
	var config string
	var test, state sql.NullString
	var tested, fetched, deleted sql.NullTime
	if err := r.Scan(&c.ID, &c.Connector, &c.Name, &config, &c.IntervalHours, &test, &tested, &fetched, &state,
		&c.CreatedAt, &c.UpdatedAt, &deleted); err != nil {
		return Connection{}, err
	}
	c.Config = json.RawMessage(config)
	if test.Valid {
		c.TestResult = json.RawMessage(test.String)
	}
	if state.Valid {
		c.State = json.RawMessage(state.String)
	}
	c.TestedAt, c.FetchedTo, c.DeletedAt = timePtr(tested), timePtr(fetched), timePtr(deleted)
	return c, nil
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func rawText(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// nameTaken reports whether a connection that is not deleted, other than id, has the name. The comparison ignores case.
func nameTaken(ctx context.Context, q queryer, name, id string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM connection WHERE lower(name) = lower(?) AND id <> ? AND deleted_at IS NULL", name, id).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("check the connection name: %w", err)
	}
	return n > 0, nil
}

// CreateConnection writes a new connection. It returns ErrNameTaken when the name is in use.
func (s *Store) CreateConnection(ctx context.Context, c Connection) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if taken, err := nameTaken(ctx, tx, c.Name, c.ID); err != nil || taken {
			return errors.Join(err, takenErr(taken))
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO connection (id, connector, name, config, interval_hours, created_at, updated_at)
			VALUES (?, ?, ?, CAST(? AS JSON), ?, ?, ?)`,
			c.ID, c.Connector, c.Name, string(c.Config), c.IntervalHours, c.CreatedAt.UTC(), c.CreatedAt.UTC())
		if err != nil {
			return fmt.Errorf("save connection: %w", err)
		}
		return nil
	})
}

func takenErr(taken bool) error {
	if taken {
		return ErrNameTaken
	}
	return nil
}

// UpdateConnection replaces the name, the config, and the interval of a connection that is not deleted.
// With clearTest, it also deletes the stored test result. It returns ErrNameTaken when the name is in use.
func (s *Store) UpdateConnection(ctx context.Context, c Connection, clearTest bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if taken, err := nameTaken(ctx, tx, c.Name, c.ID); err != nil || taken {
			return errors.Join(err, takenErr(taken))
		}
		q := "UPDATE connection SET name = ?, config = CAST(? AS JSON), interval_hours = ?, updated_at = ?"
		if clearTest {
			q += ", test_result = NULL, tested_at = NULL"
		}
		res, err := tx.ExecContext(ctx, q+" WHERE id = ? AND deleted_at IS NULL", c.Name, string(c.Config), c.IntervalHours, c.UpdatedAt.UTC(), c.ID)
		if err != nil {
			return fmt.Errorf("save connection %s: %w", c.ID, err)
		}
		return requireOne(res, "connection", c.ID)
	})
}

// GetConnection returns one connection, also a deleted one. It returns ErrNotFound if it does not exist.
func (s *Store) GetConnection(ctx context.Context, id string) (Connection, error) {
	c, err := scanConnection(s.db.QueryRowContext(ctx, "SELECT "+connectionColumns+" FROM connection WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Connection{}, fmt.Errorf("connection %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Connection{}, fmt.Errorf("read connection %s: %w", id, err)
	}
	return c, nil
}

// ListConnections returns the connections that are not deleted, the oldest first. With deleted, it also returns the deleted connections.
func (s *Store) ListConnections(ctx context.Context, deleted bool) ([]Connection, error) {
	q := "SELECT " + connectionColumns + " FROM connection"
	if !deleted {
		q += " WHERE deleted_at IS NULL"
	}
	rows, err := s.db.QueryContext(ctx, q+" ORDER BY created_at, id")
	if err != nil {
		return nil, fmt.Errorf("list connections: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("list connections: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetConnectionTest stores the result and the time of a test, but only when the connection did not change after
// the test read it: its updated_at must still be updatedAt. stored is false for a changed or deleted connection.
func (s *Store) SetConnectionTest(ctx context.Context, id string, result json.RawMessage, at, updatedAt time.Time) (stored bool, err error) {
	res, err := s.db.ExecContext(ctx, `UPDATE connection SET test_result = CAST(? AS JSON), tested_at = ?
		WHERE id = ? AND deleted_at IS NULL AND updated_at = ?`, string(result), at.UTC(), id, updatedAt.UTC())
	if err != nil {
		return false, fmt.Errorf("save the test of connection %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("save the test of connection %s: %w", id, err)
	}
	return n == 1, nil
}

// ClearConnectionTest deletes the stored test after a change at the time at, for example of the secret.
func (s *Store) ClearConnectionTest(ctx context.Context, id string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, "UPDATE connection SET test_result = NULL, tested_at = NULL, updated_at = ? WHERE id = ? AND deleted_at IS NULL",
		at.UTC(), id)
	if err != nil {
		return fmt.Errorf("clear the test of connection %s: %w", id, err)
	}
	return requireOne(res, "connection", id)
}

// SetFetchState stores fetched_to and the connector state of a connection in one transaction (section 5.9.3, step 5).
func (s *Store) SetFetchState(ctx context.Context, id string, fetchedTo time.Time, state json.RawMessage) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE connection SET fetched_to = ?, state = CAST(? AS JSON) WHERE id = ?", fetchedTo.UTC(), rawText(state), id)
		if err != nil {
			return fmt.Errorf("save the fetch state of connection %s: %w", id, err)
		}
		return requireOne(res, "connection", id)
	})
}

// DeleteConnection marks a connection as deleted at the time.
func (s *Store) DeleteConnection(ctx context.Context, id string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, "UPDATE connection SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL", at.UTC(), id)
	if err != nil {
		return fmt.Errorf("delete connection %s: %w", id, err)
	}
	return requireOne(res, "connection", id)
}

// RestoreConnection undoes DeleteConnection. It returns ErrNameTaken when a connection that is not deleted has the name.
func (s *Store) RestoreConnection(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		c, err := scanConnection(tx.QueryRowContext(ctx, "SELECT "+connectionColumns+" FROM connection WHERE id = ?", id))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("connection %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("restore connection %s: %w", id, err)
		}
		if c.DeletedAt == nil {
			return domain.Errorf(domain.KindConflict, "Nothing to do. You can restore only a deleted connection.", "This connection is not deleted.")
		}
		if taken, err := nameTaken(ctx, tx, c.Name, id); err != nil || taken {
			return errors.Join(err, takenErr(taken))
		}
		if _, err := tx.ExecContext(ctx, "UPDATE connection SET deleted_at = NULL WHERE id = ?", id); err != nil {
			return fmt.Errorf("restore connection %s: %w", id, err)
		}
		return nil
	})
}

// DeletedConnectionIDs returns the IDs of the deleted connections.
func (s *Store) DeletedConnectionIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM connection WHERE deleted_at IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list deleted connections: %w", err)
	}
	return scanStrings(rows)
}

// PurgeConnections removes connections and their fetch rows permanently. Their imports stay.
func (s *Store) PurgeConnections(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM fetch_run WHERE connection_id IN ("+marks+")", args...); err != nil {
			return fmt.Errorf("remove fetch rows: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM connection WHERE id IN ("+marks+")", args...); err != nil {
			return fmt.Errorf("remove connections: %w", err)
		}
		return nil
	})
}

// FetchRun is one row of the fetch_run table (section 6).
type FetchRun struct {
	ID           string
	ConnectionID string
	JobID        string
	Trigger      string
	StartedAt    time.Time
	FinishedAt   *time.Time
	Status       domain.JobStatus
	PeriodFrom   *time.Time
	PeriodTo     *time.Time
	ImportIDs    []string
	// Rows has the new rows of each kind.
	Rows  map[domain.ImportKind]int64
	Notes []string
	Error *JobError
}

const fetchRunColumns = `id, connection_id, job_id, "trigger", started_at, finished_at, status, period_from, period_to,
	CAST(import_ids AS VARCHAR), CAST("rows" AS VARCHAR), CAST(notes AS VARCHAR), CAST(error AS VARCHAR)`

func scanFetchRun(r rowScanner) (FetchRun, error) {
	var f FetchRun
	var status, importIDs, rows, notes string
	var finished, from, to sql.NullTime
	var fetchErr sql.NullString
	if err := r.Scan(&f.ID, &f.ConnectionID, &f.JobID, &f.Trigger, &f.StartedAt, &finished, &status, &from, &to,
		&importIDs, &rows, &notes, &fetchErr); err != nil {
		return FetchRun{}, err
	}
	f.Status = domain.JobStatus(status)
	f.FinishedAt, f.PeriodFrom, f.PeriodTo = timePtr(finished), timePtr(from), timePtr(to)
	for _, v := range []struct {
		src string
		dst any
	}{{importIDs, &f.ImportIDs}, {rows, &f.Rows}, {notes, &f.Notes}} {
		if err := json.Unmarshal([]byte(v.src), v.dst); err != nil {
			return FetchRun{}, fmt.Errorf("read fetch %s: %w", f.ID, err)
		}
	}
	if fetchErr.Valid {
		if err := json.Unmarshal([]byte(fetchErr.String), &f.Error); err != nil {
			return FetchRun{}, fmt.Errorf("read fetch %s: %w", f.ID, err)
		}
	}
	return f, nil
}

// SaveFetchRun writes a fetch row, as a new row or over the row with the same ID.
func (s *Store) SaveFetchRun(ctx context.Context, f FetchRun) error {
	if f.ImportIDs == nil {
		f.ImportIDs = []string{}
	}
	if f.Rows == nil {
		f.Rows = map[domain.ImportKind]int64{}
	}
	if f.Notes == nil {
		f.Notes = []string{}
	}
	values := make([]any, 4)
	for i, v := range []any{f.ImportIDs, f.Rows, f.Notes, f.Error} {
		text, err := jsonText(v)
		if err != nil {
			return fmt.Errorf("save fetch %s: %w", f.ID, err)
		}
		values[i] = text
	}
	if f.Error == nil {
		values[3] = nil
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM fetch_run WHERE id = ?", f.ID); err != nil {
			return fmt.Errorf("save fetch %s: %w", f.ID, err)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO fetch_run VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?,
			CAST(? AS JSON), CAST(? AS JSON), CAST(? AS JSON), CAST(? AS JSON))`,
			f.ID, f.ConnectionID, f.JobID, f.Trigger, f.StartedAt.UTC(), timeValue(f.FinishedAt), string(f.Status),
			timeValue(f.PeriodFrom), timeValue(f.PeriodTo), values[0], values[1], values[2], values[3])
		if err != nil {
			return fmt.Errorf("save fetch %s: %w", f.ID, err)
		}
		return nil
	})
}

// GetFetchRun returns one fetch row, or ErrNotFound.
func (s *Store) GetFetchRun(ctx context.Context, id string) (FetchRun, error) {
	f, err := scanFetchRun(s.db.QueryRowContext(ctx, "SELECT "+fetchRunColumns+" FROM fetch_run WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return FetchRun{}, fmt.Errorf("fetch %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return FetchRun{}, fmt.Errorf("read fetch %s: %w", id, err)
	}
	return f, nil
}

// ListFetchRuns returns up to limit fetch rows of a connection, the newest first.
func (s *Store) ListFetchRuns(ctx context.Context, connectionID string, limit int) ([]FetchRun, error) {
	return s.fetchRuns(ctx, "SELECT "+fetchRunColumns+" FROM fetch_run WHERE connection_id = ? ORDER BY started_at DESC, id LIMIT ?", connectionID, limit)
}

// FetchRunOfImport returns the ID and the start time of the fetch of a connection that made the import.
// ok is false when no fetch row has the import, for example after the permanent delete of the connection.
func (s *Store) FetchRunOfImport(ctx context.Context, connectionID, importID string) (id string, startedAt time.Time, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id, started_at FROM fetch_run
		WHERE connection_id = ? AND list_contains(from_json(import_ids, '["VARCHAR"]'), ?)
		ORDER BY started_at DESC, id LIMIT 1`, connectionID, importID).Scan(&id, &startedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("read the fetch of import %s: %w", importID, err)
	}
	return id, startedAt.UTC(), true, nil
}

// LastFetchRuns returns the newest fetch row of each connection that has one.
func (s *Store) LastFetchRuns(ctx context.Context) (map[string]FetchRun, error) {
	list, err := s.fetchRuns(ctx, "SELECT "+fetchRunColumns+` FROM fetch_run
		QUALIFY row_number() OVER (PARTITION BY connection_id ORDER BY started_at DESC, id) = 1`)
	if err != nil {
		return nil, err
	}
	out := make(map[string]FetchRun, len(list))
	for _, f := range list {
		out[f.ConnectionID] = f
	}
	return out, nil
}

func (s *Store) fetchRuns(ctx context.Context, q string, args ...any) ([]FetchRun, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list fetches: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []FetchRun{}
	for rows.Next() {
		f, err := scanFetchRun(rows)
		if err != nil {
			return nil, fmt.Errorf("list fetches: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FailInterruptedFetches marks as failed the fetches that ran when the process stopped, like FailInterruptedJobs.
func (s *Store) FailInterruptedFetches(ctx context.Context) error {
	text, err := jsonText(JobError{Title: "Interrupted", Detail: "ccd stopped before the fetch was done.", Fix: "Fetch again."})
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE fetch_run SET status = 'failed', finished_at = ?, error = CAST(? AS JSON)
		WHERE status IN ('queued', 'running')`, time.Now().UTC(), text)
	if err != nil {
		return fmt.Errorf("mark interrupted fetches as failed: %w", err)
	}
	return nil
}
