package connectors

import (
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// fake is a connector that writes one metrics file with one sample for each day of its period.
type fake struct {
	id        string
	localOnly bool
	// block makes Fetch wait until its context ends, or until release closes.
	block    chan struct{}
	started  chan struct{}
	mu       sync.Mutex
	fetches  []FetchRequest
	testErr  error
	fetchErr error
}

func newFake() *fake { return &fake{id: "fake"} }

func (f *fake) ID() string            { return f.id }
func (f *fake) Permissions() []string { return []string{"Read the fake API."} }
func (f *fake) AllowedOperations() []Operation {
	return []Operation{{Method: "GET", Path: "<base>/api"}}
}
func (f *fake) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindMetrics} }

func (f *fake) Describe() Description {
	return Description{
		Name: "Fake", Description: "A fake for tests.", DefaultIntervalHours: 24, MaxIntervalHours: 168, LocalOnly: f.localOnly,
		Fields: []Field{
			{Name: "url", Label: "Address", Type: FieldURL, Default: "http://127.0.0.1:9999", Required: true},
			{Name: "auth", Label: "Sign-in", Type: FieldSelect, Default: "none", Options: []string{"none", "basic", "bearer"}},
			{Name: "secret", Label: "Password or token", Type: FieldSecret},
			{Name: "ca_file", Label: "CA file", Type: FieldPath, Default: "", LocalPath: true},
			{Name: "label_keys", Label: "Label keys", Type: FieldList, Default: []string{"app"}},
		},
	}
}

func (f *fake) Check(config json.RawMessage) []FieldError {
	var c struct {
		LabelKeys []string `json:"label_keys"`
	}
	if err := json.Unmarshal(config, &c); err != nil || len(c.LabelKeys) > 2 {
		return []FieldError{{Field: "label_keys", Text: "label_keys must have at most 2 keys."}}
	}
	return nil
}

func (f *fake) Target(config json.RawMessage) string {
	var c struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(config, &c)
	return strings.TrimPrefix(c.URL, "http://")
}

func (f *fake) Test(_ context.Context, c Connection) (TestResult, error) {
	if f.testErr != nil {
		return TestResult{}, f.testErr
	}
	if c.Secret == "bad" {
		return TestResult{Lines: []TestLine{{State: TestFailed, Text: "The server refused the credentials (401).", Fix: "Check the token."}}}, nil
	}
	return TestResult{Lines: []TestLine{{State: TestPassed, Text: "Connected to Fake."}}}, nil
}

// fakeDays is the number of days that a first fetch reads.
const fakeDays = 3

func (f *fake) Fetch(ctx context.Context, _ Connection, req FetchRequest) (FetchResult, error) {
	f.mu.Lock()
	f.fetches = append(f.fetches, req)
	f.mu.Unlock()
	if f.fetchErr != nil {
		return FetchResult{}, f.fetchErr
	}
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.block != nil {
		select {
		case <-ctx.Done():
			return FetchResult{}, ctx.Err()
		case <-f.block:
		}
	}
	to := req.To.Truncate(24 * time.Hour)
	from := req.From
	if from.IsZero() {
		from = to.AddDate(0, 0, -fakeDays)
	}
	var rows [][]string
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		rows = append(rows, []string{"i-web-1", d.Format(time.RFC3339), domain.MetricCPU, "42.5", "percent", ""})
	}
	if len(rows) == 0 {
		return FetchResult{FetchedTo: to, State: json.RawMessage(`{"n":1}`)}, nil
	}
	p := filepath.Join(req.Dir, "fake-"+req.To.Format("20060102T1504Z")+".metrics.csv.gz")
	if err := writeGzipCSV(p, append([][]string{{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"}}, rows...)); err != nil {
		return FetchResult{}, err
	}
	return FetchResult{
		Files: []SourceFile{{Kind: domain.KindMetrics, Path: p, Rows: len(rows)}}, FetchedTo: to, From: from,
		State: json.RawMessage(`{"n":1}`), Notes: []string{"A note of the fake."},
	}, nil
}

func writeGzipCSV(p string, rows [][]string) error {
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	w := csv.NewWriter(gz)
	if err := w.WriteAll(rows); err != nil {
		return err
	}
	return errors.Join(gz.Close(), f.Close())
}

type env struct {
	s     *Service
	store *storage.Store
	queue *jobs.Queue
	fake  *fake
	now   time.Time
}

func newEnv(t *testing.T, local bool, conns ...Connector) *env {
	t.Helper()
	t.Setenv(secrets.StoreEnvVar, "file")
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	queue := jobs.New(store, log)
	t.Cleanup(func() {
		queue.Close()
		_ = store.Close()
	})
	f := newFake()
	if len(conns) == 0 {
		conns = []Connector{f}
	}
	s, err := New(Options{
		Store: store, Ingest: ingest.New(store), Jobs: queue, Secrets: secrets.New(store.Dir()), Connectors: conns,
		Analyze: func(context.Context, *jobs.Run) error { return nil }, Local: local, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{s: s, store: store, queue: queue, fake: f, now: time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)}
	s.now = func() time.Time { return e.now }
	return e
}

func (e *env) create(t *testing.T, in Input) View {
	t.Helper()
	if in.Connector == "" {
		in.Connector = "fake"
	}
	v, err := e.s.Create(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (e *env) wait(t *testing.T, j storage.Job) storage.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done, err := e.queue.Wait(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func (e *env) lastFetch(t *testing.T, id string) storage.FetchRun {
	t.Helper()
	list, err := e.store.ListFetchRuns(context.Background(), id, 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("got %v, %v", list, err)
	}
	return list[0]
}

func fieldTexts(err error) string {
	var c *ConfigError
	if !errors.As(err, &c) {
		return "not a config error: " + fmt.Sprint(err)
	}
	return c.Error()
}

func TestCreateGivesDefaultsAndChecksFields(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	if v.Name != "Fake" || v.IntervalHours != 24 || v.Target != "127.0.0.1:9999" || v.Ready || !v.HasSecret || v.SecretSet {
		t.Fatalf("got %+v", v)
	}
	if !strings.Contains(string(v.Config), `"label_keys":["app"]`) || v.SecretEnv != "CCD_SECRET_CONNECTION_"+strings.ToUpper(v.ID)+"_SECRET" {
		t.Fatalf("got %s, %s", v.Config, v.SecretEnv)
	}
	if second := e.create(t, Input{}); second.Name != "Fake 2" {
		t.Fatalf("got the name %q", second.Name)
	}
	name := "fake"
	if _, err := e.s.Create(ctx, Input{Connector: "fake", Name: &name}); !isType(err, ProblemNameTaken) {
		t.Fatalf("a name in another case: got %v", err)
	}
	marker := "MARKER-1234"
	cases := []struct {
		in   Input
		want string
	}{
		{Input{Connector: "nosuch"}, "The connection type must be one of: fake."},
		{Input{Connector: "fake", Config: map[string]any{marker: "x"}}, "The settings have a field that is not known."},
		{Input{Connector: "fake", Config: map[string]any{"url": "https://" + marker + ":pw@host"}}, "The address must not contain a user name or a password."},
		{Input{Connector: "fake", Config: map[string]any{"url": "http://prom.example.com"}}, "The address must use https for a host that is not local."},
		{Input{Connector: "fake", Config: map[string]any{"url": "https://h/?q=" + marker}}, "The address must not contain a query."},
		{Input{Connector: "fake", Config: map[string]any{"url": "ftp://h"}}, "The address must start with http:// or https://, for example http://127.0.0.1:9999."},
		{Input{Connector: "fake", Config: map[string]any{"url": "http://127.0.0.1:9999//prom"}}, "The address must not contain a double slash in its path."},
		{Input{Connector: "fake", Config: map[string]any{"url": "http://127.0.0.1:9999/prom//"}}, "The address must not contain a double slash in its path."},
		{Input{Connector: "fake", Config: map[string]any{"url": "http://127.0.0.1:9999/a/../prom/"}}, "The address must not contain the parts . or .. in its path."},
		{Input{Connector: "fake", Config: map[string]any{"url": "http://127.0.0.1:9999/a/."}}, "The address must not contain the parts . or .. in its path."},
		{Input{Connector: "fake", Config: map[string]any{"url": "http://127.0.0.1:9999/a%2Fb"}}, "The address must not contain %2F in its path."},
		{Input{Connector: "fake", Config: map[string]any{"auth": marker}}, "The sign-in must be one of: none, basic, bearer."},
		{Input{Connector: "fake", Config: map[string]any{"label_keys": []any{"a", "b", "c"}}}, "label_keys must have at most 2 keys."},
		// A field error and an error of the check of the connector show together (section 8.1).
		{Input{Connector: "fake", Config: map[string]any{"auth": marker, "label_keys": []any{"a", "b", "c"}}}, "The sign-in must be one of: none, basic, bearer. label_keys must have at most 2 keys."},
		{Input{Connector: "fake", IntervalHours: ptr(169)}, "The interval must be a whole number of hours from 0 to 168."},
	}
	for _, c := range cases {
		_, err := e.s.Create(ctx, c.in)
		if got := fieldTexts(err); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.in, got, c.want)
		}
		if strings.Contains(fmt.Sprint(err), marker) {
			t.Errorf("the error repeats a value: %v", err)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func isType(err error, typ string) bool {
	e, ok := domain.AsError(err)
	return ok && e.Type == typ
}

func TestUnknownFieldListsTheFields(t *testing.T) {
	e := newEnv(t, true)
	_, err := e.s.Create(context.Background(), Input{Connector: "fake", Config: map[string]any{"MARKER-1234": "x"}})
	var c *ConfigError
	if !errors.As(err, &c) || c.Fix() != "Use only these fields: url, auth, ca_file, label_keys." {
		t.Fatalf("got %v", err)
	}
}

// pathFake has a required field with an empty default, as a connector program can have.
type pathFake struct{ *fake }

func (f pathFake) Describe() Description {
	d := f.fake.Describe()
	d.Fields = []Field{{Name: "path", Label: "File", Type: FieldPath, Default: "", Required: true}}
	return d
}

func TestCreateKeepsARequiredFieldWithAnEmptyDefaultEmpty(t *testing.T) {
	e := newEnv(t, true, pathFake{newFake()})
	ctx := context.Background()
	v := e.create(t, Input{})
	if string(v.Config) != `{"path":""}` {
		t.Fatalf("got %s", v.Config)
	}
	var c *ConfigError
	_, err := e.s.Create(ctx, Input{Connector: "fake", Config: map[string]any{"path": " "}})
	if !errors.As(err, &c) || len(c.Errors) != 1 || c.Errors[0].Field != "path" || c.Errors[0].Text != "The file must not be empty." {
		t.Fatalf("a create with an empty value: got %v", err)
	}
	_, _, err = e.s.Change(ctx, v.ID, Input{Config: map[string]any{}})
	if !errors.As(err, &c) || len(c.Errors) != 1 || c.Errors[0].Field != "path" {
		t.Fatalf("a change with no value: got %v", err)
	}
	v, _, err = e.s.Change(ctx, v.ID, Input{Config: map[string]any{"path": "/data/list.json"}})
	if err != nil || string(v.Config) != `{"path":"/data/list.json"}` {
		t.Fatalf("got %v, %s", err, v.Config)
	}
}

func TestDockerIntervalText(t *testing.T) {
	err := checkInterval(Description{Name: "Docker", MaxIntervalHours: 2}, 3)
	if got := fieldTexts(err); got != "The interval must be 0, 1, or 2 hours for Docker." {
		t.Fatalf("got %q", got)
	}
}

func TestChangeOfAddressOrAuthDeletesTheSecret(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{Config: map[string]any{"auth": "basic"}})
	if _, err := e.s.SetSecret(ctx, v.ID, "pw"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Test(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	// The same address with other letter case is no change.
	v, removed, err := e.s.Change(ctx, v.ID, Input{Config: map[string]any{"auth": "basic", "url": "HTTP://127.0.0.1:9999"}})
	if err != nil || removed || !v.SecretSet {
		t.Fatalf("got %+v, %v, %v", v, removed, err)
	}
	if v.Test != nil {
		t.Fatal("a change of the config kept the test")
	}
	v, removed, err = e.s.Change(ctx, v.ID, Input{Config: map[string]any{"auth": "basic", "url": "http://127.0.0.1:9999/"}})
	if err != nil || removed || !v.SecretSet {
		t.Fatalf("a slash at the end: got %+v, %v, %v", v, removed, err)
	}
	v, removed, err = e.s.Change(ctx, v.ID, Input{Config: map[string]any{"auth": "basic", "url": "http://127.0.0.1:9998"}})
	if err != nil || !removed || v.SecretSet {
		t.Fatalf("a new port: got %+v, %v, %v", v, removed, err)
	}
	if _, err := e.s.SetSecret(ctx, v.ID, "pw"); err != nil {
		t.Fatal(err)
	}
	v, removed, err = e.s.Change(ctx, v.ID, Input{Config: map[string]any{"auth": "bearer", "url": "http://127.0.0.1:9998"}})
	if err != nil || !removed || v.SecretSet {
		t.Fatalf("basic to bearer: got %+v, %v, %v", v, removed, err)
	}
	if _, err := e.s.SetSecret(ctx, v.ID, "token"); err != nil {
		t.Fatal(err)
	}
	if v, removed, err = e.s.Change(ctx, v.ID, Input{Name: ptr("Other"), Config: map[string]any{"auth": "bearer", "url": "http://127.0.0.1:9998"}}); err != nil || removed || !v.SecretSet || v.Name != "Other" {
		t.Fatalf("a new name: got %+v, %v, %v", v, removed, err)
	}
}

func TestSecretFromTheEnvironment(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	t.Setenv(v.SecretEnv, "from-env")
	if _, err := e.s.SetSecret(ctx, v.ID, "pw"); !isKind(err, domain.KindConflict) {
		t.Fatalf("set: got %v", err)
	}
	if _, err := e.s.RemoveSecret(ctx, v.ID); !isKind(err, domain.KindConflict) {
		t.Fatalf("remove: got %v", err)
	}
	got, err := e.s.Get(ctx, v.ID)
	if err != nil || got.SecretStore != secrets.StoreEnv || !got.SecretSet {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func isKind(err error, kind domain.ErrorKind) bool {
	e, ok := domain.AsError(err)
	return ok && e.Kind == kind
}

func TestLocalFilesNeedALocalServer(t *testing.T) {
	local := newFake()
	local.id, local.localOnly = "local", true
	e := newEnv(t, false, newFake(), local)
	ctx := context.Background()
	if _, err := e.s.Create(ctx, Input{Connector: "local"}); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("a local-only connector: got %v", err)
	}
	if _, err := e.s.Create(ctx, Input{Connector: "fake", Config: map[string]any{"ca_file": "/tmp/ca.pem"}}); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("a CA file: got %v", err)
	}
	v := e.create(t, Input{})
	if !v.Available {
		t.Fatalf("a connection with no local file: got %+v", v)
	}
	for _, info := range e.s.Connectors() {
		if info.ID == "local" && (info.Available || info.Reason != NeedsLocalServer) {
			t.Fatalf("got %+v", info)
		}
	}
	// A connection that a local server saved is not available on this server: test, fetch, and the schedule skip it.
	c, err := e.store.GetConnection(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.Config = json.RawMessage(`{"url":"http://127.0.0.1:9999","auth":"none","ca_file":"/tmp/ca.pem","label_keys":["app"]}`)
	if err := e.store.UpdateConnection(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	if saved, err := e.store.SetConnectionTest(ctx, v.ID, json.RawMessage(`[{"state":"passed","text":"ok"}]`), e.now, c.UpdatedAt); err != nil || !saved {
		t.Fatalf("got %v, %v", saved, err)
	}
	if _, err := e.s.Test(ctx, v.ID); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("test: got %v", err)
	}
	if _, err := e.s.Fetch(ctx, v.ID, TriggerManual); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("fetch: got %v", err)
	}
	if started := e.s.Tick(ctx); len(started) != 0 {
		t.Fatalf("the schedule started %d fetches", len(started))
	}
	got, err := e.s.Get(ctx, v.ID)
	if err != nil || got.Available || got.Reason != NeedsLocalServer {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestTestStoresTheResult(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	if _, err := e.s.SetSecret(ctx, v.ID, "bad"); err != nil {
		t.Fatal(err)
	}
	r, err := e.s.Test(ctx, v.ID)
	if err != nil || r.Ready() {
		t.Fatalf("got %+v, %v", r, err)
	}
	if _, err := e.s.SetSecret(ctx, v.ID, "good"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.s.Get(ctx, v.ID); got.Test != nil || got.Ready {
		t.Fatalf("a new secret kept the test: %+v", got)
	}
	if r, err = e.s.Test(ctx, v.ID); err != nil || !r.Ready() {
		t.Fatalf("got %+v, %v", r, err)
	}
	got, err := e.s.Get(ctx, v.ID)
	if err != nil || !got.Ready || got.TestedAt == nil || !got.TestedAt.Equal(e.now) || got.NextFetchAt == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	e.fake.testErr = ErrBlocked
	if r, err = e.s.Test(ctx, v.ID); err != nil || r.Ready() || r.Lines[0].Fix != "Report this problem. The tool has an error in the Fake connection." {
		t.Fatalf("a blocked request: got %+v, %v", r, err)
	}
}

func TestFetchImportsAndStoresTheState(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	j, err := e.s.Fetch(ctx, v.ID, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if j = e.wait(t, j); j.Status != domain.JobSucceeded || j.NextJobID == "" {
		t.Fatalf("got %+v", j)
	}
	f := e.lastFetch(t, v.ID)
	day := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	if f.Status != domain.JobSucceeded || f.Trigger != "manual" || len(f.ImportIDs) != 1 || f.Rows[domain.KindMetrics] != fakeDays ||
		f.PeriodTo == nil || !f.PeriodTo.Equal(day) || f.PeriodFrom == nil || !f.PeriodFrom.Equal(day.AddDate(0, 0, -fakeDays)) {
		t.Fatalf("got %+v", f)
	}
	imp, err := e.store.GetImport(ctx, f.ImportIDs[0])
	if err != nil || imp.InputMethod != domain.InputConnector || imp.State != domain.ImportCommitted || imp.Origin == nil ||
		imp.Origin.ConnectionID != v.ID || imp.Origin.Connector != "fake" || !imp.Origin.ConnectionAddedAt.Equal(v.CreatedAt) || imp.SourceTimeZone != "UTC" {
		t.Fatalf("got %+v, %v", imp, err)
	}
	c, err := e.store.GetConnection(ctx, v.ID)
	if err != nil || c.FetchedTo == nil || !c.FetchedTo.Equal(day) || string(c.State) != `{"n":1}` {
		t.Fatalf("got %+v, %v", c, err)
	}
	// The next fetch starts at fetched_to. The same day gives no rows, so no import.
	e.now = e.now.Add(time.Minute)
	j, err = e.s.Fetch(ctx, v.ID, TriggerCLI)
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, j)
	f = e.lastFetch(t, v.ID)
	if f.Status != domain.JobSucceeded || len(f.ImportIDs) != 0 || len(f.Rows) != 0 || slices.Contains(f.Notes, NoNewData) || !e.fake.fetches[1].From.Equal(day) {
		t.Fatalf("got %+v, %+v", f, e.fake.fetches)
	}
}

func TestRepeatedFetchOfOneFileMakesNoImport(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	e.wait(t, must(e.s.Fetch(ctx, v.ID, TriggerManual)))
	// A fetch that reads the same period again writes the same file.
	c, _ := e.store.GetConnection(ctx, v.ID)
	if err := e.store.SetFetchState(ctx, v.ID, c.FetchedTo.AddDate(0, 0, -fakeDays), nil); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.wait(t, must(e.s.Fetch(ctx, v.ID, TriggerManual)))
	f := e.lastFetch(t, v.ID)
	if f.Status != domain.JobSucceeded || len(f.ImportIDs) != 0 || slices.Contains(f.Notes, NoNewData) {
		t.Fatalf("got %+v", f)
	}
}

func TestFetchWithOnlyKnownRowsCancelsItsImport(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	e.wait(t, must(e.s.Fetch(ctx, v.ID, TriggerManual)))
	// A fetch that reads the last 2 of the 3 days again writes another file, but each row is a duplicate.
	c, _ := e.store.GetConnection(ctx, v.ID)
	if err := e.store.SetFetchState(ctx, v.ID, c.FetchedTo.AddDate(0, 0, -2), nil); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	j := e.wait(t, must(e.s.Fetch(ctx, v.ID, TriggerManual)))
	f := e.lastFetch(t, v.ID)
	if j.Status != domain.JobSucceeded || j.NextJobID != "" || f.Status != domain.JobSucceeded || len(f.ImportIDs) != 0 ||
		slices.Contains(f.Notes, NoNewData) {
		t.Fatalf("got %+v, %+v", j, f)
	}
	imp, err := e.store.GetImport(ctx, j.ImportID)
	if err != nil || imp.State != domain.ImportCancelled {
		t.Fatalf("got %+v, %v", imp, err)
	}
}

func TestFetchOfTheCLIStartsNoAnalysisRun(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	j := e.wait(t, must(e.s.Fetch(ctx, v.ID, TriggerCLI)))
	if f := e.lastFetch(t, v.ID); j.Status != domain.JobSucceeded || j.NextJobID != "" || len(f.ImportIDs) != 1 {
		t.Fatalf("got %+v, %+v", j, f)
	}
	list, err := e.store.ListJobs(ctx, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range list {
		if j.Kind == domain.JobAnalysisRun {
			t.Fatalf("got the analysis job %+v", j)
		}
	}
}

func must(j storage.Job, err error) storage.Job {
	if err != nil {
		panic(err)
	}
	return j
}

func TestCancelInTheReadPhaseKeepsFetchedTo(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.fake.block, e.fake.started = make(chan struct{}), make(chan struct{}, 1)
	v := e.create(t, Input{})
	j, err := e.s.Fetch(ctx, v.ID, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	<-e.fake.started
	// The read phase holds no write slot, so a job of the queue runs during it.
	other, err := e.queue.Submit(ctx, domain.JobImportCommit, "", func(context.Context, *jobs.Run) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if other = e.wait(t, other); other.Status != domain.JobSucceeded {
		t.Fatalf("got %+v", other)
	}
	// A second request returns the same job.
	if again, err := e.s.Fetch(ctx, v.ID, TriggerManual); err != nil || again.ID != j.ID {
		t.Fatalf("got %+v, %v", again, err)
	}
	if _, err := e.queue.Cancel(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if j = e.wait(t, j); j.Status != domain.JobCancelled {
		t.Fatalf("got %+v", j)
	}
	f := e.lastFetch(t, v.ID)
	c, _ := e.store.GetConnection(ctx, v.ID)
	if f.Status != domain.JobCancelled || f.Error != nil || c.FetchedTo != nil {
		t.Fatalf("got %+v, %+v", f, c)
	}
	imports, _ := e.store.ListImports(ctx)
	if len(imports) != 0 {
		t.Fatalf("got %d imports", len(imports))
	}
}

func TestCancelInTheImportPhaseWritesNothing(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	// A job of the queue holds the write slot, so the fetch waits to import.
	hold, release := make(chan struct{}), make(chan struct{})
	if _, err := e.queue.Submit(ctx, domain.JobImportCommit, "", func(context.Context, *jobs.Run) error {
		close(hold)
		<-release
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	<-hold
	j, err := e.s.Fetch(ctx, v.ID, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ := e.queue.Get(ctx, j.ID)
		if got.Message == "Waiting to import" && got.Status == domain.JobRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fetch does not wait for the write slot: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := e.queue.Cancel(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	if j = e.wait(t, j); j.Status != domain.JobCancelled {
		t.Fatalf("got %+v", j)
	}
	c, _ := e.store.GetConnection(ctx, v.ID)
	imports, _ := e.store.ListImports(ctx)
	if c.FetchedTo != nil || len(imports) != 0 {
		t.Fatalf("got %+v and %d imports", c, len(imports))
	}
}

func TestReadLimitAndBlockedRequest(t *testing.T) {
	if got := failure(fmt.Errorf("get: %w", ErrBlocked), Description{Name: "Prometheus"}); got.Detail != "The tool blocked a request that this connection does not need." ||
		got.Fix != "Report this problem. The tool has an error in the Prometheus connection." {
		t.Fatalf("got %+v", got)
	}
}

func TestDeleteRestoreAndPurge(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.fake.block, e.fake.started = make(chan struct{}), make(chan struct{}, 1)
	v := e.create(t, Input{})
	if _, err := e.s.SetSecret(ctx, v.ID, "pw"); err != nil {
		t.Fatal(err)
	}
	j, err := e.s.Fetch(ctx, v.ID, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	<-e.fake.started
	if err := e.s.Remove(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if j = e.wait(t, j); j.Status != domain.JobCancelled {
		t.Fatalf("the delete did not cancel the fetch: %+v", j)
	}
	if _, err := e.s.Get(ctx, v.ID); !isKind(err, domain.KindNotFound) {
		t.Fatalf("got %v", err)
	}
	// A new connection takes the name. The restore then fails.
	e.fake.block = nil
	other := e.create(t, Input{})
	if other.Name != "Fake" {
		t.Fatalf("got %q", other.Name)
	}
	if _, err := e.s.Restore(ctx, v.ID); !isType(err, ProblemNameTaken) {
		t.Fatalf("got %v", err)
	}
	if _, _, err := e.s.Change(ctx, other.ID, Input{Name: ptr("Other")}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.s.Restore(ctx, v.ID); err != nil || got.Name != "Fake" || !got.SecretSet {
		t.Fatalf("got %+v, %v", got, err)
	}
	// The next delete removes the earlier deleted connection permanently, with its secret and its fetch rows.
	if err := e.s.Remove(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Remove(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.GetConnection(ctx, v.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if runs, _ := e.store.ListFetchRuns(ctx, v.ID, 10); len(runs) != 0 {
		t.Fatalf("got %d fetch rows", len(runs))
	}
	if value, _, _ := secrets.New(e.store.Dir()).Get(secrets.ConnectionSecret(v.ID)); value != "" {
		t.Fatal("the secret stayed")
	}
	if err := e.s.PurgeDeleted(ctx); err != nil {
		t.Fatal(err)
	}
	if ids, _ := e.store.DeletedConnectionIDs(ctx); len(ids) != 0 {
		t.Fatalf("got %v", ids)
	}
}

func TestScheduleStartsOneFetchWhenDue(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	never := e.create(t, Input{IntervalHours: ptr(0)})
	if started := e.s.Tick(ctx); len(started) != 0 {
		t.Fatal("a connection with no test fetched")
	}
	for _, id := range []string{v.ID, never.ID} {
		if _, err := e.s.Test(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	e.fake.block, e.fake.started = make(chan struct{}), make(chan struct{}, 2)
	started := e.s.Tick(ctx)
	if len(started) != 1 {
		t.Fatalf("got %d fetches", len(started))
	}
	<-e.fake.started
	// The fetch runs, so the next minute starts no second fetch.
	e.now = e.now.Add(time.Minute)
	if again := e.s.Tick(ctx); len(again) != 0 {
		t.Fatalf("got %d fetches", len(again))
	}
	close(e.fake.block)
	e.wait(t, started[0])
	if f := e.lastFetch(t, v.ID); f.Trigger != "schedule" {
		t.Fatalf("got %+v", f)
	}
	e.now = e.now.Add(23 * time.Hour)
	if again := e.s.Tick(ctx); len(again) != 0 {
		t.Fatal("a fetch before the interval")
	}
	// Many missed intervals give one fetch.
	e.now = e.now.Add(100 * time.Hour)
	again := e.s.Tick(ctx)
	if len(again) != 1 {
		t.Fatalf("got %d fetches", len(again))
	}
	e.wait(t, again[0])
}
