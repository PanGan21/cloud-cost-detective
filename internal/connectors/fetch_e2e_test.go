package connectors_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/docker"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/kubernetes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/opencost"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// fetchEnv is a workspace with the service of one real connector and a clock that the test moves.
type fetchEnv struct {
	workspace
	s   *connectors.Service
	now time.Time
}

func newFetchEnv(t *testing.T, c connectors.Connector, now time.Time) *fetchEnv {
	t.Helper()
	t.Setenv(secrets.StoreEnvVar, "file")
	e := &fetchEnv{workspace: openWorkspace(t), now: now}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := connectors.New(connectors.Options{
		Store: e.store, Ingest: e.in, Jobs: e.queue, Secrets: secrets.New(e.store.Dir()), Connectors: []connectors.Connector{c},
		Analyze: func(context.Context, *jobs.Run) error { return nil }, Local: true, Log: log, Now: func() time.Time { return e.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	e.s = s
	return e
}

func (e *fetchEnv) create(t *testing.T, connector string, config map[string]any) string {
	t.Helper()
	v, err := e.s.Create(context.Background(), connectors.Input{Connector: connector, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	return v.ID
}

// fetch runs one fetch to its end and returns its row and its imports.
func (e *fetchEnv) fetch(t *testing.T, id string) (storage.FetchRun, []storage.Import) {
	t.Helper()
	ctx := context.Background()
	j, err := e.s.Fetch(ctx, id, connectors.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if j, err = e.queue.Wait(ctx, j.ID); err != nil || j.Status != domain.JobSucceeded {
		t.Fatalf("got %+v, %v", j, err)
	}
	runs, err := e.store.ListFetchRuns(ctx, id, 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("got %+v, %v", runs, err)
	}
	var imports []storage.Import
	for _, importID := range runs[0].ImportIDs {
		imp, err := e.store.GetImport(ctx, importID)
		if err != nil {
			t.Fatal(err)
		}
		imports = append(imports, imp)
	}
	return runs[0], imports
}

func (e *fetchEnv) connection(t *testing.T, id string) storage.Connection {
	t.Helper()
	c, err := e.store.GetConnection(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// checkImport checks the parts of an import that each fetch sets (section 5.9.3, step 3).
func checkImport(t *testing.T, imp storage.Import, kind domain.ImportKind, profile, connectionID string) {
	t.Helper()
	if imp.Kind != kind || imp.MappingProfileID != profile || imp.State != domain.ImportCommitted || imp.SourceTimeZone != "UTC" ||
		imp.InputMethod != domain.InputConnector || imp.Origin == nil || imp.Origin.ConnectionID != connectionID {
		t.Errorf("%s import: got %+v", kind, imp)
	}
}

func TestOpenCostCurrencyGetsCapitals(t *testing.T) {
	e := newFetchEnv(t, opencost.New(slog.New(slog.NewTextHandler(io.Discard, nil))), fakes.OpenCostDay)
	v, err := e.s.Create(context.Background(), connectors.Input{Connector: opencost.ID, Config: map[string]any{"currency": "eur"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(v.Config), `"currency":"EUR"`) {
		t.Fatalf("got %s", v.Config)
	}
}

func TestOpenCostFetchThroughTheService(t *testing.T) {
	day6 := fakes.OpenCostDay
	day7 := day6.AddDate(0, 0, 1)
	fake := fakes.NewOpenCost(t)
	e := newFetchEnv(t, opencost.New(slog.New(slog.NewTextHandler(io.Discard, nil))), day7.Add(3*time.Hour))
	ctx := context.Background()
	id := e.create(t, opencost.ID, map[string]any{"url": fake.Server.URL})
	f, imports := e.fetch(t, id)
	if len(imports) != 2 || f.Rows[domain.KindMetrics] != 19 || f.Rows[domain.KindBilling] != 12 || f.PeriodTo == nil || !f.PeriodTo.Equal(day7) {
		t.Fatalf("got %+v with %d imports", f, len(imports))
	}
	checkImport(t, imports[0], domain.KindMetrics, mappings.IDGenericMetrics, id)
	checkImport(t, imports[1], domain.KindBilling, mappings.IDGeneric, id)
	if imports[0].RowsNew != 19 || imports[1].RowsNew != 12 {
		t.Errorf("got %d and %d new rows", imports[0].RowsNew, imports[1].RowsNew)
	}
	c := e.connection(t, id)
	if c.FetchedTo == nil || !c.FetchedTo.Equal(day7) {
		t.Fatalf("got fetched_to %v", c.FetchedTo)
	}

	// A second fetch of the same day with one other amount has no new row. The fetch cancels its import and succeeds.
	if err := e.store.SetFetchState(ctx, id, day6, c.State); err != nil {
		t.Fatal(err)
	}
	window := fakes.HourWindow(day6)
	changed := strings.Replace(fake.Answer(window), `"gpuCost": 2.48,`, `"gpuCost": 2.58,`, 1)
	if changed == fake.Answer(window) {
		t.Fatal("the golden answer has no gpuCost 2.48")
	}
	fake.SetAnswer(window, changed)
	e.now = e.now.Add(time.Hour)
	f, imports = e.fetch(t, id)
	if len(imports) != 0 {
		t.Fatalf("got %+v", imports)
	}
	if f.Status != domain.JobSucceeded || slices.Contains(f.Notes, connectors.NoNewData) {
		t.Fatalf("got %+v", f)
	}

	// A fetch with an empty period still asks the server, so a server that does not answer fails the fetch.
	fake.SetStatus(http.StatusUnauthorized)
	j, err := e.s.Fetch(ctx, id, connectors.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if j, err = e.queue.Wait(ctx, j.ID); err == nil && j.Status != domain.JobFailed {
		t.Fatalf("a fetch with an empty period did not ask the server: got %+v", j)
	}
	if last := e.connection(t, id); !last.FetchedTo.Equal(day7) {
		t.Fatalf("got fetched_to %v", last.FetchedTo)
	}
}

func TestKubernetesFetchThroughTheService(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	e := newFetchEnv(t, kubernetes.New(slog.New(slog.NewTextHandler(io.Discard, nil))), time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC))
	id := e.create(t, kubernetes.ID, map[string]any{"kubeconfig": fake.Kubeconfig(t)})
	f, imports := e.fetch(t, id)
	if len(imports) != 1 || f.Rows[domain.KindInventory] == 0 || f.PeriodFrom != nil || f.PeriodTo != nil {
		t.Fatalf("got %+v with %d imports", f, len(imports))
	}
	checkImport(t, imports[0], domain.KindInventory, mappings.IDGenericInventory, id)
	if c := e.connection(t, id); c.FetchedTo == nil || !c.FetchedTo.Equal(f.StartedAt) {
		t.Fatalf("got fetched_to %v, want the start %v", c.FetchedTo, f.StartedAt)
	}
	// The connector writes the time of the computer in ObservedAt, so a later second gives a new observation.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	e.now = e.now.Add(24 * time.Hour)
	f, again := e.fetch(t, id)
	if len(again) != 1 || again[0].ID == imports[0].ID || again[0].RowsNew == 0 {
		t.Fatalf("got %+v with %+v", f, again)
	}
	checkImport(t, again[0], domain.KindInventory, mappings.IDGenericInventory, id)
}

func TestDockerFetchThroughTheService(t *testing.T) {
	fake := fakes.NewDocker(t)
	e := newFetchEnv(t, docker.New(slog.New(slog.NewTextHandler(io.Discard, nil))), time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC))
	ctx := context.Background()
	id := e.create(t, docker.ID, map[string]any{"socket": fake.Socket})
	f, imports := e.fetch(t, id)
	if len(imports) != 1 || f.Rows[domain.KindMetrics] != 1 || !slices.Contains(f.Notes, "CPU samples start with the next fetch.") {
		t.Fatalf("the first fetch: want only the memory sample and the note, got %+v", f)
	}
	checkImport(t, imports[0], domain.KindMetrics, mappings.IDGenericMetrics, id)
	c := e.connection(t, id)
	if c.FetchedTo == nil || !c.FetchedTo.Equal(e.now) || len(c.State) == 0 {
		t.Fatalf("got fetched_to %v and the state %s", c.FetchedTo, c.State)
	}
	// The connector reads the time of the computer, so the state moves one hour back in place of the clock.
	var state map[string]any
	if err := json.Unmarshal(c.State, &state); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, state["time"].(string))
	if err != nil {
		t.Fatal(err)
	}
	state["time"] = at.Add(-time.Hour)
	b, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetFetchState(ctx, id, *c.FetchedTo, b); err != nil {
		t.Fatal(err)
	}
	fake.SetUsage(fakes.DockerWebID, 1_000_000_000_000+1_800_000_000_000)
	e.now = e.now.Add(time.Hour)
	f, imports = e.fetch(t, id)
	if len(imports) != 1 || f.Rows[domain.KindMetrics] == 0 || len(f.Notes) != 0 {
		t.Fatalf("the second fetch: want the CPU sample, got %+v", f)
	}
	rows, err := e.store.DB().QueryContext(ctx, "SELECT metric_name FROM metric_sample WHERE import_id = ?", imports[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if !slices.Contains(names, domain.MetricCPU) {
		t.Fatalf("the second import has no CPU sample: %v", names)
	}
	if c := e.connection(t, id); c.FetchedTo == nil || !c.FetchedTo.Equal(e.now) {
		t.Fatalf("got fetched_to %v", c.FetchedTo)
	}
}
