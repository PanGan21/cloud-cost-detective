package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func newTestQueue(t *testing.T) (*Queue, *storage.Store) {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q := New(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		q.Close()
		_ = store.Close()
	})
	return q, store
}

func wait(t *testing.T, q *Queue, id string) storage.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	j, err := q.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestJobsRunOneAtATimeInOrder(t *testing.T) {
	q, store := newTestQueue(t)
	ctx := context.Background()
	var mu sync.Mutex
	var order []int
	running := 0
	var ids []string
	for i := range 4 {
		j, err := q.Submit(ctx, domain.JobImportValidate, "", func(context.Context, *Run) error {
			mu.Lock()
			running++
			if running > 1 {
				t.Error("two jobs run at the same time")
			}
			order = append(order, i)
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			mu.Lock()
			running--
			mu.Unlock()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	for _, id := range ids {
		if j := wait(t, q, id); j.Status != domain.JobSucceeded || j.Progress != 100 {
			t.Fatalf("got %+v", j)
		}
	}
	if len(order) != 4 || order[0] != 0 || order[3] != 3 {
		t.Fatalf("got order %v", order)
	}
	stored, err := store.GetJob(ctx, ids[3])
	if err != nil || stored.Status != domain.JobSucceeded || stored.FinishedAt == nil {
		t.Fatalf("stored job: %+v, %v", stored, err)
	}
}

func TestCancelQueuedAndRunningJobs(t *testing.T) {
	q, _ := newTestQueue(t)
	ctx := context.Background()
	started := make(chan struct{})
	running, err := q.Submit(ctx, domain.JobImportCommit, "imp-1", func(ctx context.Context, r *Run) error {
		r.Progress(10, "Working")
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := q.Submit(ctx, domain.JobImportDelete, "imp-2", func(context.Context, *Run) error {
		t.Error("a cancelled queued job ran")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if id, busy := q.ActiveForImport("imp-1"); !busy || id != running.ID {
		t.Fatalf("got %s, %t", id, busy)
	}
	if j, err := q.Cancel(ctx, queued.ID); err != nil || j.Status != domain.JobCancelled {
		t.Fatalf("got %+v, %v", j, err)
	}
	if _, err := q.Cancel(ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	if j := wait(t, q, running.ID); j.Status != domain.JobCancelled {
		t.Fatalf("got %+v", j)
	}
	_, err = q.Cancel(ctx, running.ID)
	if e, ok := domain.AsError(err); !ok || e.Kind != domain.KindConflict {
		t.Fatalf("cancel of a done job: got %v", err)
	}
}

func TestFailedJobsHaveAnError(t *testing.T) {
	q, _ := newTestQueue(t)
	ctx := context.Background()
	user, _ := q.Submit(ctx, domain.JobImportValidate, "", func(context.Context, *Run) error {
		return domain.Errorf(domain.KindInvalid, "Fix it.", "The file is bad.")
	})
	other, _ := q.Submit(ctx, domain.JobImportValidate, "", func(context.Context, *Run) error {
		return errors.New("disk full")
	})
	crash, _ := q.Submit(ctx, domain.JobImportValidate, "", func(context.Context, *Run) error {
		panic("boom")
	})
	if j := wait(t, q, user.ID); j.Status != domain.JobFailed || j.Error.Detail != "The file is bad." || j.Error.Fix != "Fix it." {
		t.Fatalf("got %+v %+v", j, j.Error)
	}
	if j := wait(t, q, other.ID); j.Status != domain.JobFailed || j.Error.Detail != "disk full" {
		t.Fatalf("got %+v", j)
	}
	if j := wait(t, q, crash.ID); j.Status != domain.JobFailed || j.Error == nil {
		t.Fatalf("got %+v", j)
	}
}

func TestSubscribeGetsProgressAndTheFinalState(t *testing.T) {
	q, _ := newTestQueue(t)
	ctx := context.Background()
	release := make(chan struct{})
	j, err := q.Submit(ctx, domain.JobSampleImport, "", func(_ context.Context, r *Run) error {
		<-release
		r.SetImport("imp-9")
		r.Progress(50, "Half")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	events, stop, err := q.Subscribe(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	close(release)
	var last storage.Job
	for e := range events {
		last = e
	}
	if last.Status != domain.JobSucceeded || last.ImportID != "imp-9" {
		t.Fatalf("got %+v", last)
	}
}

// A job that has ended no longer works on its import, also while the queue
// still saves its final state. Else a commit right after a validation gets 409.
func TestEndedJobIsNotActiveForItsImport(t *testing.T) {
	q, _ := newTestQueue(t)
	ctx := context.Background()
	j, err := q.Submit(ctx, domain.JobImportValidate, "imp-1", func(context.Context, *Run) error {
		// The final save waits until the test lets it go.
		q.saveMu.Lock()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.saveMu.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := q.Get(ctx, j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status.Done() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the job did not end: %+v", got)
		}
		time.Sleep(time.Millisecond)
	}
	if id, busy := q.ActiveForImport("imp-1"); busy {
		t.Fatalf("job %s has ended, but it is still active for its import", id)
	}
}

// Quick changes give at most one running and one waiting analysis run.
func TestSubmitOrJoinReusesTheWaitingJob(t *testing.T) {
	q, _ := newTestQueue(t)
	ctx := context.Background()
	started, release := make(chan struct{}), make(chan struct{})
	block := func(context.Context, *Run) error {
		started <- struct{}{}
		<-release
		return nil
	}
	nothing := func(context.Context, *Run) error { return nil }
	running, err := q.SubmitOrJoin(ctx, domain.JobAnalysisRun, block)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	// A change while a run is running: one new waiting run.
	first, err := q.SubmitOrJoin(ctx, domain.JobAnalysisRun, nothing)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == running.ID || first.Status != domain.JobQueued {
		t.Fatalf("got %+v, want a new queued job", first)
	}
	// A second change: the same waiting run.
	second, err := q.SubmitOrJoin(ctx, domain.JobAnalysisRun, nothing)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("got job %s, want the waiting job %s", second.ID, first.ID)
	}
	// A job of another kind does not join.
	other, err := q.SubmitOrJoin(ctx, domain.JobImportValidate, nothing)
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == first.ID {
		t.Fatal("a job of another kind joined the analysis run")
	}
	close(release)
	if j := wait(t, q, second.ID); j.Status != domain.JobSucceeded {
		t.Fatalf("got %+v", j)
	}
	list, err := q.List(ctx, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, j := range list {
		if j.Kind == domain.JobAnalysisRun {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("got %d analysis runs, want 2", n)
	}
}

func TestLiveForKeyShowsACancelledJobThatStillRuns(t *testing.T) {
	q, _ := newTestQueue(t)
	ctx := context.Background()
	started, release := make(chan struct{}), make(chan struct{})
	j, err := q.SubmitOrJoinKey(ctx, domain.JobConnectorFetch, "c1", func(context.Context, *Run) error {
		close(started)
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := q.Cancel(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.ActiveForKey(domain.JobConnectorFetch, "c1"); ok {
		t.Fatal("ActiveForKey shows a cancelled job")
	}
	if live, ok := q.LiveForKey(domain.JobConnectorFetch, "c1"); !ok || live.ID != j.ID {
		t.Fatalf("got %+v, %v", live, ok)
	}
	close(release)
	if got := wait(t, q, j.ID); got.Status != domain.JobCancelled {
		t.Fatalf("got %+v", got)
	}
	if _, ok := q.LiveForKey(domain.JobConnectorFetch, "c1"); ok {
		t.Fatal("LiveForKey shows a job that stopped")
	}
}
