//go:build unix

package program

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

type serviceEnv struct {
	s     *connectors.Service
	store *storage.Store
	queue *jobs.Queue
	// on are the programs that are on.
	on []connectors.Connector
}

func newService(t *testing.T, local bool, on ...connectors.Connector) *serviceEnv {
	t.Helper()
	t.Setenv(secrets.StoreEnvVar, "file")
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	queue := jobs.New(store, log)
	t.Cleanup(func() {
		queue.Close()
		_ = store.Close()
	})
	e := &serviceEnv{store: store, queue: queue, on: on}
	e.s, err = connectors.New(connectors.Options{
		Store: store, Ingest: ingest.New(store), Jobs: queue, Secrets: secrets.New(store.Dir()),
		Programs: func() []connectors.Connector { return e.on },
		Analyze:  func(context.Context, *jobs.Run) error { return nil }, Local: local, Log: log,
		Now: func() time.Time { return testTime },
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *serviceEnv) create(t *testing.T, connector string, config map[string]any) connectors.View {
	t.Helper()
	v, err := e.s.Create(context.Background(), connectors.Input{Connector: connector, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// fetch runs a fetch to its end and returns the job and the last fetch row.
func (e *serviceEnv) fetch(t *testing.T, id string) (storage.Job, storage.FetchRun) {
	t.Helper()
	ctx := context.Background()
	j, err := e.s.Fetch(ctx, id, connectors.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if j, err = e.queue.Wait(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	runs, err := e.store.ListFetchRuns(ctx, id, 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("got %+v, %v", runs, err)
	}
	return j, runs[0]
}

func TestExampleProgramTestAndFetchThroughTheService(t *testing.T) {
	ctx := context.Background()
	bin := build(t, "../../../examples/plugins/static_inventory", "static_inventory", "")
	prog, err := Load(ctx, install(t, bin, "static_inventory", "inventory"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	e := newService(t, true, prog)
	var listed bool
	for _, c := range e.s.Connectors() {
		listed = listed || c.ID == "custom.static_inventory" && c.Description.Group == connectors.GroupProgram && c.Available
	}
	if !listed {
		t.Fatalf("the program is not in the list: %+v", e.s.Connectors())
	}
	resources, err := filepath.Abs("../../../examples/plugins/static_inventory/testdata/resources.json")
	if err != nil {
		t.Fatal(err)
	}
	v := e.create(t, "custom.static_inventory", map[string]any{"path": resources})
	if v.Name != "Static inventory" || v.Target != resources || v.IntervalHours != 24 {
		t.Fatalf("got %+v", v)
	}
	result, err := e.s.Test(ctx, v.ID)
	if err != nil || !result.Ready() || len(result.Lines) != 1 || result.Lines[0].Text != "The file has 3 resources." {
		t.Fatalf("got %+v, %v", result, err)
	}
	j, f := e.fetch(t, v.ID)
	if j.Status != domain.JobSucceeded || len(f.ImportIDs) != 1 || f.Rows[domain.KindInventory] != 3 {
		t.Fatalf("got %+v, %+v", j, f)
	}
	imp, err := e.store.GetImport(ctx, f.ImportIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if imp.Kind != domain.KindInventory || imp.State != domain.ImportCommitted || imp.MappingProfileID != "generic-inventory" ||
		imp.SourceName != "custom.static_inventory-20261107T1000Z.inventory.csv.gz" {
		t.Fatalf("got %+v", imp)
	}

	// A disable leaves the connection and its import, but the connection is not available.
	e.on = nil
	v, err = e.s.Get(ctx, v.ID)
	if err != nil || v.Available || v.Reason != "Needs the plugin static_inventory. Enable it in Settings > Plugins." {
		t.Fatalf("got %+v, %v", v, err)
	}
	if _, err := e.s.Fetch(ctx, v.ID, connectors.TriggerManual); err == nil {
		t.Fatal("a fetch of a program that is off must fail")
	}
}

func TestProgramConnectionNeedsALocalServer(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	e := newService(t, false, prog)
	_, err := e.s.Create(context.Background(), connectors.Input{Connector: "custom.bad", Config: map[string]any{}})
	if de, ok := domain.AsError(err); !ok || de.Kind != domain.KindForbidden || de.Type != connectors.ProblemLocalFilesOff {
		t.Fatalf("got %v", err)
	}
}

func TestCrashKeepsFetchedTo(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	e := newService(t, true, prog)
	v := e.create(t, "custom.bad", map[string]any{"mode": "crash"})
	j, f := e.fetch(t, v.ID)
	if j.Status != domain.JobFailed || f.Error == nil || f.Error.Detail != "The program bad stopped with an error." || len(f.ImportIDs) != 0 {
		t.Fatalf("got %+v, %+v", j, f)
	}
	c, err := e.store.GetConnection(context.Background(), v.ID)
	if err != nil || c.FetchedTo != nil {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestPathEscapeStartsNoImport(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	e := newService(t, true, prog)
	v := e.create(t, "custom.bad", map[string]any{"mode": "absolute"})
	j, f := e.fetch(t, v.ID)
	if j.Status != domain.JobFailed || f.Error == nil || !strings.Contains(f.Error.Detail, "outside its fetch folder") || len(f.ImportIDs) != 0 {
		t.Fatalf("got %+v, %+v", j, f)
	}
}

func TestCancelOfTheFetchJobStopsTheProcess(t *testing.T) {
	prog, p := mustBadProgram(t, Options{}, defaultLimits)
	e := newService(t, true, prog)
	ctx := context.Background()
	v := e.create(t, "custom.bad", map[string]any{"mode": "sleep"})
	j, err := e.s.Fetch(ctx, v.ID, connectors.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	pid := waitPID(t, p.Dir)
	start := time.Now()
	if _, err := e.queue.Cancel(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if j, err = e.queue.Wait(ctx, j.ID); err != nil || j.Status != domain.JobCancelled {
		t.Fatalf("got %+v, %v", j, err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("the cancel took %s", d)
	}
	checkStopped(t, pid)
}
