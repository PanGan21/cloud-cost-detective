package azureexport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// serviceEnv is a workspace with the service of the connector and the fake storage. The fetches import the months.
type serviceEnv struct {
	store *storage.Store
	queue *jobs.Queue
	s     *connectors.Service
	fake  *fakes.AzureBlob
	clock time.Time // the clock of the service. Each fetch moves it by one hour.
}

func newServiceEnv(t *testing.T) *serviceEnv {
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
	fake := fakes.NewAzureBlob(t)
	c := New(log)
	c.now = func() time.Time { return now }
	c.endpoint = func(string) url.URL { return fake.URL() }
	e := &serviceEnv{store: store, queue: queue, fake: fake, clock: now}
	s, err := connectors.New(connectors.Options{
		Store: store, Ingest: ingest.New(store), Jobs: queue, Secrets: secrets.New(store.Dir()), Connectors: []connectors.Connector{c},
		Analyze: func(context.Context, *jobs.Run) error { return nil }, Local: true, Log: log, Now: func() time.Time { return e.clock },
	})
	if err != nil {
		t.Fatal(err)
	}
	e.s = s
	return e
}

// add saves a connection with a SAS token for an export of the fake.
func (e *serviceEnv) add(t *testing.T, export string) string {
	t.Helper()
	ctx := context.Background()
	v, err := e.s.Create(ctx, connectors.Input{Connector: ID, Config: map[string]any{
		"account": fakes.AzureAccount, "container": fakes.AzureContainer, "folder": "billing", "export": export, "auth": AuthSAS,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetSecret(ctx, v.ID, fakes.AzureSAS); err != nil {
		t.Fatal(err)
	}
	return v.ID
}

// fetch runs one fetch to its end and returns its job and its row.
func (e *serviceEnv) fetch(t *testing.T, id string) (storage.Job, storage.FetchRun) {
	t.Helper()
	ctx := context.Background()
	e.clock = e.clock.Add(time.Hour)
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

func TestServiceImportsTheMonthsOfTheExport(t *testing.T) {
	e := newServiceEnv(t)
	id := e.add(t, "focus-daily")
	j, f := e.fetch(t, id)
	// September has 3 rows, October 4 in the newest run, and November 4.
	if j.Status != domain.JobSucceeded || len(f.ImportIDs) != 3 || f.Rows[domain.KindBilling] != 11 {
		t.Fatalf("want 3 imports with 11 rows, got %+v and %+v", j, f)
	}
	for _, importID := range f.ImportIDs {
		imp, err := e.store.GetImport(context.Background(), importID)
		if err != nil {
			t.Fatal(err)
		}
		if imp.State != domain.ImportCommitted || imp.SourceTimeZone != "UTC" || imp.Origin == nil || imp.Origin.ConnectionID != id {
			t.Errorf("import %+v", imp)
		}
	}

	// A second fetch with no change makes no import. A new ETag with the same bytes makes no import either.
	j, f = e.fetch(t, id)
	if j.Status != domain.JobSucceeded || len(f.ImportIDs) != 0 {
		t.Fatalf("second fetch: %+v and %+v", j, f)
	}
	e.fake.Touch(novRun + "manifest.json")
	j, f = e.fetch(t, id)
	if j.Status != domain.JobSucceeded || len(f.ImportIDs) != 0 {
		t.Fatalf("the same bytes: %+v and %+v", j, f)
	}
}

func TestServiceFailsAMonthWithLateCharges(t *testing.T) {
	e := newServiceEnv(t)
	id := e.add(t, "focus-late")
	j, f := e.fetch(t, id)
	if j.Status != domain.JobFailed || f.Error == nil || f.Error.Detail != "September 2026 has charges of another billing period." ||
		f.Error.Fix != "Import this month as a file." || len(f.ImportIDs) != 0 {
		t.Fatalf("got %+v and %+v", j, f)
	}
}

// A pasted SAS URL of the Azure portal: the store keeps only its query. A URL for another storage account is not
// valid at the save (section 5.12.4, rule 7).
func TestSetSecretKeepsOnlyTheQueryOfASASURL(t *testing.T) {
	e := newServiceEnv(t)
	id := e.add(t, "focus-daily")
	ctx := context.Background()
	url := "https://" + fakes.AzureAccount + ".blob.core.windows.net/" + fakes.AzureContainer + "?" + fakes.AzureSAS
	if _, err := e.s.SetSecret(ctx, id, url); err != nil {
		t.Fatal(err)
	}
	got, _, err := secrets.New(e.store.Dir()).Get(secrets.ConnectionSecret(id))
	if err != nil || got != fakes.AzureSAS {
		t.Fatalf("want only the query in the store, got %q, %v", got, err)
	}

	_, err = e.s.SetSecret(ctx, id, "https://other.blob.core.windows.net/"+fakes.AzureContainer+"?"+fakes.AzureSAS)
	var ce *connectors.ConfigError
	want := connectors.FieldError{Field: "secret", Text: "The SAS URL is for another storage account.",
		Fix: "Make a SAS token for the storage account " + fakes.AzureAccount + "."}
	if !errors.As(err, &ce) || len(ce.Errors) != 1 || ce.Errors[0] != want {
		t.Fatalf("want %+v, got %v", want, err)
	}
	if got, _, _ := secrets.New(e.store.Dir()).Get(secrets.ConnectionSecret(id)); got != fakes.AzureSAS {
		t.Fatalf("a refused secret must not change the store, got %q", got)
	}
}
