package program

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/sourcefile"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	connectorv1 "github.com/PanGan21/cloud-cost-detective/proto/connector/v1"
)

// Limits of the result of a program (section 5.11.6, rules 7 and 8).
const (
	maxState = 1 << 20
	maxLines = 30
	maxNotes = 20
)

func (p *Program) ID() string            { return p.plugin.ID() }
func (p *Program) Permissions() []string { return p.plugin.Manifest.Permissions }

// AllowedOperations is empty: the host cannot see the requests of the program.
func (p *Program) AllowedOperations() []connectors.Operation { return []connectors.Operation{} }
func (p *Program) Produces() []domain.ImportKind             { return p.produces }
func (p *Program) Describe() connectors.Description          { return p.desc }

// Check returns nil. The core checks the fields, and the program reports other problems in Test.
func (p *Program) Check(json.RawMessage) []connectors.FieldError { return nil }

func (p *Program) Target(config json.RawMessage) string {
	return target(config, p.target, p.plugin.Name)
}

func (p *Program) Test(ctx context.Context, c connectors.Connection) (connectors.TestResult, error) {
	var resp *connectorv1.TestResponse
	err := p.call(ctx, p.limits.test, c.Secret, func(ctx context.Context, client connectorv1.ConnectorClient) error {
		var err error
		resp, err = client.Test(ctx, &connectorv1.TestRequest{ConfigJson: c.Config, Secret: c.Secret})
		return err
	})
	if err != nil {
		return connectors.TestResult{}, err
	}
	var result connectors.TestResult
	for _, l := range resp.Lines[:min(len(resp.Lines), maxLines)] {
		result.Lines = append(result.Lines, connectors.TestLine{
			State: testState(l.State), Text: p.text(l.Text, c.Secret), Fix: p.text(l.Fix, c.Secret),
			Field: p.lineField(l.Field), Transient: l.Transient,
		})
	}
	return result, nil
}

// testState gives a state that is not known the state failed, so that a wrong answer never makes a connection ready.
func testState(s string) connectors.TestState {
	state := connectors.TestState(s)
	if !slices.Contains(state.Values(), state) {
		return connectors.TestFailed
	}
	return state
}

// lineField keeps a field name only for a field of the program. The secret field becomes "secret", the same as
// for a built-in connector.
func (p *Program) lineField(name string) string {
	i := slices.IndexFunc(p.desc.Fields, func(f connectors.Field) bool { return f.Name == name })
	switch {
	case name == "" || i < 0:
		return ""
	case p.desc.Fields[i].Type == connectors.FieldSecret:
		return "secret"
	}
	return name
}

func (p *Program) text(s, secret string) string { return limitText(clean(redact(s, secret))) }

func (p *Program) Fetch(ctx context.Context, c connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	dir, err := filepath.Abs(req.Dir)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	var resp *connectorv1.FetchResponse
	err = p.call(ctx, p.limits.fetch, c.Secret, func(ctx context.Context, client connectorv1.ConnectorClient) error {
		var err error
		resp, err = client.Fetch(ctx, &connectorv1.FetchRequest{
			ConfigJson: c.Config, Secret: c.Secret, FromUnix: unix(req.From), ToUnix: unix(req.To), StateJson: req.State, Dir: dir,
		})
		return err
	})
	if err != nil {
		return connectors.FetchResult{}, err
	}
	// call killed the process group of the program before it returned, so on Unix no process of the program can
	// change the files after the checks.
	if len(resp.StateJson) > maxState || len(resp.StateJson) > 0 && !json.Valid(resp.StateJson) {
		return connectors.FetchResult{}, domain.Errorf(domain.KindUpstream, fixAuthor, "The program %s gave a fetch state that is not valid JSON or is larger than 1 MB.", p.plugin.Name)
	}
	files, err := p.files(dir, req.To, resp.Files)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	result := connectors.FetchResult{Files: files, State: resp.StateJson}
	if resp.FetchedToUnix != 0 {
		result.FetchedTo = time.Unix(resp.FetchedToUnix, 0).UTC()
	}
	for _, n := range resp.Notes[:min(len(resp.Notes), maxNotes)] {
		result.Notes = append(result.Notes, p.text(n, c.Secret))
	}
	return result, nil
}

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// files checks each file of the program and moves it to the name of section 5.9.1 in a new folder of dir
// (section 5.11.6, rules 5 and 6). The new folder keeps the moves from replacing a file of the program.
func (p *Program) files(dir string, start time.Time, files []*connectorv1.SourceFile) ([]connectors.SourceFile, error) {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	seen := map[domain.ImportKind]bool{}
	var checked []connectors.SourceFile
	for _, f := range files {
		kind := domain.ImportKind(f.Kind)
		problem, check := p.fileProblem(realDir, dir, f.Path, kind, seen)
		if problem != "" {
			p.opts.Log.Warn("connector program gave a file that is not valid", "plugin", p.plugin.Name, "check", check, "kind", limitText(clean(f.Kind)))
			return nil, domain.Errorf(domain.KindUpstream, fixAuthor, "The program %s gave %s.", p.plugin.Name, problem)
		}
		seen[kind] = true
		checked = append(checked, connectors.SourceFile{Kind: kind, Path: filepath.Join(dir, f.Path), Rows: int(max(f.Rows, -1))})
	}
	if len(checked) == 0 {
		return nil, nil
	}
	out, err := os.MkdirTemp(dir, "files-")
	if err != nil {
		return nil, err
	}
	for i, f := range checked {
		to := filepath.Join(out, sourcefile.Name(p.ID(), start, f.Kind))
		if err := os.Rename(f.Path, to); err != nil {
			return nil, err
		}
		checked[i].Path = to
	}
	return checked, nil
}

// fileProblem checks one file of a fetch (section 5.11.6, rule 5). It returns the end of the text of the
// failure, for example "a file outside its fetch folder", and the name of the check for the log.
func (p *Program) fileProblem(realDir, dir, path string, kind domain.ImportKind, seen map[domain.ImportKind]bool) (problem, check string) {
	switch {
	case !slices.Contains(p.produces, kind):
		return "a file of a kind that is not in produces of its plugin.yaml", "kind"
	case seen[kind]:
		return "two files of the same kind", "kind two times"
	case !filepath.IsLocal(path):
		return "a file outside its fetch folder", "local path"
	}
	full := filepath.Join(dir, path)
	info, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "a file that does not exist", "missing"
	case err != nil:
		return "a file that cannot be read", "read"
	case !info.Mode().IsRegular():
		return "a link or a folder in place of a file", "regular file"
	case info.Size() > p.opts.FileLimit:
		return "a file larger than the upload size limit", "size"
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "a file that cannot be read", "read"
	}
	if rel, err := filepath.Rel(realDir, real); err != nil || !filepath.IsLocal(rel) {
		return "a file outside its fetch folder", "inside"
	}
	return "", ""
}
