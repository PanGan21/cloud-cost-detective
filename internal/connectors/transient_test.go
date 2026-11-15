package connectors

import (
	"context"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestTransientFailureKeepsTheReadyState(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	server := Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "The server had an error (503)."))

	// With no earlier passed test, a transient failure is a failure.
	e.fake.testErr = server
	if r, err := e.s.Test(ctx, v.ID); err != nil || r.Ready() || !r.Lines[0].Transient {
		t.Fatalf("got %+v, %v", r, err)
	}
	e.fake.testErr = nil
	if r, err := e.s.Test(ctx, v.ID); err != nil || !r.Ready() {
		t.Fatalf("got %+v, %v", r, err)
	}

	// After a passed test, the failure becomes a warning, and the stored test keeps the connection ready.
	e.fake.testErr = server
	r, err := e.s.Test(ctx, v.ID)
	if err != nil || !r.Ready() || r.Lines[0].State != TestWarning || r.Lines[0].Text != "The server had an error (503)." || r.Lines[0].Fix != "Try again later." {
		t.Fatalf("got %+v, %v", r, err)
	}
	if got, err := e.s.Get(ctx, v.ID); err != nil || !got.Ready || got.Test.Lines[0].State != TestWarning {
		t.Fatalf("got %+v, %v", got, err)
	}

	// A failure that is not transient clears the ready state.
	e.fake.testErr = domain.Errorf(domain.KindUpstream, "Check the token.", "The server refused the credentials (401).")
	if r, err := e.s.Test(ctx, v.ID); err != nil || r.Ready() {
		t.Fatalf("got %+v, %v", r, err)
	}
	e.fake.testErr = server
	if r, err := e.s.Test(ctx, v.ID); err != nil || r.Ready() {
		t.Fatalf("a transient failure after a failed test: got %+v, %v", r, err)
	}
}

func TestIsTransient(t *testing.T) {
	e := domain.Errorf(domain.KindUpstream, "Try again later.", "AWS had an error (500).")
	if IsTransient(e) || !IsTransient(Transient(e)) {
		t.Fatal("wrong mark")
	}
	if d, ok := domain.AsError(Transient(e)); !ok || d != e {
		t.Fatal("the mark hides the error")
	}
}

func TestFailedFetchRetriesAfterOneHour(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	v := e.create(t, Input{})
	if _, err := e.s.Test(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	e.fake.fetchErr = Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "The server had an error (503)."))
	started := e.s.Tick(ctx)
	if len(started) != 1 {
		t.Fatalf("got %d fetches", len(started))
	}
	e.wait(t, started[0])
	if f := e.lastFetch(t, v.ID); f.Status != domain.JobFailed {
		t.Fatalf("got %+v", f)
	}
	got, err := e.s.Get(ctx, v.ID)
	if err != nil || got.NextFetchAt == nil || !got.NextFetchAt.Equal(e.now.Add(time.Hour)) {
		t.Fatalf("got %+v, %v", got.NextFetchAt, err)
	}
	e.now = e.now.Add(59 * time.Minute)
	if again := e.s.Tick(ctx); len(again) != 0 {
		t.Fatal("a fetch before the wait after a failure")
	}
	e.fake.fetchErr = nil
	e.now = e.now.Add(time.Minute)
	again := e.s.Tick(ctx)
	if len(again) != 1 {
		t.Fatalf("got %d fetches", len(again))
	}
	e.wait(t, again[0])
	// After a fetch that succeeds, the full interval applies again.
	got, err = e.s.Get(ctx, v.ID)
	if err != nil || got.NextFetchAt == nil || !got.NextFetchAt.Equal(e.now.Add(24*time.Hour)) {
		t.Fatalf("got %+v, %v", got.NextFetchAt, err)
	}
}
