package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Import is one row of the import table.
type Import struct {
	ID               string
	Kind             domain.ImportKind
	SourceName       string
	Fingerprint      string
	InputMethod      domain.InputMethod
	MappingProfileID string
	// Mapping is the accepted mapping, or in the received state the proposed one.
	Mapping        *domain.Mapping
	SourceTimeZone string
	State          domain.ImportState
	CreatedAt      time.Time
	RowsNew        int64
	RowsDuplicate  int64
	RowsConflict   int64
	RowsRejected   int64
	ConflictChoice domain.ConflictChoice
	Partitions     []Partition
	Currencies     []domain.Currency
	Files          []SourceFile
	Columns        []SourceColumn
	PreviewRows    [][]string
	Validation     *Validation
	ChargePeriod   *domain.Period
	// Origin is the connection of a fetch, or nil for a file of the user.
	Origin *ImportOrigin
}

// ImportOrigin is the connection whose fetch made an import (section 6). It stays after the permanent delete of
// the connection, so that the tie order of the origin rule does not change (section 5.1.8).
type ImportOrigin struct {
	ConnectionID string
	Connector    string
	// ConnectionAddedAt is the time when the user added the connection.
	ConnectionAddedAt time.Time
}

// SourceFile is one file of an import. Stored is the file name in the archive folder of the import.
type SourceFile struct {
	Name      string `json:"name"`
	Stored    string `json:"stored"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

// SourceColumn is one source column with up to 3 sample values.
type SourceColumn struct {
	Name    string   `json:"name"`
	Samples []string `json:"samples"`
}

// PartitionKey identifies a source partition.
type PartitionKey struct {
	Provider           string      `json:"provider"`
	BillingAccountID   string      `json:"billing_account_id"`
	BillingPeriodStart domain.Date `json:"billing_period_start"`
}

// Partition is a source partition of an import with its row counts.
type Partition struct {
	PartitionKey
	RowsNew       int64 `json:"rows_new"`
	RowsDuplicate int64 `json:"rows_duplicate"`
	RowsConflict  int64 `json:"rows_conflict"`
	ActiveRecords int64 `json:"active_records"`
	Replaced      bool  `json:"replaced"`
	// HeldBy is the import with other active records in the partition, or nil (section 5.12.2).
	HeldBy *Holder `json:"held_by,omitempty"`
}

// Validation is the stored validation summary of an import.
type Validation struct {
	RowsReady  int64             `json:"rows_ready"`
	Problems   []Problem         `json:"problems"`
	Currencies []domain.Currency `json:"currencies"`
}

// Problem is one kind of validation problem with its rows.
type Problem struct {
	Code     domain.ProblemCode  `json:"code"`
	Level    domain.ProblemLevel `json:"level"`
	Field    domain.BillingField `json:"field,omitempty"`
	Message  string              `json:"message"`
	RowCount int64               `json:"row_count"`
	Examples []ProblemExample    `json:"examples"`
	// DecimalHint is the decimal separator that the bad amounts seem to use, if any.
	DecimalHint string `json:"decimal_hint,omitempty"`
	// CheckDate is the day of the validation of a charge_date_future problem, as YYYY-MM-DD.
	CheckDate string `json:"check_date,omitempty"`
}

// ProblemExample is one source row with a problem. A billing row has a charge date, a service, and a cost. A metric
// sample has a resource, a time, a metric, a metric value, and a unit. An inventory record has a resource, a resource
// type, a state, and an observation time.
type ProblemExample struct {
	SourceFile   string `json:"source_file,omitempty"`
	SourceRow    int64  `json:"source_row"`
	Value        string `json:"value,omitempty"`
	ChargeDate   string `json:"charge_date,omitempty"`
	Service      string `json:"service,omitempty"`
	Cost         string `json:"cost,omitempty"`
	Resource     string `json:"resource,omitempty"`
	Time         string `json:"time,omitempty"`
	Metric       string `json:"metric,omitempty"`
	MetricValue  string `json:"metric_value,omitempty"`
	Unit         string `json:"unit,omitempty"`
	ResourceType string `json:"resource_type,omitempty"`
	State        string `json:"state,omitempty"`
	ObservedAt   string `json:"observed_at,omitempty"`
}

// ImportEvent is one state change of an import.
type ImportEvent struct {
	At        time.Time
	FromState domain.ImportState
	ToState   domain.ImportState
	Note      string
}

// ImportTotal is the effective cost of the active records of an import in one currency and cost kind.
type ImportTotal struct {
	Currency domain.Currency
	CostKind domain.CostKind
	Amount   domain.Decimal
}

const importColumns = `id, kind, source_name, fingerprint, input_method, COALESCE(mapping_profile_id, ''),
	CAST(mapping AS VARCHAR), COALESCE(source_time_zone, ''), state, created_at,
	rows_new, rows_duplicate, rows_conflict, rows_rejected, COALESCE(conflict_choice, ''),
	CAST(partitions AS VARCHAR), CAST(to_json(currency_set) AS VARCHAR), CAST(files AS VARCHAR),
	CAST(columns AS VARCHAR), CAST(preview_rows AS VARCHAR), CAST(validation AS VARCHAR),
	charge_period_from, charge_period_to, COALESCE(connection_id, ''), COALESCE(connector, ''), connection_added_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanImport(r rowScanner) (Import, error) {
	var (
		imp                                 Import
		mapping, partitions, currencies     sql.NullString
		files, columns, preview, validation sql.NullString
		from, to                            sql.NullTime
		inputMethod, state, conflictChoice  string
		kind                                string
		connectionID, connector             string
		connectionAddedAt                   sql.NullTime
	)
	err := r.Scan(&imp.ID, &kind, &imp.SourceName, &imp.Fingerprint, &inputMethod, &imp.MappingProfileID,
		&mapping, &imp.SourceTimeZone, &state, &imp.CreatedAt,
		&imp.RowsNew, &imp.RowsDuplicate, &imp.RowsConflict, &imp.RowsRejected, &conflictChoice,
		&partitions, &currencies, &files, &columns, &preview, &validation, &from, &to,
		&connectionID, &connector, &connectionAddedAt)
	if err != nil {
		return Import{}, err
	}
	imp.Kind = domain.ImportKind(kind)
	imp.InputMethod = domain.InputMethod(inputMethod)
	imp.State = domain.ImportState(state)
	imp.ConflictChoice = domain.ConflictChoice(conflictChoice)
	imp.Partitions = []Partition{}
	imp.Currencies = []domain.Currency{}
	for _, f := range []struct {
		src sql.NullString
		dst any
	}{
		{mapping, &imp.Mapping}, {partitions, &imp.Partitions}, {currencies, &imp.Currencies},
		{files, &imp.Files}, {columns, &imp.Columns}, {preview, &imp.PreviewRows}, {validation, &imp.Validation},
	} {
		if !f.src.Valid {
			continue
		}
		if err := json.Unmarshal([]byte(f.src.String), f.dst); err != nil {
			return Import{}, fmt.Errorf("read import %s: %w", imp.ID, err)
		}
	}
	if from.Valid && to.Valid {
		p := domain.Period{From: domain.DateOf(from.Time), To: domain.DateOf(to.Time)}
		imp.ChargePeriod = &p
	}
	if connectionID != "" {
		imp.Origin = &ImportOrigin{ConnectionID: connectionID, Connector: connector, ConnectionAddedAt: connectionAddedAt.Time}
	}
	return imp, nil
}

func jsonText(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// CreateImport writes a new import in the received state.
func (s *Store) CreateImport(ctx context.Context, imp Import) error {
	mapping, err := jsonText(imp.Mapping)
	if err != nil {
		return fmt.Errorf("save import: %w", err)
	}
	files, err := jsonText(imp.Files)
	if err != nil {
		return fmt.Errorf("save import: %w", err)
	}
	columns, err := jsonText(imp.Columns)
	if err != nil {
		return fmt.Errorf("save import: %w", err)
	}
	preview, err := jsonText(imp.PreviewRows)
	if err != nil {
		return fmt.Errorf("save import: %w", err)
	}
	var connectionID, connector, addedAt any
	if o := imp.Origin; o != nil {
		connectionID, connector, addedAt = o.ConnectionID, o.Connector, o.ConnectionAddedAt.UTC()
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO import (id, source_name, fingerprint, kind, input_method,
			mapping_profile_id, mapping, source_time_zone, state, created_at, files, columns, preview_rows,
			connection_id, connector, connection_added_at)
			VALUES (?, ?, ?, ?, ?, ?, CAST(? AS JSON), ?, ?, ?, CAST(? AS JSON), CAST(? AS JSON), CAST(? AS JSON), ?, ?, ?)`,
			imp.ID, imp.SourceName, imp.Fingerprint, string(kindOrBilling(imp.Kind)), string(imp.InputMethod), nullString(imp.MappingProfileID),
			mapping, nullString(imp.SourceTimeZone), string(domain.ImportReceived), imp.CreatedAt, files, columns, preview,
			connectionID, connector, addedAt)
		if err != nil {
			return fmt.Errorf("save import: %w", err)
		}
		return addEvent(ctx, tx, imp.ID, "", domain.ImportReceived, "")
	})
}

// GetImport returns one import. It returns ErrNotFound if it does not exist.
func (s *Store) GetImport(ctx context.Context, id string) (Import, error) {
	return getImport(ctx, s.db, id)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func getImport(ctx context.Context, q queryer, id string) (Import, error) {
	imp, err := scanImport(q.QueryRowContext(ctx, "SELECT "+importColumns+" FROM import WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Import{}, fmt.Errorf("import %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Import{}, fmt.Errorf("read import %s: %w", id, err)
	}
	return imp, nil
}

// ListImports returns all imports, newest first.
func (s *Store) ListImports(ctx context.Context) ([]Import, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+importColumns+" FROM import ORDER BY created_at DESC, id")
	if err != nil {
		return nil, fmt.Errorf("list imports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Import{}
	for rows.Next() {
		imp, err := scanImport(rows)
		if err != nil {
			return nil, fmt.Errorf("list imports: %w", err)
		}
		out = append(out, imp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list imports: %w", err)
	}
	return out, nil
}

// FindImportByFingerprint returns the newest import with the fingerprint that
// is not cancelled, failed, or deleted. It ignores an import with the choice
// skip, because that import left rows of the file out (section 5.1.7).
func (s *Store) FindImportByFingerprint(ctx context.Context, fingerprint string) (Import, bool, error) {
	imp, err := scanImport(s.db.QueryRowContext(ctx, "SELECT "+importColumns+` FROM import
		WHERE fingerprint = ? AND state NOT IN ('cancelled', 'failed', 'deleted') AND COALESCE(conflict_choice, '') <> 'skip'
		ORDER BY created_at DESC LIMIT 1`, fingerprint))
	if errors.Is(err, sql.ErrNoRows) {
		return Import{}, false, nil
	}
	if err != nil {
		return Import{}, false, fmt.Errorf("find import by fingerprint: %w", err)
	}
	return imp, true, nil
}

// ImportEvents returns the state changes of an import, oldest first.
func (s *Store) ImportEvents(ctx context.Context, id string) ([]ImportEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT "at", COALESCE(from_state, ''), to_state, COALESCE(note, '')
		FROM import_event WHERE import_id = ? ORDER BY "at", rowid`, id)
	if err != nil {
		return nil, fmt.Errorf("read events of import %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	out := []ImportEvent{}
	for rows.Next() {
		var e ImportEvent
		var from, to string
		if err := rows.Scan(&e.At, &from, &to, &e.Note); err != nil {
			return nil, fmt.Errorf("read events of import %s: %w", id, err)
		}
		e.FromState, e.ToState = domain.ImportState(from), domain.ImportState(to)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ImportRecordCounts returns the number of active records of an import and
// the number of earlier records that it superseded. For a metrics or an
// inventory import, it counts the samples or the records, and nothing is superseded.
func (s *Store) ImportRecordCounts(ctx context.Context, id string) (active, superseded int64, err error) {
	var kind string
	if err := s.db.QueryRowContext(ctx, "SELECT kind FROM import WHERE id = ?", id).Scan(&kind); err != nil {
		return 0, 0, fmt.Errorf("count records of import %s: %w", id, err)
	}
	if table := observationTable(domain.ImportKind(kind)); table != "" {
		err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE import_id = ?", id).Scan(&active)
		if err != nil {
			return 0, 0, fmt.Errorf("count records of import %s: %w", id, err)
		}
		return active, 0, nil
	}
	err = s.db.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE import_id = ? AND superseded_by_import IS NULL),
		count(*) FILTER (WHERE superseded_by_import = ?)
		FROM cost_record WHERE import_id = ? OR superseded_by_import = ?`, id, id, id, id).Scan(&active, &superseded)
	if err != nil {
		return 0, 0, fmt.Errorf("count records of import %s: %w", id, err)
	}
	return active, superseded, nil
}

// Replacement is a later import that replaced records of an import.
type Replacement struct {
	ImportID   string
	SourceName string
	Records    int64
}

// ReplacedBy returns the later imports that replaced records of an import,
// oldest first, with the number of records that each one replaced.
func (s *Store) ReplacedBy(ctx context.Context, id string) ([]Replacement, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.id, i.source_name, count(*)
		FROM cost_record r JOIN import i ON i.id = r.superseded_by_import
		WHERE r.import_id = ? GROUP BY i.id, i.source_name ORDER BY min(i.created_at), i.id`, id)
	if err != nil {
		return nil, fmt.Errorf("find the replacements of import %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	out := []Replacement{}
	for rows.Next() {
		var r Replacement
		if err := rows.Scan(&r.ImportID, &r.SourceName, &r.Records); err != nil {
			return nil, fmt.Errorf("find the replacements of import %s: %w", id, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PartitionReplacement is the later import that replaced the records of an
// import in one source partition.
type PartitionReplacement struct {
	PartitionKey
	Replacement
}

// PartitionReplacements returns, for each source partition of an import, the
// later imports that replaced its records, oldest first.
func (s *Store) PartitionReplacements(ctx context.Context, id string) ([]PartitionReplacement, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.provider, r.billing_account_id, r.billing_period_start, i.id, i.source_name, count(*)
		FROM cost_record r JOIN import i ON i.id = r.superseded_by_import
		WHERE r.import_id = ?
		GROUP BY r.provider, r.billing_account_id, r.billing_period_start, i.id, i.source_name
		ORDER BY min(i.created_at), i.id`, id)
	if err != nil {
		return nil, fmt.Errorf("find the replaced partitions of import %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	out := []PartitionReplacement{}
	for rows.Next() {
		var r PartitionReplacement
		var start time.Time
		if err := rows.Scan(&r.Provider, &r.BillingAccountID, &start, &r.ImportID, &r.SourceName, &r.Records); err != nil {
			return nil, fmt.Errorf("find the replaced partitions of import %s: %w", id, err)
		}
		r.BillingPeriodStart = domain.DateOf(start)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ImportTotals returns the effective cost of the active records of an import
// for each currency and cost kind.
func (s *Store) ImportTotals(ctx context.Context, id string) ([]ImportTotal, error) {
	return s.importTotals(ctx, id, `SELECT currency, cost_kind, CAST(SUM(effective_cost) AS VARCHAR)
		FROM cost_record WHERE import_id = ? AND superseded_by_import IS NULL
		GROUP BY currency, cost_kind ORDER BY currency, cost_kind`, id)
}

// DeleteChange returns how the effective cost of each currency and cost kind
// changes when DeleteImport deletes the import. Its active records go, and
// the records that it replaced become active again. It follows
// restoreSuperseded. In a partition where a later import replaced the records
// of this import, the replaced records stay replaced, now by the later import.
func (s *Store) DeleteChange(ctx context.Context, id string) ([]ImportTotal, error) {
	return s.importTotals(ctx, id, `SELECT currency, cost_kind,
		CAST(SUM(CASE WHEN r.import_id = ? THEN -effective_cost ELSE effective_cost END) AS VARCHAR)
		FROM cost_record r
		WHERE (r.import_id = ? AND r.superseded_by_import IS NULL)
			OR (r.superseded_by_import = ? AND NOT EXISTS (`+laterReplaced+`) AND NOT EXISTS (`+laterDropped+`))
		GROUP BY currency, cost_kind ORDER BY currency, cost_kind`, id, id, id, id, id)
}

// laterReplaced finds a record of import ? that a later import replaced, in the partition of record r.
const laterReplaced = `SELECT 1 FROM cost_record l WHERE l.import_id = ? AND l.superseded_by_import IS NOT NULL
	AND l.provider = r.provider AND l.billing_account_id = r.billing_account_id AND l.billing_period_start = r.billing_period_start`

// laterDropped finds the records of import ? in the billing period of record r when a later import replaced all of
// them and import ? has no record in the partition of r. A deletion then moves r to that later import (moveDropped).
const laterDropped = `SELECT 1 FROM cost_record l WHERE l.import_id = ? AND l.billing_period_start = r.billing_period_start
	HAVING count(*) > 0 AND count(*) = count(l.superseded_by_import)
	  AND count(*) FILTER (WHERE l.provider = r.provider AND l.billing_account_id = r.billing_account_id) = 0`

func (s *Store) importTotals(ctx context.Context, id, query string, args ...any) ([]ImportTotal, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read totals of import %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	out := []ImportTotal{}
	for rows.Next() {
		var t ImportTotal
		var currency, kind, amount string
		if err := rows.Scan(&currency, &kind, &amount); err != nil {
			return nil, fmt.Errorf("read totals of import %s: %w", id, err)
		}
		if t.Amount, err = domain.ParseDecimal(amount); err != nil {
			return nil, fmt.Errorf("read totals of import %s: %w", id, err)
		}
		t.Currency, t.CostKind = domain.Currency(currency), domain.CostKind(kind)
		out = append(out, t)
	}
	return out, rows.Err()
}

func addEvent(ctx context.Context, q queryer, id string, from, to domain.ImportState, note string) error {
	_, err := q.ExecContext(ctx, "INSERT INTO import_event VALUES (?, ?, ?, ?, ?)",
		id, time.Now().UTC(), nullString(string(from)), string(to), nullString(note))
	if err != nil {
		return fmt.Errorf("record state change of import %s: %w", id, err)
	}
	return nil
}

// moveImport changes the state of an import and records the event. It fails
// with a conflict error if the import cannot move from its current state.
func moveImport(ctx context.Context, q queryer, id string, to domain.ImportState, note string) (Import, error) {
	imp, err := getImport(ctx, q, id)
	if err != nil {
		return Import{}, err
	}
	if !imp.State.CanMoveTo(to) {
		return Import{}, domain.Errorf(domain.KindConflict, stateFix(imp.State),
			"Import %s is %s and cannot become %s.", id, imp.State, to)
	}
	if _, err := q.ExecContext(ctx, "UPDATE import SET state = ? WHERE id = ?", string(to), id); err != nil {
		return Import{}, fmt.Errorf("change state of import %s: %w", id, err)
	}
	if err := addEvent(ctx, q, id, imp.State, to, note); err != nil {
		return Import{}, err
	}
	imp.State = to
	return imp, nil
}

func stateFix(s domain.ImportState) string {
	switch s {
	case domain.ImportReceived:
		return "Accept a mapping first."
	case domain.ImportMapped:
		return "Validate the import first."
	case domain.ImportCommitted:
		return "The import is committed. Delete it to remove its records."
	}
	return "Start a new import of the file."
}

// SetImportMapping accepts a mapping. The import moves to the mapped state,
// and SetImportMapping discards an earlier validation.
func (s *Store) SetImportMapping(ctx context.Context, id string, m domain.Mapping, profileID string) error {
	text, err := jsonText(m)
	if err != nil {
		return fmt.Errorf("save mapping: %w", err)
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := moveImport(ctx, tx, id, domain.ImportMapped, "mapping accepted"); err != nil {
			return err
		}
		return saveMapping(ctx, tx, id, text, m, profileID)
	})
}

// ChangeImportKind gives an import a new kind with a new proposed mapping. The
// import is received again, and the earlier validation goes (section 5.1.8).
func (s *Store) ChangeImportKind(ctx context.Context, id string, m domain.Mapping, profileID string) error {
	text, err := jsonText(m)
	if err != nil {
		return fmt.Errorf("save mapping: %w", err)
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := moveImport(ctx, tx, id, domain.ImportReceived, "Changed the file type to "+string(m.ImportKind())+"."); err != nil {
			return err
		}
		return saveMapping(ctx, tx, id, text, m, profileID)
	})
}

// saveMapping stores a mapping and its kind, and discards the staged rows and the counts of an earlier validation.
func saveMapping(ctx context.Context, tx *sql.Tx, id string, text any, m domain.Mapping, profileID string) error {
	if err := deleteStaged(ctx, tx, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE import SET kind = ?, mapping = CAST(? AS JSON), mapping_profile_id = ?,
		source_time_zone = ?, validation = NULL, partitions = NULL, currency_set = NULL,
		rows_new = 0, rows_duplicate = 0, rows_conflict = 0, rows_rejected = 0,
		charge_period_from = NULL, charge_period_to = NULL WHERE id = ?`,
		string(m.ImportKind()), text, nullString(profileID), m.SourceTimeZone, id)
	if err != nil {
		return fmt.Errorf("save mapping of import %s: %w", id, err)
	}
	return nil
}

// CancelImport cancels an import before its commit and deletes its staged rows.
func (s *Store) CancelImport(ctx context.Context, id, note string) error {
	return s.EndCommit(ctx, id, domain.ImportCancelled, note)
}

// EndCommit records that a commit did not happen. The import becomes failed
// or cancelled, and EndCommit deletes its staged rows.
func (s *Store) EndCommit(ctx context.Context, id string, to domain.ImportState, note string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := moveImport(ctx, tx, id, to, note); err != nil {
			return err
		}
		return deleteStaged(ctx, tx, id)
	})
}

// StartCommit moves a validated import to the committing state.
func (s *Store) StartCommit(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := moveImport(ctx, tx, id, domain.ImportCommitting, "")
		return err
	})
}

// DiscardStaged deletes the staged rows of an import, for example after a failed validation.
func (s *Store) DiscardStaged(ctx context.Context, id string) error {
	return deleteStaged(ctx, s.db, id)
}

func deleteStaged(ctx context.Context, q queryer, id string) error {
	for _, table := range []string{"staged_row", "staged_metric", "staged_inventory"} {
		if _, err := q.ExecContext(ctx, "DELETE FROM "+table+" WHERE import_id = ?", id); err != nil {
			return fmt.Errorf("delete staged rows of import %s: %w", id, err)
		}
	}
	return nil
}

// kindOrBilling returns billing for an empty kind.
func kindOrBilling(k domain.ImportKind) domain.ImportKind {
	if k == "" {
		return domain.KindBilling
	}
	return k
}

// observationTable returns the table of the samples or the records of an import kind, or "" for billing.
func observationTable(k domain.ImportKind) string {
	switch k {
	case domain.KindMetrics:
		return "metric_sample"
	case domain.KindInventory:
		return "inventory_record"
	}
	return ""
}

// FailInterruptedImports marks imports that stayed in the committing state,
// because the process stopped, as failed.
func (s *Store) FailInterruptedImports(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM import WHERE state = ?", string(domain.ImportCommitting))
	if err != nil {
		return fmt.Errorf("find interrupted imports: %w", err)
	}
	ids, err := scanStrings(rows)
	if err != nil {
		return fmt.Errorf("find interrupted imports: %w", err)
	}
	for _, id := range ids {
		if err := s.EndCommit(ctx, id, domain.ImportFailed, "ccd stopped during the commit"); err != nil {
			return err
		}
	}
	return nil
}

// DeleteCancelledImport deletes the row and the events of a cancelled import. A month of a billing fetch with no new
// data keeps no import (section 5.12.3, "No new data").
func (s *Store) DeleteCancelledImport(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM import WHERE id = ? AND state = 'cancelled'", id)
		if err != nil {
			return fmt.Errorf("delete cancelled import %s: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("delete cancelled import %s: %w", id, err)
		}
		if n != 1 {
			return fmt.Errorf("delete cancelled import %s: the import is not cancelled", id)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM import_event WHERE import_id = ?", id); err != nil {
			return fmt.Errorf("delete the events of import %s: %w", id, err)
		}
		return nil
	})
}

// CleanupStaleImports deletes the imports that stayed in the received,
// mapped, or validated state since before the time limit, with their staged
// rows and archive files. It returns their IDs.
func (s *Store) CleanupStaleImports(ctx context.Context, before time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.id FROM import i
		JOIN (SELECT import_id, MAX("at") AS last_at FROM import_event GROUP BY import_id) e ON e.import_id = i.id
		WHERE i.state IN ('received', 'mapped', 'validated') AND e.last_at < ?`, before.UTC())
	if err != nil {
		return nil, fmt.Errorf("find old unfinished imports: %w", err)
	}
	ids, err := scanStrings(rows)
	if err != nil {
		return nil, fmt.Errorf("find old unfinished imports: %w", err)
	}
	for _, id := range ids {
		err := s.inTx(ctx, func(tx *sql.Tx) error {
			if err := deleteStaged(ctx, tx, id); err != nil {
				return err
			}
			for _, q := range []string{
				"DELETE FROM import_event WHERE import_id = ?",
				"DELETE FROM import WHERE id = ?",
			} {
				if _, err := tx.ExecContext(ctx, q, id); err != nil {
					return fmt.Errorf("delete old import %s: %w", id, err)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if err := os.RemoveAll(s.ImportArchiveDir(id)); err != nil {
			return nil, fmt.Errorf("delete archive of import %s: %w", id, err)
		}
	}
	return ids, nil
}

// ImportArchiveDir returns the archive folder of one import.
func (s *Store) ImportArchiveDir(id string) string {
	return filepath.Join(s.ArchiveDir(), id)
}

func scanStrings(rows *sql.Rows) ([]string, error) {
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// partitionFilter returns an SQL condition that selects the rows of the
// partitions, and its arguments. It is FALSE for no partitions.
func partitionFilter(prefix string, parts []PartitionKey) (string, []any) {
	if len(parts) == 0 {
		return "FALSE", nil
	}
	values := make([]string, len(parts))
	args := make([]any, 0, 3*len(parts))
	for i, p := range parts {
		values[i] = "(?, ?, CAST(? AS DATE))"
		args = append(args, p.Provider, p.BillingAccountID, p.BillingPeriodStart.String())
	}
	cond := fmt.Sprintf("(%[1]sprovider, %[1]sbilling_account_id, %[1]sbilling_period_start) IN (SELECT * FROM (VALUES %s))",
		prefix, strings.Join(values, ", "))
	return cond, args
}
