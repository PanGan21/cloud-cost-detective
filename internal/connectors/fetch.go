package connectors

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// Trigger is the cause of a fetch.
type Trigger string

const (
	TriggerManual   Trigger = "manual"
	TriggerSchedule Trigger = "schedule"
	TriggerCLI      Trigger = "cli"
)

func (Trigger) Values() []Trigger { return []Trigger{TriggerManual, TriggerSchedule, TriggerCLI} }

// ReadLimit is the time limit of the read phase of a fetch (section 5.9.3, "Limits").
const ReadLimit = 15 * time.Minute

// NoNewData is the note of a fetch that adds no rows.
const NoNewData = "No new data."

// profiles are the built-in mapping profiles of the kinds that a fetch writes (section 5.9.3, step 3).
var profiles = map[domain.ImportKind]string{
	domain.KindBilling:   mappings.IDGeneric,
	domain.KindMetrics:   mappings.IDGenericMetrics,
	domain.KindInventory: mappings.IDGenericInventory,
}

// FetchJobResult is the result of a connector_fetch job.
type FetchJobResult struct {
	FetchRunID string `json:"fetch_run_id"`
}

// Fetch starts a fetch of a connection, or returns the fetch of the connection that waits or runs (section 5.9.4).
func (s *Service) Fetch(ctx context.Context, id string, trigger Trigger) (storage.Job, error) {
	c, r, err := s.active(ctx, id)
	if err != nil {
		return storage.Job{}, err
	}
	if err := s.requireAvailable(r, c.Config); err != nil {
		return storage.Job{}, err
	}
	return s.opts.Jobs.SubmitOrJoinKey(ctx, domain.JobConnectorFetch, id, s.fetchFunc(id, trigger))
}

func (s *Service) fetchFunc(id string, trigger Trigger) jobs.Func {
	return func(ctx context.Context, run *jobs.Run) error { return s.fetch(ctx, run, id, trigger) }
}

// fetch runs one fetch and records it in a fetch_run row (section 5.9.3).
func (s *Service) fetch(ctx context.Context, run *jobs.Run, id string, trigger Trigger) error {
	f := storage.FetchRun{
		ID: storage.NewID(), ConnectionID: id, JobID: run.ID(), Trigger: string(trigger), StartedAt: s.now(), Status: domain.JobRunning,
		Rows: map[domain.ImportKind]int64{},
	}
	if err := s.opts.Store.SaveFetchRun(ctx, f); err != nil {
		return err
	}
	if err := run.SetResult(FetchJobResult{FetchRunID: f.ID}); err != nil {
		return err
	}
	err := s.fetchSteps(ctx, run, id, &f)
	finished := s.now()
	f.FinishedAt = &finished
	switch {
	case err == nil:
		f.Status = domain.JobSucceeded
	case ctx.Err() != nil && errors.Is(err, context.Canceled):
		f.Status = domain.JobCancelled
	default:
		f.Status = domain.JobFailed
		f.Error = fetchError(err)
	}
	saveErr := s.opts.Store.SaveFetchRun(context.WithoutCancel(ctx), f)
	// ccd fetch starts one analysis run after its last fetch, so that the fetches of one command give one run.
	if err == nil && f.Status == domain.JobSucceeded && len(f.ImportIDs) > 0 && trigger != TriggerCLI {
		if next, aerr := s.opts.Jobs.SubmitOrJoin(context.WithoutCancel(ctx), domain.JobAnalysisRun, s.opts.Analyze); aerr != nil {
			err = fmt.Errorf("the fetch imported data, but the analysis did not start: %w. Start an analysis run again", aerr)
		} else {
			run.SetNext(next.ID)
		}
	}
	return errors.Join(err, saveErr)
}

func fetchError(err error) *storage.JobError {
	if e, ok := domain.AsError(err); ok {
		return &storage.JobError{Title: jobs.FetchFailed, Detail: e.Detail, Fix: e.Fix}
	}
	return &storage.JobError{Title: jobs.FetchFailed, Detail: sentence(err.Error()), Fix: "Try again. If the problem stays, report it with this message."}
}

// fetchSteps reads the external system, imports the files, and stores the state. f gets the period, the imports, the rows, and the notes.
func (s *Service) fetchSteps(ctx context.Context, run *jobs.Run, id string, f *storage.FetchRun) error {
	c, r, err := s.active(ctx, id)
	if err != nil {
		return err
	}
	if err := s.requireAvailable(r, c.Config); err != nil {
		return err
	}
	conn, err := s.connection(c)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(s.opts.Store.Dir(), ".fetch-")
	if err != nil {
		return fmt.Errorf("make the folder of the fetch: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	req := FetchRequest{To: f.StartedAt, State: c.State, Dir: dir}
	if c.FetchedTo != nil {
		req.From = *c.FetchedTo
	}
	run.Progress(0, "Reading "+r.desc.Name)
	result, err := s.read(ctx, r, conn, req)
	if err != nil {
		return err
	}
	f.Notes = append(f.Notes, result.Notes...)
	if from := periodStart(result, req); !from.IsZero() {
		f.PeriodFrom = &from
	}
	fetchedTo := result.FetchedTo
	if fetchedTo.IsZero() {
		// A connector with no days reads the current state, so fetched_to is the start of the fetch (section 6).
		fetchedTo = f.StartedAt
	} else {
		f.PeriodTo = &fetchedTo
	}
	if err := s.importFiles(ctx, run, c, result, fetchedTo, f); err != nil {
		return err
	}
	var rows int64
	for _, n := range f.Rows {
		rows += n
	}
	if rows == 0 {
		f.Notes = append(f.Notes, NoNewData)
	}
	return nil
}

// periodStart is the start of the period that the connector read: From of the result, else From of the request.
func periodStart(result FetchResult, req FetchRequest) time.Time {
	if !result.From.IsZero() {
		return result.From
	}
	return req.From
}

// read runs the read phase with its time limit. It writes no data, so it does not wait for the write slot.
func (s *Service) read(ctx context.Context, r registered, conn Connection, req FetchRequest) (FetchResult, error) {
	rctx, cancel := context.WithTimeout(ctx, ReadLimit)
	defer cancel()
	result, err := r.conn.Fetch(rctx, conn, req)
	switch {
	case err == nil:
		return result, nil
	case ctx.Err() != nil:
		return FetchResult{}, ctx.Err()
	case errors.Is(err, context.DeadlineExceeded) && rctx.Err() != nil:
		return FetchResult{}, domain.Errorf(domain.KindUpstream, "Try again later.", "The fetch took more than 15 minutes.")
	}
	return FetchResult{}, failure(err, r.desc)
}

// importFiles imports the files in the write slot and then stores fetched_to and the state in one transaction
// (section 5.9.3, steps 3 to 5). A failure or a cancel keeps the earlier fetched_to and state.
func (s *Service) importFiles(ctx context.Context, run *jobs.Run, c storage.Connection, result FetchResult, fetchedTo time.Time, f *storage.FetchRun) error {
	release, err := run.WriteSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	origin := storage.ImportOrigin{ConnectionID: c.ID, Connector: c.Connector, ConnectionAddedAt: c.CreatedAt}
	files := result.Files
	for i, file := range files {
		if file.Rows == 0 {
			continue
		}
		step := fmt.Sprintf("Importing %s", file.Kind)
		percent := func(p int) int { return (i*100 + p) / len(files) }
		run.Progress(percent(0), step)
		imp, made, err := s.importFile(ctx, run, origin, file, func(p int, _ string) { run.Progress(percent(p), step) })
		if err != nil {
			return err
		}
		if made {
			f.ImportIDs = append(f.ImportIDs, imp.ID)
			f.Rows[imp.Kind] += imp.RowsNew
		}
	}
	return s.opts.Store.SetFetchState(ctx, c.ID, fetchedTo, result.State)
}

// importFile receives, validates, and commits one file with the built-in profile of its kind, the time zone UTC,
// and the conflict choice skip. made is false for a file with the fingerprint of an earlier import, and for a file
// with no new rows: the fetch cancels that import (section 5.9.3, "No new data").
func (s *Service) importFile(ctx context.Context, run *jobs.Run, origin storage.ImportOrigin, file SourceFile, progress storage.Progress) (storage.Import, bool, error) {
	profileID, ok := profiles[file.Kind]
	if !ok {
		return storage.Import{}, false, fmt.Errorf("the connector wrote a file of the kind %q, which has no profile", file.Kind)
	}
	profile, err := s.opts.Store.GetProfile(ctx, profileID)
	if err != nil {
		return storage.Import{}, false, err
	}
	got, err := s.opts.Ingest.ReceiveFetched(ctx, origin, file.Path)
	if err != nil || got.AlreadyImported {
		return storage.Import{}, false, err
	}
	id := got.Import.ID
	run.SetImport(id)
	fail := func(err error) (storage.Import, bool, error) {
		return storage.Import{}, false, errors.Join(err, s.opts.Ingest.Cancel(context.WithoutCancel(ctx), id, "the fetch failed"))
	}
	if got.Import.Kind != file.Kind {
		return fail(domain.Errorf(domain.KindInvalid, "Report this problem. The tool has an error in the connection.",
			"The connection wrote %s data in place of %s data.", got.Import.Kind, file.Kind))
	}
	// A connector file need not have all columns of its profile, for example the OpenCost cost has no ListCost.
	columns := make([]string, len(got.Import.Columns))
	for i, c := range got.Import.Columns {
		columns[i] = c.Name
	}
	mapping, ok := ingest.FitProfile(profile.Mapping, columns)
	if !ok {
		return fail(fmt.Errorf("the profile %s does not fit the file of the connector", profile.ID))
	}
	mapping.SourceTimeZone = "UTC"
	if _, err := s.opts.Ingest.SetMapping(ctx, id, mapping, profile.ID, ""); err != nil {
		return fail(err)
	}
	if err := s.opts.Ingest.Validate(ctx, id, progress); err != nil {
		return fail(err)
	}
	imp, err := s.opts.Store.GetImport(ctx, id)
	if err != nil {
		return fail(err)
	}
	if imp.RowsNew+imp.RowsDuplicate+imp.RowsConflict == 0 {
		return fail(domain.Errorf(domain.KindInvalid, "Report this problem. The connection wrote rows that are not valid.",
			"The tool rejected all rows of %s.", imp.SourceName))
	}
	if imp.RowsNew == 0 {
		return storage.Import{}, false, s.opts.Ingest.Cancel(context.WithoutCancel(ctx), id, "the fetch has no new data")
	}
	if err := s.commit(ctx, id, progress); err != nil {
		return storage.Import{}, false, err
	}
	imp, err = s.opts.Store.GetImport(ctx, id)
	return imp, err == nil, err
}

// commit commits an import with the conflict choice skip. A commit that fails before it starts, for example on a
// cancel, leaves the import validated. commit then cancels it, so that no import of a fetch stays open.
func (s *Service) commit(ctx context.Context, id string, progress storage.Progress) error {
	err := s.opts.Ingest.Commit(ctx, id, domain.ConflictSkip, progress)
	if err == nil {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	imp, gerr := s.opts.Store.GetImport(ctx, id)
	if gerr != nil {
		return errors.Join(err, gerr)
	}
	if imp.State != domain.ImportValidated {
		return err
	}
	return errors.Join(err, s.opts.Ingest.Cancel(ctx, id, "the fetch failed"))
}
