package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// Ingester runs the import pipeline on one workspace.
type Ingester struct {
	store *storage.Store
	now   func() time.Time
}

// New returns an ingester that writes to store.
func New(store *storage.Store) *Ingester {
	return &Ingester{store: store, now: func() time.Time { return time.Now().UTC() }}
}

// Received is the result of a new source: a new import in the received
// state, or the earlier import with the same fingerprint.
type Received struct {
	Import          storage.Import
	AlreadyImported bool
}

// input is one source file to receive.
type input struct {
	name string
	open func() (io.ReadCloser, error)
}

// ReceiveUpload receives an uploaded file. It writes the file to the archive
// in chunks and fails when the file is larger than limit bytes.
func (in *Ingester) ReceiveUpload(ctx context.Context, name string, body io.Reader, limit int64) (Received, error) {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if _, ok := formatOf(name); !ok {
		return Received{}, errUnsupported(name)
	}
	open := func() (io.ReadCloser, error) { return io.NopCloser(body), nil }
	return in.receive(ctx, domain.InputUpload, name, []input{{name, open}}, false, limit, nil, false)
}

// ReceivePath receives a local file, or all supported files of a local
// folder and its subfolders as one import.
func (in *Ingester) ReceivePath(ctx context.Context, p string) (Received, error) {
	p, err := expandHome(p)
	if err != nil {
		return Received{}, err
	}
	if !filepath.IsAbs(p) {
		return Received{}, domain.Errorf(domain.KindInvalid, "Give the full path, for example /home/me/billing.csv.", "The path %q is not absolute.", p)
	}
	info, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Received{}, domain.Errorf(domain.KindNotFound, "Check the path.", "Nothing exists at %s.", p)
	}
	if err != nil {
		return Received{}, domain.Errorf(domain.KindInvalid, "Check the path and its permissions.", "Cannot read %s: %v.", p, err)
	}
	name := filepath.Base(p)
	if !info.IsDir() {
		if _, ok := formatOf(name); !ok {
			return Received{}, errUnsupported(name)
		}
		return in.receive(ctx, domain.InputPath, name, []input{fileInput(name, p)}, false, 0, nil, false)
	}
	inputs, err := folderInputs(p)
	if err != nil {
		return Received{}, err
	}
	return in.receive(ctx, domain.InputPath, name, inputs, true, 0, nil, false)
}

// ReceiveFiles receives files that the tool makes itself, for example the sample data set.
func (in *Ingester) ReceiveFiles(ctx context.Context, method domain.InputMethod, name string, files map[string][]byte) (Received, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	inputs := make([]input, len(names))
	for i, n := range names {
		data := files[n]
		inputs[i] = input{n, func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}
	}
	return in.receive(ctx, method, name, inputs, len(inputs) > 1, 0, nil, false)
}

// ReceiveFetched receives one file that a fetch of a connection wrote, with the input method connector (section 5.9.3).
func (in *Ingester) ReceiveFetched(ctx context.Context, origin storage.ImportOrigin, p string) (Received, error) {
	name := filepath.Base(p)
	return in.receive(ctx, domain.InputConnector, name, []input{fileInput(name, p)}, false, 0, &origin, false)
}

// ReceiveMonth receives the file or the folder of one billing month that a fetch wrote, with the input method
// connector. name is the name of the import, for example "AWS billing, September 2026". A folder becomes one import
// (section 5.12.2). It does not stop at the fingerprint of an earlier import, because the fetch compares the
// fingerprint with the state of the month (section 5.12.3, step 3).
func (in *Ingester) ReceiveMonth(ctx context.Context, origin storage.ImportOrigin, p, name string) (Received, error) {
	info, err := os.Stat(p)
	if err != nil {
		return Received{}, fmt.Errorf("read the files of the fetch: %w", err)
	}
	if !info.IsDir() {
		return in.receive(ctx, domain.InputConnector, name, []input{fileInput(filepath.Base(p), p)}, false, 0, &origin, true)
	}
	inputs, err := folderInputs(p)
	if err != nil {
		return Received{}, err
	}
	return in.receive(ctx, domain.InputConnector, name, inputs, true, 0, &origin, true)
}

// expandHome changes a leading "~" into the home folder, like a shell does.
// The server runs on the computer of the user, so it is the same folder.
func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", domain.Errorf(domain.KindInvalid, "Give the full path, for example /home/me/billing.csv.", "The tool cannot find the home folder: %v.", err)
	}
	return filepath.Join(home, p[1:]), nil
}

func fileInput(name, p string) input {
	return input{name, func() (io.ReadCloser, error) { return os.Open(p) }}
}

// folderInputs lists the supported files of a folder and its subfolders,
// sorted by path. It does not include hidden files and folders.
func folderInputs(root string) ([]input, error) {
	var out []input
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if _, ok := formatOf(d.Name()); ok && d.Type().IsRegular() {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			out = append(out, fileInput(filepath.ToSlash(rel), p))
		}
		return nil
	})
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Check the folder and its permissions.", "Cannot read the folder %s: %v.", root, err)
	}
	if len(out) == 0 {
		return nil, domain.Errorf(domain.KindInvalid, "Choose a folder with billing files.",
			"The folder %s has no CSV (.csv), compressed CSV (.csv.gz), or Parquet (.parquet) files.", root)
	}
	slices.SortFunc(out, func(a, b input) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// receive copies the files into the archive, calculates the fingerprint,
// and makes a new import with a proposed mapping (section 5.1, steps 1 to 4).
// With anyFingerprint, an earlier import with the same fingerprint does not stop it.
func (in *Ingester) receive(ctx context.Context, method domain.InputMethod, name string, inputs []input, folder bool, limit int64,
	origin *storage.ImportOrigin, anyFingerprint bool) (Received, error) {
	if err := os.MkdirAll(in.store.ArchiveDir(), 0o700); err != nil {
		return Received{}, fmt.Errorf("make the import archive: %w", err)
	}
	tmp, err := os.MkdirTemp(in.store.ArchiveDir(), ".incoming-")
	if err != nil {
		return Received{}, fmt.Errorf("make the import archive: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	files := make([]storage.SourceFile, len(inputs))
	for i, src := range inputs {
		f, _ := formatOf(src.name)
		files[i] = storage.SourceFile{Name: src.name, Stored: fmt.Sprintf("file-%d%s", i+1, f)}
		if files[i].SizeBytes, files[i].SHA256, err = archiveFile(ctx, src, filepath.Join(tmp, files[i].Stored), limit); err != nil {
			return Received{}, err
		}
	}
	fingerprint := fingerprintOf(files, folder)
	if !anyFingerprint {
		earlier, found, err := in.store.FindImportByFingerprint(ctx, fingerprint)
		if err != nil {
			return Received{}, err
		}
		if found {
			return Received{Import: earlier, AlreadyImported: true}, nil
		}
	}
	id := storage.NewID()
	dir := in.store.ImportArchiveDir(id)
	if err := os.Rename(tmp, dir); err != nil {
		return Received{}, fmt.Errorf("move the files into the import archive: %w", err)
	}
	imp, err := in.newImport(ctx, id, method, name, fingerprint, files, origin)
	if err != nil {
		return Received{}, errors.Join(err, os.RemoveAll(dir))
	}
	return Received{Import: imp}, nil
}

func (in *Ingester) newImport(ctx context.Context, id string, method domain.InputMethod, name, fingerprint string, files []storage.SourceFile, origin *storage.ImportOrigin) (storage.Import, error) {
	t, err := openTable(ctx, in.store.DB(), in.store.ImportArchiveDir(id), files)
	if err != nil {
		return storage.Import{}, err
	}
	columns, preview, err := previewOf(ctx, t)
	if err != nil {
		return storage.Import{}, err
	}
	profiles, err := in.store.ListProfiles(ctx)
	if err != nil {
		return storage.Import{}, err
	}
	kind := kindOf(profiles, t.columns)
	if len(preview) == 0 {
		return storage.Import{}, domain.Errorf(domain.KindInvalid, noRowsFix[kind], "%s has a header row but no data rows.", name)
	}
	mapping, profileID, err := in.proposal(ctx, t, preview, kind)
	if err != nil {
		return storage.Import{}, err
	}
	if column, ok := nestedColumn(mapping, t.columns, preview); ok {
		return storage.Import{}, domain.Errorf(domain.KindInvalid,
			"Export the billing data with flat columns. In BigQuery, run a query that selects each value as its own column, "+
				"for example service.description AS service_description, and save the result as CSV. "+
				"The Google Cloud guide of the documentation has the full query.",
			"The column %q holds nested data, for example {\"id\": …, \"description\": …}. The tool reads only flat columns.", column)
	}
	imp := storage.Import{
		ID: id, Kind: kind, SourceName: name, Fingerprint: fingerprint, InputMethod: method, MappingProfileID: profileID,
		Mapping: &mapping, CreatedAt: in.now(), Files: files, Columns: columns, PreviewRows: preview, Origin: origin,
	}
	if err := in.store.CreateImport(ctx, imp); err != nil {
		return storage.Import{}, err
	}
	return in.store.GetImport(ctx, id)
}

// keyFields are the billing fields that name a provider, an account, a service, a SKU, a region, or a resource.
var keyFields = []domain.BillingField{
	domain.FieldProviderName, domain.FieldBillingAccountID, domain.FieldSubAccountID, domain.FieldServiceName,
	domain.FieldSkuID, domain.FieldRegionID, domain.FieldResourceID,
}

// nestedColumn returns a source column of a key field of the mapping that holds a JSON object in the preview rows. A
// BigQuery download of the billing export table has such columns, for example service with
// {"id": "C7E2-9256-1C43", "description": "Vertex AI"}. Tags can be a JSON object, so they do not count.
func nestedColumn(m domain.Mapping, columns []string, preview [][]string) (string, bool) {
	for _, f := range m.Fields {
		if !slices.Contains(keyFields, f.Field) {
			continue
		}
		for _, c := range f.Columns {
			i := slices.Index(columns, c)
			if i < 0 {
				continue
			}
			for _, row := range preview {
				if v := strings.TrimSpace(row[i]); strings.HasPrefix(v, "{") && json.Valid([]byte(v)) {
					return c, true
				}
			}
		}
	}
	return "", false
}

// noRowsFix tells the user how to export a file of the kind with data rows.
var noRowsFix = map[domain.ImportKind]string{
	domain.KindBilling:   "Export a period that has costs.",
	domain.KindMetrics:   "Export a period that has samples.",
	domain.KindInventory: "Export a period that has records.",
}

// kindOf returns the kind of a new file. A saved user profile whose columns are all in the header decides it,
// because the user made that profile for files like this one. Else the header names decide (section 5.1.8).
func kindOf(profiles []storage.MappingProfile, columns []string) domain.ImportKind {
	kind, fields := domain.DetectKind(columns), 0
	for _, p := range profiles {
		if p.BuiltIn || len(p.Mapping.Fields) <= fields || !slices.ContainsFunc(p.Mapping.Fields, func(f domain.FieldMapping) bool { return len(f.Columns) > 0 }) {
			continue
		}
		if fitted, ok := FitProfile(p.Mapping, columns); ok && len(fitted.Fields) == len(p.Mapping.Fields) {
			kind, fields = p.Mapping.ImportKind(), len(p.Mapping.Fields)
		}
	}
	return kind
}

// SuggestKind returns the kind that a new billing import seems to have, or "". The import has no cost or date
// column that the tool knows, but the header names give all required fields of a metrics or an inventory file.
func SuggestKind(imp storage.Import) domain.ImportKind {
	if imp.Kind != domain.KindBilling || imp.State != domain.ImportReceived || imp.Mapping == nil {
		return ""
	}
	for _, f := range imp.Mapping.Fields {
		if f.Field == domain.FieldChargePeriodStart || f.Field == domain.FieldBilledCost {
			return ""
		}
	}
	columns := make([]string, len(imp.Columns))
	for i, c := range imp.Columns {
		columns[i] = c.Name
	}
	for _, kind := range []domain.ImportKind{domain.KindMetrics, domain.KindInventory} {
		if proposeFromHeader(columns, kind).Validate() == nil {
			return kind
		}
	}
	return ""
}

// proposal returns the proposed mapping of a file of the kind, and the profile that it comes from.
func (in *Ingester) proposal(ctx context.Context, t *table, preview [][]string, kind domain.ImportKind) (domain.Mapping, string, error) {
	profiles, err := in.store.ListProfiles(ctx)
	if err != nil {
		return domain.Mapping{}, "", err
	}
	mapping, profileID := propose(profiles, t.columns, kind)
	if t.commaFree && mapping.DecimalSeparator == "" && commaAmounts(mapping, t.columns, preview) {
		mapping.DecimalSeparator = domain.DecimalComma
	}
	if kind == domain.KindBilling && mapping.SourceTimeZone != "UTC" && utcDays(mapping, t.columns, preview) {
		mapping.SourceTimeZone = "UTC"
	}
	return mapping, profileID, nil
}

// ChangeKind gives an import in the received, mapped, or validated state a new
// kind and a new proposed mapping for that kind (section 5.1.8). The import is
// received again. The same kind is no change, so it writes no event.
func (in *Ingester) ChangeKind(ctx context.Context, id string, kind domain.ImportKind) (storage.Import, error) {
	if !kind.Valid() {
		return storage.Import{}, domain.Errorf(domain.KindInvalid, "Use the file type billing, metrics, or inventory.", "%q is not a file type.", kind)
	}
	imp, err := in.store.GetImport(ctx, id)
	if err != nil || imp.Kind == kind {
		return imp, err
	}
	if !imp.State.CanMoveTo(domain.ImportReceived) {
		return storage.Import{}, domain.Errorf(domain.KindConflict, "Start a new import of the file.",
			"Import %s is %s, so its file type cannot change.", id, imp.State)
	}
	t, err := openTable(ctx, in.store.DB(), in.store.ImportArchiveDir(id), imp.Files)
	if err != nil {
		return storage.Import{}, err
	}
	mapping, profileID, err := in.proposal(ctx, t, imp.PreviewRows, kind)
	if err != nil {
		return storage.Import{}, err
	}
	if err := in.store.ChangeImportKind(ctx, id, mapping, profileID); err != nil {
		return storage.Import{}, err
	}
	if err := os.Remove(in.RejectedRowsPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return storage.Import{}, fmt.Errorf("delete the old rejected rows: %w", err)
	}
	return in.store.GetImport(ctx, id)
}

// archiveFile copies one source file in chunks while it calculates the
// SHA-256 hash. With a limit above zero, a larger file fails.
func archiveFile(ctx context.Context, src input, dst string, limit int64) (int64, string, error) {
	r, err := src.open()
	if err != nil {
		return 0, "", domain.Errorf(domain.KindInvalid, "Check the file and its permissions.", "Cannot read %s: %v.", src.name, err)
	}
	defer func() { _ = r.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, "", fmt.Errorf("write %s to the import archive: %w", src.name, err)
	}
	var reader io.Reader = &contextReader{ctx: ctx, r: r}
	if limit > 0 {
		reader = io.LimitReader(reader, limit+1)
	}
	h := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(out, h), reader, make([]byte, 1<<20))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return 0, "", fmt.Errorf("write %s to the import archive: %w", src.name, err)
	}
	if limit > 0 && n > limit {
		return 0, "", domain.Errorf(domain.KindTooLarge, "Import the file from a local path, or raise the upload limit in the settings.",
			"The file %s is larger than the upload limit of %d bytes.", src.name, limit)
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// contextReader stops a long copy when the context ends.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// fingerprintOf is the file hash, or for a folder the hash of the sorted file hashes.
func fingerprintOf(files []storage.SourceFile, folder bool) string {
	if !folder {
		return files[0].SHA256
	}
	hashes := make([]string, len(files))
	for i, f := range files {
		hashes[i] = f.SHA256
	}
	slices.Sort(hashes)
	sum := sha256.Sum256([]byte(strings.Join(hashes, "\n")))
	return hex.EncodeToString(sum[:])
}

const (
	previewRows   = 20
	columnSamples = 3
)

var errStop = errors.New("stop")

func previewOf(ctx context.Context, t *table) ([]storage.SourceColumn, [][]string, error) {
	preview := [][]string{}
	err := t.each(ctx, func(r sourceRow, _ float64) error {
		if len(preview) == previewRows {
			return errStop
		}
		preview = append(preview, r.values)
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return nil, nil, err
	}
	columns := make([]storage.SourceColumn, len(t.columns))
	for i, name := range t.columns {
		samples := []string{}
		for _, row := range preview {
			if v := strings.TrimSpace(row[i]); v != "" && len(samples) < columnSamples {
				samples = append(samples, row[i])
			}
		}
		columns[i] = storage.SourceColumn{Name: name, Samples: samples}
	}
	return columns, preview, nil
}

// SetMapping accepts a mapping for an import in the received, mapped, or
// validated state. With saveAs, it also saves the mapping as a new profile.
func (in *Ingester) SetMapping(ctx context.Context, id string, m domain.Mapping, profileID, saveAs string) (storage.Import, error) {
	imp, err := in.store.GetImport(ctx, id)
	if err != nil {
		return storage.Import{}, err
	}
	if !imp.State.CanMoveTo(domain.ImportMapped) {
		return storage.Import{}, domain.Errorf(domain.KindConflict, "Start a new import of the file.",
			"Import %s is %s, so its mapping cannot change.", id, imp.State)
	}
	columns := make([]string, len(imp.Columns))
	for i, c := range imp.Columns {
		columns[i] = c.Name
	}
	if _, err := newNormalizer(m, columns); err != nil {
		return storage.Import{}, err
	}
	if profileID != "" {
		if _, err := in.store.GetProfile(ctx, profileID); errors.Is(err, storage.ErrNotFound) {
			return storage.Import{}, domain.Errorf(domain.KindInvalid, "Choose a saved profile, or send no profile ID.",
				"Mapping profile %s does not exist.", profileID)
		} else if err != nil {
			return storage.Import{}, err
		}
	}
	if saveAs != "" {
		p, err := in.store.CreateProfile(ctx, mappings.Profile{Name: saveAs, Mapping: m})
		if err != nil {
			return storage.Import{}, err
		}
		profileID = p.ID
	}
	if err := in.store.SetImportMapping(ctx, id, m, profileID); err != nil {
		return storage.Import{}, err
	}
	// A new mapping discards the earlier validation, and with it the rejected rows.
	if err := os.Remove(in.RejectedRowsPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return storage.Import{}, fmt.Errorf("delete the old rejected rows: %w", err)
	}
	return in.store.GetImport(ctx, id)
}

// SetMappingAndUpdateProfile accepts a mapping like SetMapping and writes it,
// with the name, to the saved profile. The import flow uses it when the user
// returns to an earlier step and changes the match after the flow saved that profile.
func (in *Ingester) SetMappingAndUpdateProfile(ctx context.Context, id string, m domain.Mapping, profileID, name string) (storage.Import, error) {
	if profileID == "" || strings.TrimSpace(name) == "" {
		return storage.Import{}, domain.Errorf(domain.KindInvalid, "Send the profile ID and the profile name, or do not ask to update a profile.",
			"A profile update needs a profile ID and a name.")
	}
	imp, err := in.SetMapping(ctx, id, m, profileID, "")
	if err != nil {
		return storage.Import{}, err
	}
	if _, err := in.store.UpdateProfile(ctx, profileID, mappings.Profile{Name: strings.TrimSpace(name), Mapping: m}); err != nil {
		return storage.Import{}, err
	}
	return imp, nil
}

// Cancel cancels an import before its commit. It writes nothing and deletes
// the archive copy.
func (in *Ingester) Cancel(ctx context.Context, id, note string) error {
	if err := in.store.CancelImport(ctx, id, note); err != nil {
		return err
	}
	return in.removeArchive(id)
}

func (in *Ingester) removeArchive(id string) error {
	if err := os.RemoveAll(in.store.ImportArchiveDir(id)); err != nil {
		return fmt.Errorf("delete the archive of import %s: %w", id, err)
	}
	return nil
}

// RejectedRowsPath returns the path of the rejected-rows CSV file of an import.
func (in *Ingester) RejectedRowsPath(id string) string {
	return filepath.Join(in.store.ImportArchiveDir(id), rejectedFile)
}

// Commit writes a validated import (section 5.1, step 8). The choice cancel
// cancels the import. If the rows conflict with active records, choice must
// be replace or skip.
func (in *Ingester) Commit(ctx context.Context, id string, choice domain.ConflictChoice, progress storage.Progress) error {
	if choice == domain.ConflictCancel {
		return in.Cancel(ctx, id, "cancelled at the conflict question")
	}
	imp, err := in.store.Recompare(ctx, id)
	if err != nil {
		return err
	}
	if imp.NeedsChoice() && choice == "" {
		return errChoiceNeeded(imp)
	}
	if err := in.store.StartCommit(ctx, id); err != nil {
		return err
	}
	err = in.store.CommitImport(ctx, id, choice, progress)
	if err == nil {
		return nil
	}
	to, note := domain.ImportFailed, "the commit failed: "+err.Error()
	if ctx.Err() != nil {
		to, note = domain.ImportCancelled, "the commit job was cancelled"
	}
	return errors.Join(err, in.store.EndCommit(context.WithoutCancel(ctx), id, to, note))
}

func errChoiceNeeded(imp storage.Import) error {
	return domain.Errorf(domain.KindInvalid, "Commit again with the conflict choice replace, skip, or cancel.", "%s", imp.ConflictDetail())
}

// CheckCommit reports why an import cannot start a commit with the choice.
func (in *Ingester) CheckCommit(ctx context.Context, id string, choice domain.ConflictChoice) error {
	imp, err := in.store.GetImport(ctx, id)
	if err != nil {
		return err
	}
	name := imp.SourceName
	switch imp.State {
	case domain.ImportValidated:
	case domain.ImportCommitting:
		return domain.Errorf(domain.KindConflict, "Wait until the import ends.", "The import of %s has not ended yet.", name)
	case domain.ImportReceived, domain.ImportMapped:
		return domain.Errorf(domain.KindConflict, "Match the columns and check the rows first.", "The rows of %s are not checked yet.", name)
	case domain.ImportCommitted:
		return domain.Errorf(domain.KindConflict, "Open that import to see its rows.", "%s is already imported.", name)
	default:
		return domain.Errorf(domain.KindConflict, "Start a new import of the file.", "The import of %s is %s, so it cannot import its rows.", name, imp.State)
	}
	if choice == "" && imp.NeedsChoice() {
		return errChoiceNeeded(imp)
	}
	return nil
}

// Delete deletes a committed import and its archive copy. It returns the months that the next fetch of a connection
// reads again.
func (in *Ingester) Delete(ctx context.Context, id string, progress storage.Progress) ([]time.Time, error) {
	months, err := in.store.DeleteImport(ctx, id, progress)
	if err != nil {
		return nil, err
	}
	return months, in.removeArchive(id)
}
