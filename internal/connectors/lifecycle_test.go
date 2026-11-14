package connectors

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// brokenKeychain fails each call, as on a computer with no working keychain.
type brokenKeychain struct{}

func (brokenKeychain) Get(string, string) (string, error) { return "", errors.New("no keychain") }
func (brokenKeychain) Set(string, string, string) error   { return errors.New("no keychain") }
func (brokenKeychain) Delete(string, string) error        { return errors.New("no keychain") }

func TestNoWorkingKeychain(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.s.opts.Secrets = secrets.NewWithKeychain(e.store.Dir(), brokenKeychain{})
	if err := e.s.PurgeDeleted(ctx); err != nil {
		t.Fatal(err)
	}
	v := e.create(t, Input{})
	if got, err := e.s.SetSecret(ctx, v.ID, "pw"); err != nil || got.SecretStore != secrets.StoreFile {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, removed, err := e.s.Change(ctx, v.ID, Input{Config: map[string]any{"url": "http://localhost:9999"}}); err != nil || !removed {
		t.Fatalf("a change of the address: got %v, %v", removed, err)
	}
	other := e.create(t, Input{})
	if err := e.s.Remove(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Remove(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.PurgeDeleted(ctx); err != nil {
		t.Fatal(err)
	}
	third := e.create(t, Input{})
	if err := e.s.Purge(ctx, third.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := e.store.ListConnections(ctx, true); err != nil || len(list) != 0 {
		t.Fatalf("got %v, %v", list, err)
	}
}

// slowTest is the fake with a test that waits until release closes.
type slowTest struct {
	*fake
	started, release chan struct{}
}

func (s slowTest) Test(ctx context.Context, c Connection) (TestResult, error) {
	s.started <- struct{}{}
	<-s.release
	return s.fake.Test(ctx, c)
}

func TestAChangeDuringATestKeepsTheResultOut(t *testing.T) {
	slow := slowTest{fake: newFake(), started: make(chan struct{}, 1), release: make(chan struct{})}
	e := newEnv(t, true, slow)
	ctx := context.Background()
	v := e.create(t, Input{})
	done := make(chan error, 1)
	go func() {
		_, err := e.s.Test(ctx, v.ID)
		done <- err
	}()
	<-slow.started
	e.now = e.now.Add(time.Second)
	if _, err := e.s.SetSecret(ctx, v.ID, "bad"); err != nil {
		t.Fatal(err)
	}
	close(slow.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got, err := e.s.Get(ctx, v.ID); err != nil || got.Test != nil || got.Ready {
		t.Fatalf("the test result of the old secret is stored: %+v, %v", got, err)
	}
	if _, err := e.s.Test(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := e.s.Get(ctx, v.ID); err != nil || got.Test == nil || got.Ready {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// stubborn is the fake with a fetch that does not stop on a cancel. It stops only when release closes.
type stubborn struct {
	*fake
	started, release chan struct{}
}

func (s stubborn) Fetch(context.Context, Connection, FetchRequest) (FetchResult, error) {
	s.started <- struct{}{}
	<-s.release
	return FetchResult{}, context.Canceled
}

func TestDeleteWaitsForACancelledFetch(t *testing.T) {
	slow := stubborn{fake: newFake(), started: make(chan struct{}, 1), release: make(chan struct{})}
	e := newEnv(t, true, slow)
	ctx := context.Background()
	v := e.create(t, Input{})
	j, err := e.s.Fetch(ctx, v.ID, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	<-slow.started
	if _, err := e.queue.Cancel(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.s.Purge(ctx, v.ID) }()
	select {
	case err := <-done:
		t.Fatalf("the purge did not wait for the fetch: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(slow.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if runs, err := e.store.ListFetchRuns(ctx, v.ID, 10); err != nil || len(runs) != 0 {
		t.Fatalf("a fetch row stayed: %+v, %v", runs, err)
	}
	if j, err := e.queue.Get(ctx, j.ID); err != nil || j.Status != domain.JobCancelled {
		t.Fatalf("got %+v, %v", j, err)
	}
}

// wrongKind is the fake with a metrics file that it calls an inventory file.
type wrongKind struct{ *fake }

func (w wrongKind) Fetch(ctx context.Context, c Connection, req FetchRequest) (FetchResult, error) {
	r, err := w.fake.Fetch(ctx, c, req)
	for i := range r.Files {
		r.Files[i].Kind = domain.KindInventory
	}
	return r, err
}

func TestAFileOfAnotherKindFailsTheFetch(t *testing.T) {
	e := newEnv(t, true, wrongKind{newFake()})
	ctx := context.Background()
	v := e.create(t, Input{})
	j, err := e.s.Fetch(ctx, v.ID, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if j = e.wait(t, j); j.Status != domain.JobFailed {
		t.Fatalf("got %+v", j)
	}
	f := e.lastFetch(t, v.ID)
	if f.Error == nil || f.Error.Detail != "The connection wrote metrics data in place of inventory data." {
		t.Fatalf("got %+v", f.Error)
	}
	imports, err := e.store.ListImports(ctx)
	if err != nil || len(imports) != 1 || imports[0].State != domain.ImportCancelled {
		t.Fatalf("got %+v, %v", imports, err)
	}
}

func TestAFailedCommitCancelsTheImport(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "fake-20261107T1000Z.metrics.csv.gz")
	if err := writeGzipCSV(p, [][]string{{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"},
		{"i-web-1", "2026-11-06T00:00:00Z", domain.MetricCPU, "42.5", "percent", ""}}); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.opts.Ingest.ReceiveFetched(ctx, storage.ImportOrigin{ConnectionID: "c1", Connector: "fake", ConnectionAddedAt: e.now}, p)
	if err != nil {
		t.Fatal(err)
	}
	id := got.Import.ID
	profile, err := e.store.GetProfile(ctx, profiles[domain.KindMetrics])
	if err != nil {
		t.Fatal(err)
	}
	columns := make([]string, len(got.Import.Columns))
	for i, c := range got.Import.Columns {
		columns[i] = c.Name
	}
	mapping, ok := ingest.FitProfile(profile.Mapping, columns)
	if !ok {
		t.Fatal("the profile does not fit")
	}
	if _, err := e.s.opts.Ingest.SetMapping(ctx, id, mapping, profile.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.s.opts.Ingest.Validate(ctx, id, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := e.s.commit(cancelled, id, domain.ConflictSkip, func(int, string) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	imp, err := e.store.GetImport(ctx, id)
	if err != nil || imp.State != domain.ImportCancelled || !strings.HasPrefix(imp.SourceName, "fake-") {
		t.Fatalf("got %+v, %v", imp, err)
	}
}
