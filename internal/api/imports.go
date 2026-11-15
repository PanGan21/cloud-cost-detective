package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/sample"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// ImportSummary is one import in a list.
type ImportSummary struct {
	ID                string               `json:"id"`
	Kind              domain.ImportKind    `json:"kind" doc:"The type of the data: billing, metrics, or inventory (section 5.1.8). A new import gets the kind that the header row shows."`
	SourceName        string               `json:"source_name" doc:"The file or folder name."`
	InputMethod       domain.InputMethod   `json:"input_method"`
	State             domain.ImportState   `json:"state"`
	CreatedAt         time.Time            `json:"created_at"`
	Fingerprint       string               `json:"fingerprint" doc:"The SHA-256 hash of the file, or of the sorted file hashes of a folder, in hexadecimal."`
	MappingProfileID  string               `json:"mapping_profile_id,omitempty" doc:"The saved mapping profile that the import uses, if any."`
	SourceTimeZone    string               `json:"source_time_zone,omitempty" doc:"Set when the import has a mapping."`
	ChargePeriod      *domain.Period       `json:"charge_period,omitempty" doc:"The first and the last charge date of the rows. For metrics and inventory: the first and the last UTC date of the samples or the observations. Set after validation."`
	Currencies        []domain.Currency    `json:"currencies" doc:"The currencies of the rows. Empty before validation."`
	RowsNew           int64                `json:"rows_new" minimum:"0"`
	RowsDuplicate     int64                `json:"rows_duplicate" minimum:"0"`
	RowsConflict      int64                `json:"rows_conflict" minimum:"0"`
	RowsRejected      int64                `json:"rows_rejected" minimum:"0"`
	ConflictChoice    StoredConflictChoice `json:"conflict_choice,omitempty" doc:"The choice at commit. Set when the import had conflicts. A fetch of a billing connection or a quick start uses replace_all."`
	RecordCount       int64                `json:"record_count" minimum:"0" doc:"Active cost records of this import. For metrics and inventory: its samples or records."`
	SupersededRecords int64                `json:"superseded_records" minimum:"0" doc:"Earlier records that this import replaced. Deletion of this import makes them active again."`
	RowsSkipped       int64                `json:"rows_skipped,omitempty" minimum:"0" doc:"Rows that are already in the workspace, so the commit does not write them. A replace choice writes the rows of the replaced partitions, so the commit does not skip them."`
	ReplacedBy        []ImportReplacement  `json:"replaced_by,omitempty" doc:"The later imports that replaced records of this import, oldest first."`
	Replaced          bool                 `json:"replaced,omitempty" doc:"True for a committed import whose records later imports replaced in full, so it has no active records. A list shows it as replaced, not as committed with 0 records."`
	ConnectionID      string               `json:"connection_id,omitempty" doc:"The connection whose fetch made the import. Not set for a file of the user."`
	ConnectionName    string               `json:"connection_name,omitempty" doc:"The name of the connection. Not set after the permanent delete of the connection."`
	FetchID           string               `json:"fetch_id,omitempty" doc:"The fetch of the connection that made the import. Not set after the permanent delete of the connection."`
	FetchStartedAt    *time.Time           `json:"fetch_started_at,omitempty" doc:"The start time of the fetch that made the import."`
}

// ImportReplacement is a later import that replaced records of an import.
type ImportReplacement struct {
	ImportID   string `json:"import_id"`
	SourceName string `json:"source_name"`
	Records    int64  `json:"records" minimum:"1" doc:"The records of this import that the later import replaced."`
}

// ImportDetail is one import with everything that the import flow and the import detail show.
type ImportDetail struct {
	ImportSummary
	Files            []SourceFile       `json:"files" doc:"The source files. A folder import has more than one."`
	Columns          []SourceColumn     `json:"columns" doc:"The columns of the source, in file order."`
	PreviewRows      [][]string         `json:"preview_rows" doc:"Up to 20 source rows. Each row has one value for each column, in the order of columns."`
	Mapping          *domain.Mapping    `json:"mapping,omitempty" doc:"The accepted mapping, or in the received state the proposed mapping."`
	Validation       *ValidationSummary `json:"validation,omitempty" doc:"Set after validation."`
	ConflictExamples []ProblemExample   `json:"conflict_examples,omitempty" doc:"Up to 20 rows with the same row key as an active record but a different amount, in file order. Cost is the new amount and value is the amount of the active record. Set in the validated state."`
	Partitions       []SourcePartition  `json:"partitions" doc:"The source partitions of the rows. Set after validation."`
	Totals           []CostTotal        `json:"totals" doc:"Effective cost of the active records of this import, for each currency and cost kind. Set after commit."`
	DeleteChange     []CostTotal        `json:"delete_change" required:"false" doc:"How the effective cost of each currency and cost kind changes after a delete of the import: the records that it replaced return and its own records go. Set after commit."`
	Events           []ImportEvent      `json:"events" doc:"The state changes, oldest first."`
	MetricCounts     []MetricCount      `json:"metric_counts,omitempty" doc:"Only for a committed metrics import: the number of samples of each metric name, sorted by name."`
	UnlinkedAliases  int64              `json:"unlinked_aliases,omitempty" minimum:"0" doc:"Only for a committed metrics or inventory import: the aliases with no link to a billing resource."`
	SuggestedKind    domain.ImportKind  `json:"suggested_kind,omitempty" doc:"Only for a received billing import with no cost or date column that the tool knows: the kind whose required fields the header names give, metrics or inventory."`
}

// MetricCount is the number of samples of one metric name.
type MetricCount struct {
	MetricName string `json:"metric_name"`
	Samples    int64  `json:"samples" minimum:"0"`
}

// SourceFile is one file of an import.
type SourceFile struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes" minimum:"0"`
	SHA256    string `json:"sha256"`
	Archived  bool   `json:"archived" doc:"True while the import archive has a copy of the file."`
}

// SourceColumn is one column of the source with sample values.
type SourceColumn struct {
	Name    string   `json:"name"`
	Samples []string `json:"samples" doc:"Up to 3 values from the first rows."`
}

// ValidationSummary is the result of validation (section 5.1.6). The user sees it before the commit.
type ValidationSummary struct {
	RowsReady  int64               `json:"rows_ready" minimum:"0" doc:"The new rows that the commit adds. It does not count conflict rows, which a replace choice also writes."`
	Problems   []ValidationProblem `json:"problems" doc:"Errors first, then warnings, then information."`
	Currencies []domain.Currency   `json:"currencies"`
}

// ValidationProblem is one kind of problem and the rows that have it.
type ValidationProblem struct {
	Code        domain.ProblemCode  `json:"code"`
	Level       domain.ProblemLevel `json:"level" doc:"error: the tool rejects the row. warning: the tool keeps the row and records the problem. info: the tool keeps the row."`
	Field       domain.BillingField `json:"field,omitempty" doc:"The field with the problem, if the problem is about one field."`
	Message     string              `json:"message" doc:"What happened, in plain words."`
	RowCount    int64               `json:"row_count" minimum:"0" doc:"The rows with the problem. It is 0 for file_no_rows."`
	Examples    []ProblemExample    `json:"examples" doc:"Up to 20 rows with the problem."`
	DecimalHint string              `json:"decimal_hint,omitempty" enum:"comma,point" doc:"Only for amount_invalid: the decimal separator that these amounts seem to use. The mapping uses the other one. Amounts with another hint, or with none, are a separate problem."`
	CheckDate   string              `json:"check_date,omitempty" format:"date" doc:"Only for charge_date_future: the day of the check in the time zone of the first row with the problem. The rows have later charge dates."`
}

// ProblemExample is one source row with a problem. The fields of the row depend on the kind of the import.
type ProblemExample struct {
	SourceFile   string `json:"source_file,omitempty" doc:"The file of the row. Set only when the import has more than one file."`
	SourceRow    int64  `json:"source_row"`
	Value        string `json:"value,omitempty" doc:"The value with the problem, as it is in the source."`
	ChargeDate   string `json:"charge_date,omitempty" doc:"Billing: the charge date of the row, as it is in the source."`
	Service      string `json:"service,omitempty" doc:"Billing: the service of the row, as it is in the source."`
	Cost         string `json:"cost,omitempty" doc:"Billing: the cost of the row, as it is in the source."`
	Resource     string `json:"resource,omitempty" doc:"Metrics and inventory: the resource ID of the row, as it is in the source."`
	Time         string `json:"time,omitempty" doc:"Metrics: the time of the sample, as it is in the source."`
	Metric       string `json:"metric,omitempty" doc:"Metrics: the metric name, as it is in the source."`
	MetricValue  string `json:"metric_value,omitempty" doc:"Metrics: the value of the sample, as it is in the source."`
	Unit         string `json:"unit,omitempty" doc:"Metrics: the unit, as it is in the source."`
	ResourceType string `json:"resource_type,omitempty" doc:"Inventory: the resource type, as it is in the source."`
	State        string `json:"state,omitempty" doc:"Inventory: the state, as it is in the source."`
	ObservedAt   string `json:"observed_at,omitempty" doc:"Inventory: the observation time, as it is in the source."`
}

// SourcePartition is the rows of one cloud provider, billing account, and billing period.
type SourcePartition struct {
	Provider           string              `json:"provider"`
	BillingAccountID   string              `json:"billing_account_id"`
	BillingPeriodStart domain.Date         `json:"billing_period_start" doc:"The first day of the invoice month."`
	RowsNew            int64               `json:"rows_new" minimum:"0"`
	RowsDuplicate      int64               `json:"rows_duplicate" minimum:"0"`
	RowsConflict       int64               `json:"rows_conflict" minimum:"0" doc:"Rows with the same row key as an active record but a different amount."`
	ActiveRecords      int64               `json:"active_records" minimum:"0" doc:"Active records of other imports in this partition. A replace choice supersedes them."`
	Replaced           bool                `json:"replaced" doc:"True when the commit replaced this partition."`
	ReplacedBy         []ImportReplacement `json:"replaced_by,omitempty" doc:"The later imports that replaced the records of this import in this partition, oldest first."`
	ConnectionName     string              `json:"connection_name,omitempty" doc:"The billing connection or the quick start whose active records hold this partition (section 5.1.7)."`
	ConnectionKind     storage.HolderKind  `json:"connection_kind,omitempty" doc:"billing_connection or quick_start. Set with connection_name."`
}

// StoredConflictChoice is the conflict choice of an import. It adds replace_all of a fetch to the choices of a commit request.
type StoredConflictChoice string

func (StoredConflictChoice) Values() []StoredConflictChoice {
	return []StoredConflictChoice{"replace", "skip", "cancel", StoredConflictChoice(domain.ConflictReplaceAll)}
}

// CostTotal is a total of one currency and one cost kind.
type CostTotal struct {
	CostGroup
	Amount domain.Money `json:"amount"`
}

// ImportEvent is one state change of an import.
type ImportEvent struct {
	At        time.Time          `json:"at"`
	FromState domain.ImportState `json:"from_state,omitempty" doc:"Absent for the first event."`
	ToState   domain.ImportState `json:"to_state"`
	Note      string             `json:"note,omitempty"`
}

// ImportList is the list of imports, newest first.
type ImportList struct {
	Imports []ImportSummary `json:"imports"`
}

// ReceiveOutcome tells if the server made a new import.
type ReceiveOutcome string

const (
	ReceiveNew       ReceiveOutcome = "received"
	ReceiveDuplicate ReceiveOutcome = "already_imported"
)

func (ReceiveOutcome) Values() []ReceiveOutcome {
	return []ReceiveOutcome{ReceiveNew, ReceiveDuplicate}
}

// ReceiveResult is the answer to a new source file.
type ReceiveResult struct {
	Outcome ReceiveOutcome `json:"outcome" doc:"received: a new import in the received state. already_imported: an earlier import has the same fingerprint, so the server made no new import."`
	Import  ImportDetail   `json:"import" doc:"The new import, with the proposed mapping and preview rows. For already_imported: the earlier import."`
}

// ImportFromPathRequest names a local file or folder.
type ImportFromPathRequest struct {
	Path string `json:"path" minLength:"1" doc:"An absolute path to a file or a folder on the computer that runs the server. A folder becomes one import."`
}

// SetMappingRequest accepts a mapping for an import.
type SetMappingRequest struct {
	Kind             domain.ImportKind `json:"kind,omitempty" doc:"A new file type. When it differs from the kind of the import, the server ignores the other fields and returns a new mapping proposal for the kind. The import is then received again."`
	Mapping          domain.Mapping    `json:"mapping"`
	MappingProfileID string            `json:"mapping_profile_id,omitempty" doc:"The saved profile that the mapping came from, if the user selected one."`
	SaveAsProfile    string            `json:"save_as_profile,omitempty" maxLength:"100" doc:"Save the mapping as a new profile with this name."`
	UpdateProfile    bool              `json:"update_profile,omitempty" doc:"Write the mapping and the name save_as_profile to the saved profile mapping_profile_id, instead of a new profile. The import flow sends it when the user changes the match of a profile that the flow saved."`
}

// CommitRequest commits a validated import.
type CommitRequest struct {
	ConflictChoice domain.ConflictChoice `json:"conflict_choice,omitempty" doc:"What to do with rows that conflict with active records. Required when the validation found conflicts."`
}

// maxConflictExamples is the number of changed rows that an import detail shows, like the examples of a problem.
const maxConflictExamples = 20

type importPath struct {
	ID string `path:"id" doc:"The import ID."`
}

// uploadImportInput keeps the request body as a stream. The handler must read
// the multipart parts one at a time and write the file to the archive in
// chunks. Thus it never holds the full file in memory (section 5.1.1).
type uploadImportInput struct {
	body        io.Reader
	contentType string
}

func (in *uploadImportInput) Resolve(ctx huma.Context) []error {
	in.body = ctx.BodyReader()
	in.contentType = ctx.Header("Content-Type")
	return nil
}

type importFromPathInput struct{ Body ImportFromPathRequest }
type setMappingInput struct {
	ID   string `path:"id" doc:"The import ID."`
	Body SetMappingRequest
}
type commitInput struct {
	ID   string `path:"id" doc:"The import ID."`
	Body CommitRequest
}
type receiveOutput struct{ Body ReceiveResult }
type importListOutput struct{ Body ImportList }
type importOutput struct{ Body ImportDetail }

func registerImports(api huma.API, s *server) {
	notFound := []int{http.StatusNotFound}
	stateErrs := []int{http.StatusNotFound, http.StatusConflict}

	huma.Register(api, operation(http.MethodPost, "/imports", "upload-import", "Imports",
		"Upload a file",
		"Receives a CSV, compressed CSV, or Parquet file as multipart/form-data, finds its format and its kind, calculates its fingerprint, and proposes a mapping. The size limit is a setting.",
		[]int{http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity}),
		s.uploadImport)
	// Only the document gets the body schema. With a body schema in the
	// operation, huma would read and parse the whole upload itself.
	api.OpenAPI().Paths[Prefix+"/imports"].Post.RequestBody = uploadBody()
	huma.Register(api, operation(http.MethodPost, "/imports/from-path", "import-from-path", "Imports",
		"Import a local file or folder",
		"Reads a file or a folder on this computer, finds its format and its kind, calculates its fingerprint, and proposes a mapping. Not available when the server binds to an address other than 127.0.0.1.",
		[]int{http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity}),
		s.importFromPath)
	huma.Register(api, accepted(operation(http.MethodPost, "/imports/sample", "import-sample", "Imports",
		"Import the sample data",
		"Starts a job that imports the synthetic sample data set.", []int{http.StatusConflict})),
		s.importSample)
	huma.Register(api, operation(http.MethodGet, "/imports", "list-imports", "Imports",
		"List imports",
		"All imports, newest first.", nil),
		s.listImports)
	huma.Register(api, operation(http.MethodGet, "/imports/{id}", "get-import", "Imports",
		"Get an import",
		"One import with its files, columns, preview rows, mapping, validation summary, partitions, totals, and state changes.", notFound),
		s.getImport)
	huma.Register(api, operation(http.MethodPost, "/imports/{id}/mapping", "set-import-mapping", "Imports",
		"Accept a mapping",
		"Sets the mapping and the source time zone of an import in the received, mapped, or validated state. The import moves to the mapped state. A new kind gives a new mapping proposal instead, and the import is received again.",
		[]int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.setImportMapping)
	huma.Register(api, accepted(operation(http.MethodPost, "/imports/{id}/validate", "validate-import", "Imports",
		"Validate an import",
		"Starts a job that validates and normalizes the rows and compares them with the active records. After the job, GET /imports/{id} has the validation summary and the partitions with conflicts.", stateErrs)),
		s.validateImport)
	huma.Register(api, accepted(operation(http.MethodPost, "/imports/{id}/commit", "commit-import", "Imports",
		"Commit an import",
		"Starts a job that writes the valid rows and updates the daily rollup in one transaction. A conflict choice is required when the validation found conflicts. The choice cancel cancels the import.",
		[]int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity})),
		s.commitImport)
	huma.Register(api, operation(http.MethodPost, "/imports/{id}/cancel", "cancel-import", "Imports",
		"Cancel an import",
		"Cancels an import in the received, mapped, or validated state and deletes its staged rows. It writes nothing. A running commit job stops. If the commit finished first, the answer has the committed import, and nothing changes.", stateErrs),
		s.cancelImport)
	huma.Register(api, accepted(operation(http.MethodDelete, "/imports/{id}", "delete-import", "Imports",
		"Delete an import",
		"Starts a job that deletes the records of a committed import. If the import replaced records, they become active again. It also rebuilds the daily rollup, in the same transaction.", stateErrs)),
		s.deleteImport)
	huma.Register(api, download(operation(http.MethodGet, "/imports/{id}/rejected.csv", "download-rejected-rows", "Imports",
		"Download rejected rows",
		"The rejected rows of an import with the reason for each row, as a CSV file.", notFound), "text/csv"),
		s.downloadRejectedRows)
	huma.Register(api, download(operation(http.MethodGet, "/imports/{id}/changed.csv", "download-changed-rows", "Imports",
		"Download changed rows",
		"A CSV file with all rows of a validated import that have the same row key as an active record but a different amount. The rows are in file order. cost is the new amount and cost_before is the amount of the active record.", stateErrs), "text/csv"),
		s.downloadChangedRows)
}

func uploadBody() *huma.RequestBody {
	return &huma.RequestBody{
		Required: true,
		Content: map[string]*huma.MediaType{
			"multipart/form-data": {
				Schema: &huma.Schema{
					Type: huma.TypeObject,
					Properties: map[string]*huma.Schema{
						"file": {Type: huma.TypeString, Format: "binary", Description: "The source file. Its name must end with .csv, .csv.gz, or .parquet."},
					},
					Required: []string{"file"},
				},
			},
		},
	}
}

func (s *server) summaryOf(ctx context.Context, imp storage.Import) (ImportSummary, error) {
	out := ImportSummary{
		ID: imp.ID, Kind: imp.Kind, SourceName: imp.SourceName, InputMethod: imp.InputMethod, State: imp.State, CreatedAt: imp.CreatedAt,
		Fingerprint: imp.Fingerprint, MappingProfileID: imp.MappingProfileID, ChargePeriod: imp.ChargePeriod,
		Currencies: imp.Currencies, RowsNew: imp.RowsNew, RowsDuplicate: imp.RowsDuplicate, RowsConflict: imp.RowsConflict,
		RowsRejected: imp.RowsRejected, ConflictChoice: StoredConflictChoice(imp.ConflictChoice), RowsSkipped: skippedRows(imp),
	}
	if imp.State != domain.ImportReceived {
		out.SourceTimeZone = imp.SourceTimeZone
	}
	if imp.Origin != nil {
		out.ConnectionID = imp.Origin.ConnectionID
		c, err := s.Store.GetConnection(ctx, imp.Origin.ConnectionID)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return ImportSummary{}, err
		}
		out.ConnectionName = c.Name
		id, started, ok, err := s.Store.FetchRunOfImport(ctx, imp.Origin.ConnectionID, imp.ID)
		if err != nil {
			return ImportSummary{}, err
		}
		if ok {
			out.FetchID, out.FetchStartedAt = id, &started
		}
	}
	// Only a committed import has records. The commit and the deletion run in
	// one transaction, so no other state can have them.
	if imp.State != domain.ImportCommitted {
		return out, nil
	}
	var err error
	if out.RecordCount, out.SupersededRecords, err = s.Store.ImportRecordCounts(ctx, imp.ID); err != nil {
		return ImportSummary{}, err
	}
	replacements, err := s.Store.ReplacedBy(ctx, imp.ID)
	if err != nil {
		return ImportSummary{}, err
	}
	for _, r := range replacements {
		out.ReplacedBy = append(out.ReplacedBy, ImportReplacement(r))
	}
	out.Replaced = out.RecordCount == 0 && len(out.ReplacedBy) > 0
	return out, nil
}

// skippedRows counts the rows that the commit does not write. In a replaced
// partition, the commit writes all rows. After a commit, the commit also skips
// the conflict rows of the other partitions, and all rows of a skipped partition
// of a billing connection.
func skippedRows(imp storage.Import) int64 {
	if len(imp.Partitions) == 0 {
		return imp.RowsDuplicate
	}
	var n int64
	for _, p := range imp.Partitions {
		if p.Replaced {
			continue
		}
		n += p.RowsDuplicate
		if imp.State == domain.ImportCommitted {
			n += p.RowsConflict
			if imp.HeldByConnection(p) {
				n += p.RowsNew
			}
		}
	}
	return n
}

func (s *server) detailOf(ctx context.Context, imp storage.Import) (ImportDetail, error) {
	summary, err := s.summaryOf(ctx, imp)
	if err != nil {
		return ImportDetail{}, err
	}
	totals, err := s.Store.ImportTotals(ctx, imp.ID)
	if err != nil {
		return ImportDetail{}, err
	}
	change, err := s.Store.DeleteChange(ctx, imp.ID)
	if err != nil {
		return ImportDetail{}, err
	}
	events, err := s.Store.ImportEvents(ctx, imp.ID)
	if err != nil {
		return ImportDetail{}, err
	}
	out := ImportDetail{
		ImportSummary: summary, Mapping: imp.Mapping, PreviewRows: imp.PreviewRows,
		Files: make([]SourceFile, len(imp.Files)), Columns: make([]SourceColumn, len(imp.Columns)),
		Partitions: make([]SourcePartition, len(imp.Partitions)), Totals: costTotals(totals), DeleteChange: costTotals(change),
		Events: make([]ImportEvent, len(events)),
	}
	dir := s.Store.ImportArchiveDir(imp.ID)
	for i, f := range imp.Files {
		_, statErr := os.Stat(filepath.Join(dir, f.Stored))
		out.Files[i] = SourceFile{Name: f.Name, SizeBytes: f.SizeBytes, SHA256: f.SHA256, Archived: statErr == nil}
	}
	for i, c := range imp.Columns {
		out.Columns[i] = SourceColumn(c)
	}
	replaced, err := s.Store.PartitionReplacements(ctx, imp.ID)
	if err != nil {
		return ImportDetail{}, err
	}
	for i, p := range imp.Partitions {
		out.Partitions[i] = SourcePartition{
			Provider: p.Provider, BillingAccountID: p.BillingAccountID, BillingPeriodStart: p.BillingPeriodStart,
			RowsNew: p.RowsNew, RowsDuplicate: p.RowsDuplicate, RowsConflict: p.RowsConflict,
			ActiveRecords: p.ActiveRecords, Replaced: p.Replaced,
		}
		if h := p.HeldBy; h != nil && (h.Kind == storage.HolderBillingConnection || h.Kind == storage.HolderQuickStart) {
			out.Partitions[i].ConnectionName, out.Partitions[i].ConnectionKind = h.Name, h.Kind
		}
		for _, r := range replaced {
			if r.Provider == p.Provider && r.BillingAccountID == p.BillingAccountID && r.BillingPeriodStart.Compare(p.BillingPeriodStart) == 0 {
				out.Partitions[i].ReplacedBy = append(out.Partitions[i].ReplacedBy, ImportReplacement(r.Replacement))
			}
		}
	}
	for i, e := range events {
		out.Events[i] = ImportEvent{At: e.At, FromState: e.FromState, ToState: e.ToState, Note: e.Note}
	}
	if imp.Validation != nil {
		out.Validation = validationOf(*imp.Validation, len(imp.Files) > 1)
	}
	out.SuggestedKind = ingest.SuggestKind(imp)
	if imp.State == domain.ImportCommitted && imp.Kind != domain.KindBilling {
		if err := s.observationDetail(ctx, imp, &out); err != nil {
			return ImportDetail{}, err
		}
	}
	if imp.State == domain.ImportValidated && imp.RowsConflict > 0 {
		examples, err := s.Store.ConflictExamples(ctx, imp.ID, maxConflictExamples)
		if err != nil {
			return ImportDetail{}, err
		}
		out.ConflictExamples = make([]ProblemExample, len(examples))
		for i, e := range examples {
			out.ConflictExamples[i] = exampleOf(e, len(imp.Files) > 1)
		}
	}
	return out, nil
}

// observationDetail adds the counts of a committed metrics or inventory import (section 13.5.9).
func (s *server) observationDetail(ctx context.Context, imp storage.Import, out *ImportDetail) error {
	if imp.Kind == domain.KindMetrics {
		counts, err := s.Store.ImportMetricCounts(ctx, imp.ID)
		if err != nil {
			return err
		}
		out.MetricCounts = make([]MetricCount, len(counts))
		for i, c := range counts {
			out.MetricCounts[i] = MetricCount(c)
		}
	}
	var err error
	out.UnlinkedAliases, err = s.Store.ImportUnlinkedAliases(ctx, imp.ID, imp.Kind)
	return err
}

func costTotals(totals []storage.ImportTotal) []CostTotal {
	out := make([]CostTotal, len(totals))
	for i, t := range totals {
		out[i] = CostTotal{CostGroup: CostGroup{Currency: t.Currency, CostKind: t.CostKind}, Amount: domain.Money{Amount: t.Amount, Currency: t.Currency}}
	}
	return out
}

// exampleOf names the file of a row only for an import with more than one file. One file is the import itself.
func exampleOf(e storage.ProblemExample, folder bool) ProblemExample {
	if !folder {
		e.SourceFile = ""
	}
	return ProblemExample(e)
}

func validationOf(v storage.Validation, folder bool) *ValidationSummary {
	out := &ValidationSummary{RowsReady: v.RowsReady, Currencies: v.Currencies, Problems: make([]ValidationProblem, len(v.Problems))}
	for i, p := range v.Problems {
		vp := ValidationProblem{Code: p.Code, Level: p.Level, Field: p.Field, Message: p.Message, RowCount: p.RowCount,
			Examples: make([]ProblemExample, len(p.Examples)), DecimalHint: p.DecimalHint, CheckDate: p.CheckDate}
		for j, e := range p.Examples {
			vp.Examples[j] = exampleOf(e, folder)
		}
		out.Problems[i] = vp
	}
	return out
}

func (s *server) importOutput(ctx context.Context, id string) (*importOutput, error) {
	imp, err := s.Store.GetImport(ctx, id)
	if err != nil {
		return nil, problemOf(err)
	}
	detail, err := s.detailOf(ctx, imp)
	if err != nil {
		return nil, problemOf(err)
	}
	return &importOutput{Body: detail}, nil
}

func (s *server) receiveOutput(ctx context.Context, r ingest.Received) (*receiveOutput, error) {
	detail, err := s.detailOf(ctx, r.Import)
	if err != nil {
		return nil, problemOf(err)
	}
	outcome := ReceiveNew
	if r.AlreadyImported {
		outcome = ReceiveDuplicate
	}
	return &receiveOutput{Body: ReceiveResult{Outcome: outcome, Import: detail}}, nil
}

// uploadImport reads the multipart parts one at a time and streams the file
// part to the archive.
func (s *server) uploadImport(ctx context.Context, in *uploadImportInput) (*receiveOutput, error) {
	mediaType, params, err := mime.ParseMediaType(in.contentType)
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		return nil, NewProblem(http.StatusUnsupportedMediaType, "The upload is not multipart/form-data.",
			"Send the file as multipart/form-data in the field \"file\".")
	}
	settings, err := s.settings(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	parts := multipart.NewReader(in.body, params["boundary"])
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, NewProblem(http.StatusUnprocessableEntity, "The upload has no field \"file\".",
				"Send the file as multipart/form-data in the field \"file\".")
		}
		if err != nil {
			return nil, NewProblem(http.StatusUnprocessableEntity, "The upload cannot be read: "+err.Error()+".",
				"Send the file again.")
		}
		if part.FormName() != "file" {
			continue
		}
		if part.FileName() == "" {
			return nil, NewProblem(http.StatusUnprocessableEntity, "The field \"file\" has no file name.",
				"Send the file with its name, for example billing.csv.")
		}
		got, err := s.Ingest.ReceiveUpload(ctx, part.FileName(), part, settings.UploadLimitBytes)
		if err != nil {
			return nil, problemOf(err)
		}
		return s.receiveOutput(ctx, got)
	}
}

func (s *server) importFromPath(ctx context.Context, in *importFromPathInput) (*receiveOutput, error) {
	if !s.LocalPathImports {
		return nil, NewProblem(http.StatusForbidden, "Imports from local paths are off, because the server binds to an address other than 127.0.0.1.",
			"Upload the file instead, or start the server on 127.0.0.1.")
	}
	got, err := s.Ingest.ReceivePath(ctx, in.Body.Path)
	if err != nil {
		return nil, problemOf(err)
	}
	return s.receiveOutput(ctx, got)
}

func (s *server) importSample(ctx context.Context, _ *struct{}) (*jobAcceptedOutput, error) {
	plan, err := sample.PlanImport(ctx, s.Store)
	if err != nil {
		return nil, problemOf(err)
	}
	if plan.Complete() {
		return nil, NewProblem(http.StatusConflict, "The sample data is already in the workspace.",
			"Delete the sample imports first, or use a new workspace.")
	}
	j, err := s.Jobs.Submit(ctx, domain.JobSampleImport, "", s.thenAnalyze(func(ctx context.Context, r *jobs.Run) error {
		if err := sample.Import(ctx, s.Ingest, s.Store, r); err != nil {
			return err
		}
		return r.SetResult(plan.Summary())
	}))
	if err != nil {
		return nil, problemOf(err)
	}
	return accepted202(j), nil
}

type listImportsInput struct {
	Connection string `query:"connection" doc:"Only the imports of this connection ID, or none for the files of the user. Without it, the list leaves out the cancelled imports of fetches. The fetches of a connection list them."`
}

func (s *server) listImports(ctx context.Context, in *listImportsInput) (*importListOutput, error) {
	imports, err := s.Store.ListImports(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &importListOutput{Body: ImportList{Imports: []ImportSummary{}}}
	for _, imp := range imports {
		if !connectionMatch(imp, in.Connection) || in.Connection == "" && cancelledFetch(imp) {
			continue
		}
		summary, err := s.summaryOf(ctx, imp)
		if err != nil {
			return nil, problemOf(err)
		}
		out.Body.Imports = append(out.Body.Imports, summary)
	}
	return out, nil
}

// cancelledFetch reports whether a fetch cancelled the import, for example because another connection holds the month. Such an
// import has no data, so the list of all imports leaves it out.
func cancelledFetch(imp storage.Import) bool {
	return imp.Origin != nil && imp.State == domain.ImportCancelled
}

// connectionMatch applies the filter connection of GET /imports: empty for all imports, none for the files of the user.
func connectionMatch(imp storage.Import, filter string) bool {
	switch filter {
	case "":
		return true
	case "none":
		return imp.Origin == nil
	}
	return imp.Origin != nil && imp.Origin.ConnectionID == filter
}

func (s *server) getImport(ctx context.Context, in *importPath) (*importOutput, error) {
	return s.importOutput(ctx, in.ID)
}

// requireIdle fails when a job works on the import.
func (s *server) requireIdle(id string) error {
	if jobID, busy := s.Jobs.ActiveForImport(id); busy {
		return NewProblem(http.StatusConflict, "Job "+jobID+" works on this import.",
			"Wait until the job is done, or cancel it.")
	}
	return nil
}

func (s *server) setImportMapping(ctx context.Context, in *setMappingInput) (*importOutput, error) {
	if err := s.requireIdle(in.ID); err != nil {
		return nil, err
	}
	b := in.Body
	if b.Kind != "" {
		imp, err := s.Store.GetImport(ctx, in.ID)
		if err != nil {
			return nil, problemOf(err)
		}
		if b.Kind != imp.Kind {
			if _, err := s.Ingest.ChangeKind(ctx, in.ID, b.Kind); err != nil {
				return nil, problemOf(err)
			}
			return s.importOutput(ctx, in.ID)
		}
	}
	var err error
	if b.UpdateProfile {
		_, err = s.Ingest.SetMappingAndUpdateProfile(ctx, in.ID, b.Mapping, b.MappingProfileID, b.SaveAsProfile)
	} else {
		_, err = s.Ingest.SetMapping(ctx, in.ID, b.Mapping, b.MappingProfileID, b.SaveAsProfile)
	}
	if err != nil {
		return nil, problemOf(err)
	}
	return s.importOutput(ctx, in.ID)
}

// startImportJob checks that the import is in the state and that no job
// works on it, then starts the job. The job line names the file, for
// example "Importing billing-sep.csv", so the step is the format with the name.
func (s *server) startImportJob(ctx context.Context, id string, state domain.ImportState, kind domain.JobKind, step string, fn func(storage.Progress) jobs.Func) (*jobAcceptedOutput, error) {
	imp, err := s.Store.GetImport(ctx, id)
	if err != nil {
		return nil, problemOf(err)
	}
	if imp.State != state {
		return nil, NewProblem(http.StatusConflict, "The import of "+imp.SourceName+" is "+string(imp.State)+", not "+string(state)+".",
			"Open the import to see what it needs next.")
	}
	if err := s.requireIdle(id); err != nil {
		return nil, err
	}
	message := fmt.Sprintf(step, imp.SourceName)
	j, err := s.Jobs.Submit(ctx, kind, id, func(ctx context.Context, r *jobs.Run) error {
		r.Progress(0, message)
		return fn(func(percent int, _ string) { r.Progress(percent, message) })(ctx, r)
	})
	if err != nil {
		return nil, problemOf(err)
	}
	return accepted202(j), nil
}

func (s *server) validateImport(ctx context.Context, in *importPath) (*jobAcceptedOutput, error) {
	return s.startImportJob(ctx, in.ID, domain.ImportMapped, domain.JobImportValidate, "Checking rows of %s", func(progress storage.Progress) jobs.Func {
		return func(ctx context.Context, _ *jobs.Run) error {
			return s.Ingest.Validate(ctx, in.ID, progress)
		}
	})
}

func (s *server) commitImport(ctx context.Context, in *commitInput) (*jobAcceptedOutput, error) {
	choice := in.Body.ConflictChoice
	if err := s.Ingest.CheckCommit(ctx, in.ID, choice); err != nil {
		return nil, problemOf(err)
	}
	return s.startImportJob(ctx, in.ID, domain.ImportValidated, domain.JobImportCommit, "Importing %s", func(progress storage.Progress) jobs.Func {
		return s.thenAnalyze(func(ctx context.Context, _ *jobs.Run) error {
			return s.Ingest.Commit(ctx, in.ID, choice, progress)
		})
	})
}

// cancelWait is how long the cancellation of an import waits for its job to stop.
const cancelWait = 30 * time.Second

func (s *server) cancelImport(ctx context.Context, in *importPath) (*importOutput, error) {
	if jobID, busy := s.Jobs.ActiveForImport(in.ID); busy {
		if _, err := s.Jobs.Cancel(ctx, jobID); err != nil {
			return nil, problemOf(err)
		}
		waitCtx, cancel := context.WithTimeout(ctx, cancelWait)
		defer cancel()
		if _, err := s.Jobs.Wait(waitCtx, jobID); err != nil {
			return nil, NewProblem(http.StatusConflict, "Job "+jobID+" of this import did not stop in time.",
				"Try again in a moment.")
		}
	}
	imp, err := s.Store.GetImport(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	// A cancelled commit job has already cancelled the import. A commit that
	// ended before the cancellation reached it keeps its rows. The answer then
	// has the committed import, and the client says that the import finished.
	if imp.State != domain.ImportCancelled && imp.State != domain.ImportCommitted {
		if err := s.Ingest.Cancel(ctx, in.ID, "user cancelled the import"); err != nil {
			return nil, problemOf(err)
		}
	}
	return s.importOutput(ctx, in.ID)
}

func (s *server) deleteImport(ctx context.Context, in *importPath) (*jobAcceptedOutput, error) {
	return s.startImportJob(ctx, in.ID, domain.ImportCommitted, domain.JobImportDelete, "Deleting %s", func(progress storage.Progress) jobs.Func {
		return s.thenAnalyze(func(ctx context.Context, r *jobs.Run) error {
			months, err := s.Ingest.Delete(ctx, in.ID, progress)
			if err != nil || len(months) == 0 {
				return err
			}
			return r.SetResult("The next fetch reads " + billing.MonthsText(months) + " again.")
		})
	})
}

func (s *server) downloadRejectedRows(ctx context.Context, in *importPath) (*huma.StreamResponse, error) {
	imp, err := s.Store.GetImport(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	f, err := os.Open(s.Ingest.RejectedRowsPath(in.ID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, NewProblem(http.StatusNotFound, "Import "+in.ID+" has no rejected-rows file.",
			"Validate the import first. A deleted or cancelled import has no file.")
	}
	if err != nil {
		return nil, problemOf(err)
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer func() { _ = f.Close() }()
		hctx.SetHeader("Content-Type", "text/csv; charset=utf-8")
		hctx.SetHeader("Content-Disposition", attachment(fileStem(imp.SourceName)+"-rejected.csv"))
		_, _ = io.Copy(hctx.BodyWriter(), f)
	}}, nil
}

func (s *server) downloadChangedRows(ctx context.Context, in *importPath) (*huma.StreamResponse, error) {
	imp, err := s.Store.GetImport(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	if imp.State != domain.ImportValidated {
		return nil, NewProblem(http.StatusConflict, "Import "+in.ID+" is "+string(imp.State)+", so it has no changed rows to review.",
			"Download the changed rows while the import waits for review, before you import it.")
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "text/csv; charset=utf-8")
		hctx.SetHeader("Content-Disposition", attachment(fileStem(imp.SourceName)+"-changed.csv"))
		if err := s.Store.WriteChangedRowsCSV(hctx.Context(), imp.ID, hctx.BodyWriter()); err != nil {
			// The server already sent the status line, so the error can only end the file early.
			slog.Error("export changed rows", "import", imp.ID, "error", err)
		}
	}}, nil
}

// fileStem returns a file name without its extensions, for example "billing" for "billing.csv.gz".
func fileStem(name string) string {
	base := path.Base(name)
	if i := strings.Index(base, "."); i > 0 {
		return base[:i]
	}
	return base
}

// attachment returns a Content-Disposition value for a download with a safe file name.
func attachment(name string) string {
	safe := strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r < 0x20 || r > 0x7e {
			return '_'
		}
		return r
	}, name)
	return `attachment; filename="` + safe + `"`
}
