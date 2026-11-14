package awsexport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// noFilesNote is the note and the test warning of an export with no month yet.
const noFilesNote = "No export files yet. AWS writes the first files up to 24 hours after you create the export."

// Fetch reads each watched month whose manifest changed, the oldest month first (sections 5.12.2 and 5.12.3).
// Each month becomes one folder in req.Dir with the data files of the month, unchanged.
func (c *Connector) Fetch(ctx context.Context, conn connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if line := fieldLine(cfg, conn.Secret); line != nil {
		return connectors.FetchResult{}, domain.Errorf(domain.KindInvalid, line.Fix, "%s", line.Text)
	}
	state, err := billing.DecodeState(req.State)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	months := billing.WatchedMonths(req.To, cfg.HistoryMonths)
	from, _ := billing.Period(months)
	st, err := c.open(ctx, conn, cfg)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	exp, err := st.discover(ctx, cfg.Export)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	res := connectors.FetchResult{From: from}
	switch {
	case exp.layout == layoutAthena:
		return connectors.FetchResult{}, errAthena()
	case len(exp.createNew) > 0:
		return connectors.FetchResult{}, errCreateNew()
	case len(exp.months()) == 0:
		res.Notes = append(res.Notes, noFilesNote)
		res.State, err = state.Encode()
		return res, err
	}
	first := req.From.IsZero() && len(state.Months) == 0
	r := &monthReader{store: st, cfg: cfg, dir: req.Dir, limit: billing.Limit{Max: c.maxBytes}, progress: billing.Progress(req.Progress)}
	if err := r.readMonths(ctx, exp, months, &state, &res); err != nil {
		removeAll(res.Files)
		return connectors.FetchResult{}, err
	}
	if first {
		if oldest := exp.months()[0]; oldest.After(months[0]) && !oldest.After(months[len(months)-1]) {
			res.Notes = append(res.Notes, billing.NoDataBeforeNote(oldest))
		}
	}
	res.State, err = state.Encode()
	if err != nil {
		removeAll(res.Files)
		return connectors.FetchResult{}, err
	}
	return res, nil
}

// monthReader reads the months of one fetch.
type monthReader struct {
	store    *store
	cfg      Config
	dir      string
	limit    billing.Limit
	progress func(string)
}

// readMonths reads each changed month. It adds the files and the notes to res and the new change checks to state.
// A limit stops the read before a month (section 5.12.3).
func (r *monthReader) readMonths(ctx context.Context, exp export, months []time.Time, state *billing.State, res *connectors.FetchResult) error {
	for _, m := range months {
		file, check, err := r.changedMonth(ctx, exp, m, *state)
		err = r.limitError(ctx, err, len(res.Files))
		switch {
		case errors.Is(err, errUnchanged):
			continue
		case errors.Is(err, errChanged):
			res.Notes = append(res.Notes, billing.ChangedNote("AWS", m))
			continue
		case errors.Is(err, billing.ErrStop):
			res.Notes = append(res.Notes, billing.NoteContinues)
			return nil
		case errors.Is(err, billing.ErrFirstMonth):
			return billing.SizeError()
		case err != nil:
			return err
		}
		res.Files = append(res.Files, file)
		state.SetCheck(m, check)
	}
	return nil
}

// errUnchanged is the result of a month with no manifest, or with the change check of the state.
var errUnchanged = errors.New("the month did not change")

// changedMonth reads a month when its manifest has another key or another ETag than the state (section 5.12.2).
func (r *monthReader) changedMonth(ctx context.Context, exp export, m time.Time, state billing.State) (connectors.SourceFile, map[string]string, error) {
	man, ok, err := r.store.manifest(ctx, exp, r.cfg.Export, m)
	if err != nil {
		return connectors.SourceFile{}, nil, err
	}
	check := map[string]string{"key": man.Key, "etag": man.ETag}
	if !ok || !state.Changed(m, check) {
		return connectors.SourceFile{}, nil, errUnchanged
	}
	file, err := r.readMonth(ctx, exp.layout == layoutLegacy, m, man)
	return file, check, err
}

// limitError changes the end of the time limit during a month into ErrStop, or into the error of the time limit when
// the fetch has no month yet. A cancel stays a cancel.
func (r *monthReader) limitError(ctx context.Context, err error, read int) error {
	if err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return err
	}
	if read == 0 {
		return billing.TimeLimitError()
	}
	return billing.ErrStop
}

// readMonth reads one complete version of a month (section 5.12.5, "Read of a month"). It returns errChanged when
// AWS writes the month now. On an error, it deletes the folder of the month.
func (r *monthReader) readMonth(ctx context.Context, legacy bool, month time.Time, man object) (connectors.SourceFile, error) {
	raw, err := r.store.readAll(ctx, man)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	files, err := r.store.parseManifest(raw, legacy, month)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	objects, err := r.dataObjects(ctx, files.keys, man)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	var size int64
	for _, o := range objects {
		size += o.Size
	}
	if err := r.limit.Take(size); err != nil {
		return connectors.SourceFile{}, err
	}
	if err := billing.CheckFreeSpace(r.dir, size, month); err != nil {
		return connectors.SourceFile{}, err
	}
	folder := filepath.Join(r.dir, billing.MonthKey(month))
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return connectors.SourceFile{}, err
	}
	if err := r.download(ctx, folder, month, objects); err != nil {
		return connectors.SourceFile{}, errors.Join(err, os.RemoveAll(folder))
	}
	// A changed ETag of the manifest shows that AWS wrote the month again during the read.
	now, ok, err := r.store.find(ctx, man.Key)
	if err == nil && (!ok || now.ETag != man.ETag) {
		err = errChanged
	}
	if err != nil {
		return connectors.SourceFile{}, errors.Join(err, os.RemoveAll(folder))
	}
	return connectors.SourceFile{
		Kind: domain.KindBilling, Path: folder, Rows: -1, Profile: files.format.profile, TimeZone: "UTC", Month: month,
	}, nil
}

// dataObjects lists each folder of the data files. Each data file must be in the list, and must not be newer than
// the manifest.
func (r *monthReader) dataObjects(ctx context.Context, keys []string, man object) ([]object, error) {
	listed := map[string]object{}
	folders := map[string]bool{}
	for _, key := range keys {
		folder := path.Dir(key) + "/"
		if folders[folder] {
			continue
		}
		folders[folder] = true
		objects, _, err := r.store.list(ctx, folder, "/", 0)
		if err != nil {
			return nil, err
		}
		for _, o := range objects {
			listed[o.Key] = o
		}
	}
	out := make([]object, 0, len(keys))
	for _, key := range keys {
		o, ok := listed[key]
		if !ok || o.LastModified.After(man.LastModified) {
			return nil, errChanged
		}
		out = append(out, o)
	}
	return out, nil
}

// download reads each data file into the folder with its name. It keeps the bytes unchanged.
func (r *monthReader) download(ctx context.Context, folder string, month time.Time, objects []object) error {
	for i, o := range objects {
		r.progress(billing.ReadingFile(name, month, i+1, len(objects)))
		if err := r.downloadOne(ctx, filepath.Join(folder, path.Base(o.Key)), o); err != nil {
			return err
		}
	}
	return nil
}

// downloadOne streams one data file to the disk. A file with another size than the list shows that the month changed.
func (r *monthReader) downloadOne(ctx context.Context, dest string, o object) error {
	body, err := r.store.get(ctx, o)
	if err != nil {
		return err
	}
	defer body.Close()
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	src := &sourceReader{r: io.LimitReader(body, o.Size+1)}
	n, err := f.ReadFrom(src)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if src.err != nil {
		return r.store.failure(ctx, src.err)
	}
	if err != nil {
		return fmt.Errorf("save a file of the export: %w", err)
	}
	if n != o.Size {
		return errChanged
	}
	return nil
}

// sourceReader keeps the error of the network, so that a disk error gets another text.
type sourceReader struct {
	r   io.Reader
	err error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

// removeAll deletes the folders of the months. It runs only after another error.
func removeAll(files []connectors.SourceFile) {
	for _, f := range files {
		_ = os.RemoveAll(f.Path)
	}
}
