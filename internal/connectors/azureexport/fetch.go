package azureexport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// provider is the name of the cloud provider in the notes.
const provider = "Azure"

// Fetch reads each watched month whose newest manifest changed (sections 5.12.2 and 5.12.3). Each month becomes
// one folder of data files in req.Dir. The deadline of ctx is the time limit of the read phase.
func (c *Connector) Fetch(ctx context.Context, conn connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if err := ready(cfg, conn.Secret, c.now()); err != nil {
		return connectors.FetchResult{}, err
	}
	state, err := billing.DecodeState(req.State)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	start := req.To
	if start.IsZero() {
		start = c.now()
	}
	watched := billing.WatchedMonths(start, cfg.HistoryMonths)
	from, _ := billing.Period(watched)
	cl := c.client(conn, cfg)
	list, err := cl.scan(ctx, billing.MonthStart(start))
	if err != nil {
		return connectors.FetchResult{}, err
	}
	want := map[time.Time]bool{}
	for _, m := range watched {
		want[m] = true
	}
	newest, otherTypes, err := cl.manifests(ctx, list.candidates, want)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	res := connectors.FetchResult{From: from}
	switch {
	case len(newest) == 0 && otherTypes:
		l := notFocus(cfg.Export)
		return connectors.FetchResult{}, domain.Errorf(domain.KindUpstream, l.Fix, "%s", l.Text)
	case len(list.candidates) == 0:
		res.Notes = append(res.Notes, noFilesYet)
	case len(state.Months) == 0:
		if oldest, ok := oldestWithData(watched, newest); ok && oldest.After(watched[0]) {
			res.Notes = append(res.Notes, billing.NoDataBeforeNote(oldest))
		}
	}
	if err := c.readMonths(ctx, cl, req, watched, newest, list.blobs, &state, &res); err != nil {
		return connectors.FetchResult{}, removeMonths(err, res.Files)
	}
	if res.State, err = state.Encode(); err != nil {
		return connectors.FetchResult{}, removeMonths(err, res.Files)
	}
	return res, nil
}

// removeMonths deletes the folders of the months that the fetch read before the error err. It returns err, joined
// with the errors of the deletion.
func removeMonths(err error, files []connectors.SourceFile) error {
	for _, f := range files {
		if rmErr := removeAll(f.Path); rmErr != nil {
			err = errors.Join(err, rmErr)
		}
	}
	return err
}

// ready gives the error of an empty field or of a SAS token that cannot work.
func ready(cfg Config, secret string, now time.Time) error {
	if lines := fieldLines(cfg); len(lines) > 0 {
		return domain.Errorf(domain.KindInvalid, lines[0].Fix, "%s", lines[0].Text)
	}
	if cfg.Auth != AuthSAS {
		return nil
	}
	lines, ok := sasLines(secret, cfg.Account, cfg.Container, now)
	if !ok {
		return domain.Errorf(domain.KindInvalid, lines[0].Fix, "%s", lines[0].Text)
	}
	return nil
}

func oldestWithData(watched []time.Time, newest map[time.Time]*manifest) (time.Time, bool) {
	for _, m := range watched {
		if newest[m] != nil {
			return m, true
		}
	}
	return time.Time{}, false
}

// check is the change check of a month (section 5.12.2): the name and the ETag of its newest manifest.
func check(m *manifest) map[string]string {
	return map[string]string{"blob": m.blob.Name, "etag": m.blob.ETag}
}

// readMonths downloads the changed months, the oldest first, with the limits of section 5.12.3.
func (c *Connector) readMonths(ctx context.Context, cl *client, req connectors.FetchRequest, watched []time.Time, newest map[time.Time]*manifest,
	blobs map[string]blob, state *billing.State, res *connectors.FetchResult) error {
	dir, progress := req.Dir, billing.Progress(req.Progress)
	limit := billing.Limit{Max: c.maxBytes}
	read := 0
	for _, month := range watched {
		m := newest[month]
		if m == nil || !state.Changed(month, check(m)) {
			continue
		}
		files, err := cl.dataFiles(m, blobs)
		if errors.Is(err, errChanged) {
			res.Notes = append(res.Notes, billing.ChangedNote(provider, month))
			continue
		}
		if err != nil {
			return err
		}
		if err := limit.Take(size(files)); err != nil {
			if errors.Is(err, billing.ErrFirstMonth) {
				return billing.SizeError()
			}
			res.Notes = append(res.Notes, billing.NoteContinues)
			return nil
		}
		if err := billing.CheckFreeSpace(dir, size(files), month); err != nil {
			return err
		}
		folder := filepath.Join(dir, billing.MonthKey(month))
		err = c.readMonth(ctx, cl, m, files, folder, progress)
		switch {
		case err == nil:
			res.Files = append(res.Files, connectors.SourceFile{
				Kind: domain.KindBilling, Path: folder, Rows: -1, Profile: mappings.IDGeneric, TimeZone: "UTC", Month: month,
			})
			state.SetCheck(month, check(m))
			read++
			continue
		case errors.Is(err, errChanged):
			res.Notes = append(res.Notes, billing.ChangedNote(provider, month))
			continue
		case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
			if read == 0 {
				return billing.TimeLimitError()
			}
			res.Notes = append(res.Notes, billing.NoteContinues)
			return nil
		}
		return err
	}
	return nil
}

// readMonth downloads the data files of one month into folder. Then the ETag of the manifest must be the same.
// On an error, it deletes the folder.
func (c *Connector) readMonth(ctx context.Context, cl *client, m *manifest, files []blob, folder string, progress func(string)) (err error) {
	if err := os.Mkdir(folder, 0o700); err != nil {
		return fmt.Errorf("make the folder of %s: %w", billing.MonthName(m.month), err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, removeAll(folder))
		}
	}()
	for i, f := range files {
		progress(billing.ReadingFile(name, m.month, i+1, len(files)))
		if err := cl.download(ctx, f, filepath.Join(folder, baseName(f.Name))); err != nil {
			return err
		}
	}
	now, err := cl.list(ctx, m.blob.Name, 1, false)
	if err != nil {
		return err
	}
	if len(now) == 0 || now[0].Name != m.blob.Name || now[0].ETag != m.blob.ETag {
		return errChanged
	}
	return nil
}

// removeAll deletes a folder of the fetch. Its error is not errChanged, so that the caller sees the first error.
func removeAll(folder string) error {
	if err := os.RemoveAll(folder); err != nil {
		return fmt.Errorf("delete the files of the fetch: %w", err)
	}
	return nil
}
