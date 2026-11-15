package bigquery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/sourcefile"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// timeZone is the source time zone of the rows: Google Cloud bills its days in Pacific time (section 5.1.4).
const timeZone = "America/Los_Angeles"

// noDataNote is the note of a table with no rows in the watched months.
const noDataNote = "No export data yet. Google Cloud writes the first rows some hours after you create the export."

// writeBatch is the number of rows that the connector gives to the file writer at one time.
const writeBatch = 1000

// errRowLimit is the error of a month query whose rows, with the credit rows, pass the row limit of the fetch.
var errRowLimit = errors.New("the rows of the fetch pass the row limit")

// Fetch reads each watched month whose row count or newest export_time changed, the oldest month first, and writes
// one gzip CSV file for each (sections 5.12.2, 5.12.3, and 5.12.7).
func (c *Connector) Fetch(ctx context.Context, conn connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	ref, err := cfg.tableRef()
	if err != nil {
		return connectors.FetchResult{}, err
	}
	state, err := billing.DecodeState(req.State)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	cl, err := c.newClient(ctx, conn, cfg, ref)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if err := cl.signIn(ctx); err != nil {
		return connectors.FetchResult{}, err
	}
	t, err := cl.describe(ctx)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	start := req.To
	if start.IsZero() {
		start = c.now()
	}
	months := billing.WatchedMonths(start, cfg.HistoryMonths)
	checks, err := cl.changes(ctx, t, cfg, months[0])
	if err != nil {
		return connectors.FetchResult{}, err
	}
	res := connectors.FetchResult{From: months[0]}
	if !slices.ContainsFunc(months, func(m time.Time) bool { return checks[m] != nil }) {
		res.Notes = append(res.Notes, noDataNote)
	}
	if note := firstFetchNote(state, months, checks); note != "" {
		res.Notes = append(res.Notes, note)
	}
	r := monthReader{c: c, cl: cl, t: t, cfg: cfg, dir: req.Dir, start: start, limit: billing.Limit{Max: c.maxRows}, progress: billing.Progress(req.Progress)}
	for _, m := range months {
		check, ok := checks[m]
		if !ok || !state.Changed(m, check) {
			continue
		}
		file, err := r.read(ctx, m, check)
		if errors.Is(err, billing.ErrStop) {
			res.Notes = append(res.Notes, billing.NoteContinues)
			break
		}
		if err != nil {
			removeFiles(res.Files)
			return connectors.FetchResult{}, err
		}
		if file.Path != "" {
			res.Files = append(res.Files, file)
		}
		state.SetCheck(m, check)
	}
	if res.State, err = state.Encode(); err != nil {
		removeFiles(res.Files)
		return connectors.FetchResult{}, err
	}
	return res, nil
}

// firstFetchNote is the note of a first fetch whose oldest watched months have no rows (section 5.12.3).
func firstFetchNote(state billing.State, months []time.Time, checks map[time.Time]map[string]string) string {
	if len(state.Months) > 0 {
		return ""
	}
	if _, ok := checks[months[0]]; ok {
		return ""
	}
	for _, m := range months[1:] {
		if _, ok := checks[m]; ok {
			return billing.NoDataBeforeNote(m)
		}
	}
	return ""
}

// changes runs the change query from the oldest watched month. It returns the change check of each invoice month:
// the row count and the newest export_time in microseconds.
func (cl *client) changes(ctx context.Context, t table, cfg Config, oldest time.Time) (map[time.Time]map[string]string, error) {
	out := map[time.Time]map[string]string{}
	_, err := cl.query(ctx, t.changeRequest(oldest, cfg.limitBytes()), func(row []string) error {
		if len(row) != 3 {
			return errNotBigQuery
		}
		m, err := time.Parse("200601", row[0])
		if _, cerr := strconv.ParseInt(row[1], 10, 64); err != nil || cerr != nil {
			return errNotBigQuery
		}
		out[m] = map[string]string{"rows": row[1], "last_export": row[2]}
		return nil
	})
	if err != nil {
		return nil, queryError(err, cfg, t.ref, "the watched months")
	}
	return out, nil
}

// monthReader reads the changed months of one fetch within the row limit.
type monthReader struct {
	c        *Connector
	cl       *client
	t        table
	cfg      Config
	dir      string
	start    time.Time
	limit    billing.Limit // the row counts of the change query
	written  int64         // the rows in the files, with the credit rows
	months   int           // the months that the files hold
	progress func(string)
}

// read writes the file of one month. It returns billing.ErrStop when the month passes a limit and an earlier month
// fits. A month with no rows gives a SourceFile with no path.
func (r *monthReader) read(ctx context.Context, m time.Time, check map[string]string) (connectors.SourceFile, error) {
	rows, _ := strconv.ParseInt(check["rows"], 10, 64)
	if err := r.limit.Take(rows); err != nil {
		return connectors.SourceFile{}, r.stop(err)
	}
	r.progress(billing.ReadingMonth(name, m))
	file, err := r.write(ctx, m)
	switch {
	case errors.Is(err, errRowLimit):
		return connectors.SourceFile{}, r.stop(billing.ErrStop)
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		if r.months == 0 {
			return connectors.SourceFile{}, billing.TimeLimitError()
		}
		return connectors.SourceFile{}, billing.ErrStop
	case err != nil:
		return connectors.SourceFile{}, queryError(err, r.cfg, r.t.ref, billing.MonthName(m))
	}
	r.months++
	return file, nil
}

// stop is the error of a month that passes the row limit: the error of the connector for the first month.
func (r *monthReader) stop(err error) error {
	if r.months == 0 {
		return billing.RowsError()
	}
	return err
}

// write runs the month query and writes its rows to <dir>/<month>/. An error or a month with no rows deletes the
// folder.
func (r *monthReader) write(ctx context.Context, m time.Time) (file connectors.SourceFile, err error) {
	dir := filepath.Join(r.dir, billing.MonthKey(m))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return connectors.SourceFile{}, fmt.Errorf("make the folder of %s: %w", billing.MonthName(m), err)
	}
	defer func() {
		if file.Path == "" {
			_ = os.RemoveAll(dir)
		}
	}()
	w, err := sourcefile.Create(dir, ID, r.start, domain.KindBilling, header)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	written := r.written
	batch := make([][]string, 0, writeBatch)
	_, err = r.cl.query(ctx, r.t.monthRequest(m, r.cfg.limitBytes()), func(row []string) error {
		if len(row) != len(header) {
			return errNotBigQuery
		}
		if written++; written > r.c.maxRows {
			return errRowLimit
		}
		if batch = append(batch, row); len(batch) < writeBatch {
			return nil
		}
		err := w.Write(batch)
		batch = batch[:0]
		return err
	})
	if err == nil {
		err = w.Write(batch)
	}
	if err != nil {
		w.Discard()
		return connectors.SourceFile{}, err
	}
	file, ok, err := w.Close()
	if err != nil || !ok {
		return connectors.SourceFile{}, err
	}
	r.written = written
	file.Profile, file.TimeZone, file.Month = mappings.IDGeneric, timeZone, m
	return file, nil
}

// queryError is the error of a failed query for the user (section 5.12.7, "Errors"). what is the month of the query,
// for example "September 2026". The error never shows the SQL text or the message of BigQuery.
func queryError(err error, cfg Config, ref TableRef, what string) error {
	var s *statusError
	if !errors.As(err, &s) {
		return err
	}
	switch {
	case s.code == http.StatusBadRequest && s.reason == "bytesBilledLimitExceeded":
		return domain.Errorf(domain.KindUpstream, FixQueryLimit, "The query of %s reads more than %d GB.", what, cfg.QueryLimitGB)
	case s.code == http.StatusForbidden:
		return domain.Errorf(domain.KindUpstream, fmt.Sprintf("Give this account the role BigQuery Job User on the project %s.", ref.Project),
			"This account cannot run queries in the project %s (403).", ref.Project)
	}
	return domain.Errorf(domain.KindUpstream, "Report this problem.", "BigQuery refused the query of %s (%d).", what, s.code)
}

// removeFiles deletes the folders of the months that the fetch read before an error.
func removeFiles(files []connectors.SourceFile) {
	for _, f := range files {
		_ = os.RemoveAll(filepath.Dir(f.Path))
	}
}

// Fixes of the query limit. The CLI changes them into a command (section 9).
const (
	FixQueryLimit  = "Increase the query limit in Settings."
	FixDryRunLimit = "Increase the query limit, or use the standard export."
)
