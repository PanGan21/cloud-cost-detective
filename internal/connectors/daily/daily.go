// Package daily is the read phase of a connector that reads whole UTC days,
// the oldest day first, with the limits of section 5.9.3 ("Days and limits").
// The Prometheus and OpenCost connectors use it.
package daily

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/sourcefile"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Limits of section 5.9.3.
const (
	MaxRows     = 5_000_000
	HistoryDays = 60
)

const day = 24 * time.Hour

// ErrRowLimit is the error of a ReadDay that has more rows than its budget.
var ErrRowLimit = errors.New("the day has more rows than the limit")

// NoteContinues is the note of a fetch that stopped at a limit.
const NoteContinues = "The fetch continues at the next run."

// Rows are the rows of one day for each kind.
type Rows map[domain.ImportKind][][]string

// Run is one read phase.
type Run struct {
	Connector string              // the connector ID, for the file names
	Start     time.Time           // the start of the fetch, for the file names
	Dir       string              // the folder of the files
	Kinds     []domain.ImportKind // the kinds of the files, in order
	Headers   [][]string          // the header row of each kind
	MaxRows   int                 // the most rows of all files
	DayFix    string              // the fix when one day passes a limit
	// ReadDay reads [from, to), which is one UTC day or a part of it. budget is the number of rows
	// that the files can still take. It returns ErrRowLimit when the day has more rows than budget.
	ReadDay func(ctx context.Context, from, to time.Time, budget int) (Rows, error)
	// Ping sends one small request. Read calls it for an empty period, so that a fetch with no days still
	// fails when the server does not answer.
	Ping func(ctx context.Context) error
}

// Period applies the 60-day rule of section 5.9.6 to the start of a period that ends at to.
// fetchedTo is zero when the connection has no fetched_to. The note is not empty when the period lost days.
func Period(fetchedTo, to time.Time) (from time.Time, note string) {
	oldest := to.Add(-HistoryDays * day)
	if fetchedTo.IsZero() {
		return oldest, ""
	}
	if !fetchedTo.Before(oldest) {
		return fetchedTo, ""
	}
	return oldest, fmt.Sprintf("The fetch reads only the last %d days. Data from %s to %s is not in the workspace.",
		HistoryDays, fetchedTo.UTC().Format("Jan 2"), oldest.Add(-time.Nanosecond).UTC().Format("Jan 2"))
}

// Read reads the days of [from, to) and writes their rows. FetchedTo of the result is the end of the
// last day that the files hold. A limit stops the read before a day and keeps the earlier days.
// The deadline of ctx is the time limit of the read phase. A cancel of ctx is not a limit.
func (r Run) Read(ctx context.Context, from, to time.Time) (connectors.FetchResult, error) {
	if !from.Before(to) && r.Ping != nil {
		if err := r.Ping(ctx); err != nil {
			return connectors.FetchResult{}, err
		}
	}
	files, err := r.create()
	if err != nil {
		return connectors.FetchResult{}, err
	}
	res := connectors.FetchResult{FetchedTo: from, From: from}
	written := 0
	for start := from; start.Before(to); {
		end := start.Truncate(day).Add(day)
		if to.Before(end) {
			end = to
		}
		rows, err := r.ReadDay(ctx, start, end, r.MaxRows-written)
		if err == nil {
			n := 0
			for _, kind := range rows {
				n += len(kind)
			}
			if written+n > r.MaxRows {
				err = ErrRowLimit
			}
			written += n
		}
		if err != nil {
			limit := limit(ctx, err)
			if limit == "" {
				discard(files)
				return connectors.FetchResult{}, err
			}
			if start.Equal(from) {
				discard(files)
				return connectors.FetchResult{}, domain.Errorf(domain.KindUpstream, r.DayFix, "%s", limit)
			}
			res.Notes = append(res.Notes, NoteContinues)
			break
		}
		for i, kind := range r.Kinds {
			if err := files[i].Write(rows[kind]); err != nil {
				discard(files)
				return connectors.FetchResult{}, err
			}
		}
		res.FetchedTo = end
		start = end
	}
	var closeErr error
	for _, f := range files {
		file, ok, err := f.Close()
		closeErr = errors.Join(closeErr, err)
		if ok {
			res.Files = append(res.Files, file)
		}
	}
	if closeErr != nil {
		for _, f := range res.Files {
			closeErr = errors.Join(closeErr, os.Remove(f.Path))
		}
		return connectors.FetchResult{}, closeErr
	}
	return res, nil
}

// limit returns the text of a limit that stopped the day, or "" for another error.
func limit(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, ErrRowLimit):
		return "One day of data has more than 5,000,000 rows."
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "One day of data took more than 15 minutes."
	}
	return ""
}

func (r Run) create() ([]*sourcefile.Writer, error) {
	var files []*sourcefile.Writer
	for i, kind := range r.Kinds {
		f, err := sourcefile.Create(r.Dir, r.Connector, r.Start, kind, r.Headers[i])
		if err != nil {
			discard(files)
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

func discard(files []*sourcefile.Writer) {
	for _, f := range files {
		f.Discard()
	}
}
