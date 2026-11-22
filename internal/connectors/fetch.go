package connectors

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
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

// NoNewData is the text of a fetch that adds no rows. The fetch has no note with it, because a client shows it from the rows.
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
	if err := s.programReady(ctx, c.Connector); err != nil {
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
		// A failed fetch shows only its error and fix. A note of its read would tell about data that it did not import.
		f.Notes = nil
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
	req := FetchRequest{To: f.StartedAt, State: c.State, Dir: dir, Holder: s.holder(c.ID), Progress: func(m string) { run.Progress(0, m) }}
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
	switch {
	case months(c.Connector):
		// The period of a billing fetch is the watched months. The newest one is the month of the fetch start (section 5.12.3).
		fetchedTo = f.StartedAt
		end := billing.MonthStart(f.StartedAt).AddDate(0, 1, 0)
		f.PeriodTo = &end
	case fetchedTo.IsZero():
		// A connector with no days reads the current state, so fetched_to is the start of the fetch (section 6).
		fetchedTo = f.StartedAt
	default:
		f.PeriodTo = &fetchedTo
	}
	if err := s.importFiles(ctx, run, c, req, result, fetchedTo, f); err != nil {
		return err
	}
	return s.dropHeldNoDataNote(ctx, c.ID, f)
}

// dropHeldNoDataNote removes the note "The export has no data before September 2026." when other imports hold each
// watched month before that month, for example a quick start or user files. The accounts come from the imports of the fetch.
func (s *Service) dropHeldNoDataNote(ctx context.Context, connectionID string, f *storage.FetchRun) error {
	if f.PeriodFrom == nil || f.PeriodTo == nil {
		return nil
	}
	for m := f.PeriodFrom.AddDate(0, 1, 0); m.Before(*f.PeriodTo); m = m.AddDate(0, 1, 0) {
		note := billing.NoDataBeforeNote(m)
		i := slices.Index(f.Notes, note)
		if i < 0 {
			continue
		}
		held, err := s.heldBefore(ctx, connectionID, f, m)
		if err != nil || !held {
			return err
		}
		f.Notes = append(f.Notes[:i:i], f.Notes[i+1:]...)
		return nil
	}
	return nil
}

// heldBefore reports whether other imports hold each month from the start of the period to month, for an account of
// the imports of the fetch.
func (s *Service) heldBefore(ctx context.Context, connectionID string, f *storage.FetchRun, month time.Time) (bool, error) {
	holder := s.holder(connectionID)
	for _, id := range f.ImportIDs {
		imp, err := s.opts.Store.GetImport(ctx, id)
		if err != nil {
			return false, err
		}
		for _, p := range imp.Partitions {
			all := true
			for m := *f.PeriodFrom; all && m.Before(month); m = m.AddDate(0, 1, 0) {
				h, err := holder(ctx, p.Provider, p.BillingAccountID, m)
				if err != nil {
					return false, err
				}
				all = h != ""
			}
			if all {
				return true, nil
			}
		}
	}
	return false, nil
}

// months reports whether a connector reads whole billing months: a billing source or a quick start (section 5.12).
func months(connector string) bool {
	return billing.IsSource(connector) || billing.IsQuickStart(connector)
}

// holder returns the FetchRequest.Holder of a connection.
func (s *Service) holder(connectionID string) func(context.Context, string, string, time.Time) (string, error) {
	return func(ctx context.Context, provider, account string, month time.Time) (string, error) {
		key := storage.PartitionKey{Provider: provider, BillingAccountID: account, BillingPeriodStart: domain.DateOf(month)}
		h, held, err := s.opts.Store.HeldMonth(ctx, connectionID, key)
		if err != nil || !held {
			return "", err
		}
		return h.Phrase(), nil
	}
}

// periodStart is the start of the period that the connector read: From of the result, else From of the request.
func periodStart(result FetchResult, req FetchRequest) time.Time {
	if !result.From.IsZero() {
		return result.From
	}
	return req.From
}

// read runs the read phase with its time limit. It writes no data, so it does not wait for the write slot.
// A billing source has the time limit of 60 minutes (section 5.12.3, "Limits").
func (s *Service) read(ctx context.Context, r registered, conn Connection, req FetchRequest) (FetchResult, error) {
	limit, limitErr := ReadLimit, domain.Errorf(domain.KindUpstream, "Try again later.", "The fetch took more than 15 minutes.")
	if billing.IsSource(conn.Connector) {
		limit, limitErr = billing.ReadLimit, billing.TimeLimitError()
	}
	rctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	result, err := r.conn.Fetch(rctx, conn, req)
	switch {
	case err == nil:
		return result, nil
	case ctx.Err() != nil:
		return FetchResult{}, ctx.Err()
	case errors.Is(err, context.DeadlineExceeded) && rctx.Err() != nil:
		return FetchResult{}, limitErr
	}
	return FetchResult{}, failure(err, r.desc)
}

// importFiles imports the files in the write slot and then stores fetched_to and the state in one transaction
// (section 5.9.3, steps 3 to 5). A failure or a cancel keeps the earlier fetched_to and state.
func (s *Service) importFiles(ctx context.Context, run *jobs.Run, c storage.Connection, req FetchRequest, result FetchResult,
	fetchedTo time.Time, f *storage.FetchRun) error {
	release, err := run.WriteSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	origin := storage.ImportOrigin{ConnectionID: c.ID, Connector: c.Connector, ConnectionAddedAt: c.CreatedAt}
	state := result.State
	var mf *monthFetch
	if months(c.Connector) {
		if mf, err = newMonthFetch(s, run, c, origin, req.State, result.State, f); err != nil {
			return err
		}
	}
	files := result.Files
	for i, file := range files {
		if file.Rows == 0 {
			continue
		}
		step := fmt.Sprintf("Importing %s", file.Kind)
		if !file.Month.IsZero() {
			step = "Importing billing: " + billing.MonthName(file.Month)
		}
		percent := func(p int) int { return (i*100 + p) / len(files) }
		run.Progress(percent(0), step)
		progress := func(p int, _ string) { run.Progress(percent(p), step) }
		if mf != nil && !file.Month.IsZero() {
			if err := mf.importMonth(ctx, file, progress); err != nil {
				return err
			}
			continue
		}
		imp, made, err := s.importFile(ctx, run, origin, file, progress)
		if err != nil {
			return err
		}
		if made {
			f.ImportIDs = append(f.ImportIDs, imp.ID)
			f.Rows[imp.Kind] += imp.RowsNew
		}
	}
	if mf != nil {
		if state, err = mf.state.Encode(); err != nil {
			return err
		}
	}
	return s.opts.Store.SetFetchState(ctx, c.ID, fetchedTo, state)
}

// importFile receives, validates, and commits one file with the built-in profile of its kind, the time zone UTC,
// and the conflict choice skip. made is false for a file with the fingerprint of an earlier import, and for a file
// with no new rows: the fetch cancels that import (section 5.9.3, "No new data").
func (s *Service) importFile(ctx context.Context, run *jobs.Run, origin storage.ImportOrigin, file SourceFile, progress storage.Progress) (storage.Import, bool, error) {
	got, err := s.opts.Ingest.ReceiveFetched(ctx, origin, file.Path)
	if err != nil || got.AlreadyImported {
		return storage.Import{}, false, err
	}
	run.SetImport(got.Import.ID)
	imp, err := s.validateFetched(ctx, got.Import, file, progress)
	if err != nil {
		return storage.Import{}, false, err
	}
	if imp.RowsNew == 0 {
		return storage.Import{}, false, s.cancelNoData(ctx, imp.ID)
	}
	if err := s.commit(ctx, imp.ID, domain.ConflictSkip, progress); err != nil {
		return storage.Import{}, false, err
	}
	imp, err = s.opts.Store.GetImport(ctx, imp.ID)
	return imp, err == nil, err
}

// validateFetched maps and validates a received import of a fetch with the profile and the time zone of its file. The
// default is the profile of the kind and UTC. A failure cancels the import. All rows rejected is a failure.
func (s *Service) validateFetched(ctx context.Context, got storage.Import, file SourceFile, progress storage.Progress) (storage.Import, error) {
	id := got.ID
	fail := func(err error) (storage.Import, error) {
		return storage.Import{}, errors.Join(err, s.opts.Ingest.Cancel(context.WithoutCancel(ctx), id, "the fetch failed"))
	}
	profileID, ok := file.Profile, file.Profile != ""
	if !ok {
		if profileID, ok = profiles[file.Kind]; !ok {
			return fail(fmt.Errorf("the connector wrote a file of the kind %q, which has no profile", file.Kind))
		}
	}
	profile, err := s.opts.Store.GetProfile(ctx, profileID)
	if err != nil {
		return fail(err)
	}
	if got.Kind != file.Kind {
		return fail(domain.Errorf(domain.KindInvalid, "Report this problem. The tool has an error in the connection.",
			"The connection wrote %s data in place of %s data.", got.Kind, file.Kind))
	}
	// A connector file need not have all columns of its profile, for example the OpenCost cost has no ListCost.
	columns := make([]string, len(got.Columns))
	for i, c := range got.Columns {
		columns[i] = c.Name
	}
	mapping, ok := ingest.FitProfile(profile.Mapping, columns)
	if !ok {
		return fail(fmt.Errorf("the profile %s does not fit the file of the connector", profile.ID))
	}
	mapping.SourceTimeZone = cmp.Or(file.TimeZone, "UTC")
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
	return imp, nil
}

// cancelNoData cancels an import of a fetch that adds nothing (section 5.9.3, "No new data").
func (s *Service) cancelNoData(ctx context.Context, id string) error {
	return s.opts.Ingest.Cancel(context.WithoutCancel(ctx), id, "the fetch has no new data")
}

// commit commits an import with the conflict choice. A commit that fails before it starts, for example on a
// cancel, leaves the import validated. commit then cancels it, so that no import of a fetch stays open.
func (s *Service) commit(ctx context.Context, id string, choice domain.ConflictChoice, progress storage.Progress) error {
	err := s.opts.Ingest.Commit(ctx, id, choice, progress)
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
