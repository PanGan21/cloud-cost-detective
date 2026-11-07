package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Func is the work of a job. It must stop and write nothing when ctx ends.
type Func func(ctx context.Context, r *Run) error

// Run lets a running job report its progress.
type Run struct {
	q  *Queue
	id string
}

// ID returns the ID of the job.
func (r *Run) ID() string { return r.id }

// Progress sets the percent done and the current step.
func (r *Run) Progress(percent int, message string) {
	r.q.update(r.id, func(j *storage.Job) {
		j.Progress = min(max(percent, 0), 99)
		j.Message = message
	})
}

// SetNext records the job that this job started for the work after it.
func (r *Run) SetNext(jobID string) {
	r.q.update(r.id, func(j *storage.Job) { j.NextJobID = jobID })
}

// SetResult records the result of the job, for example the answer of an ai_answer job.
func (r *Run) SetResult(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("save the job result: %w", err)
	}
	r.q.update(r.id, func(j *storage.Job) { j.Result = b })
	return nil
}

// WriteSlot waits for the write slot of the queue, for a job of SubmitOrJoinKey
// that writes data after its read phase (section 5.10, item 9). The job stays
// running, with the message "Waiting to import". Call release when the writes end.
func (r *Run) WriteSlot(ctx context.Context) (release func(), err error) {
	r.update(func(j *storage.Job) { j.Message = "Waiting to import" })
	select {
	case r.q.slot <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-r.q.slot }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *Run) update(change func(*storage.Job)) { r.q.update(r.id, change) }

// SetImport records the import that the job works on.
func (r *Run) SetImport(importID string) {
	r.q.update(r.id, func(j *storage.Job) { j.ImportID = importID })
}

// persistInterval limits how often the queue writes progress changes to the database.
const persistInterval = 500 * time.Millisecond

type entry struct {
	job storage.Job
	// key is the key of a job of SubmitOrJoinKey, for example a connection ID.
	key       string
	fn        Func
	cancel    context.CancelFunc
	cancelled bool
	persisted time.Time
	subs      []chan storage.Job
}

// Queue runs the jobs one at a time, in the order of submission.
type Queue struct {
	store *storage.Store
	log   *slog.Logger

	mu      sync.Mutex
	live    map[string]*entry
	pending []*entry
	wake    chan struct{}
	// slot holds one token while a job writes data. The worker takes it for each job of the queue.
	slot chan struct{}
	// detached counts the running jobs of SubmitOrJoinKey, so that Close waits for them.
	detached sync.WaitGroup

	saveMu sync.Mutex
	// joinMu makes the calls of SubmitOrJoin take turns, so that two calls never add two waiting jobs.
	joinMu sync.Mutex
	ctx    context.Context
	stop   context.CancelFunc
	done   chan struct{}
}

// New starts a queue that stores its jobs in store.
func New(store *storage.Store, log *slog.Logger) *Queue {
	ctx, stop := context.WithCancel(context.Background())
	q := &Queue{
		store: store, log: log, live: map[string]*entry{}, wake: make(chan struct{}, 1), slot: make(chan struct{}, 1),
		ctx: ctx, stop: stop, done: make(chan struct{}),
	}
	go q.work()
	return q
}

// Close cancels the queued and running jobs and waits until they stop.
func (q *Queue) Close() {
	q.stop()
	<-q.done
	q.detached.Wait()
}

// Submit adds a job to the queue.
func (q *Queue) Submit(ctx context.Context, kind domain.JobKind, importID string, fn Func) (storage.Job, error) {
	e, err := q.newEntry(ctx, kind, importID, "", fn)
	if err != nil {
		return storage.Job{}, err
	}
	j := e.job
	q.mu.Lock()
	q.pending = append(q.pending, e)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return j, nil
}

func (q *Queue) newEntry(ctx context.Context, kind domain.JobKind, importID, key string, fn Func) (*entry, error) {
	j := storage.Job{
		ID: storage.NewID(), Kind: kind, Status: domain.JobQueued, Message: "Waiting to start",
		ImportID: importID, CreatedAt: time.Now().UTC(),
	}
	if err := q.save(ctx, j); err != nil {
		return nil, err
	}
	e := &entry{job: j, key: key, fn: fn, persisted: time.Now()}
	q.mu.Lock()
	q.live[j.ID] = e
	q.mu.Unlock()
	return e, nil
}

// SubmitOrJoinKey starts a job of the kind for the key, or returns the job of
// the same kind and key that waits or runs (section 5.10, item 10). The job does
// not wait in the queue: it starts at once, and takes the write slot with
// Run.WriteSlot only for its writes. A fetch uses the connection ID as the key.
func (q *Queue) SubmitOrJoinKey(ctx context.Context, kind domain.JobKind, key string, fn Func) (storage.Job, error) {
	q.joinMu.Lock()
	defer q.joinMu.Unlock()
	if j, ok := q.ActiveForKey(kind, key); ok {
		return j, nil
	}
	if q.ctx.Err() != nil {
		return storage.Job{}, errors.New("the job queue is closed")
	}
	e, err := q.newEntry(ctx, kind, "", key, fn)
	if err != nil {
		return storage.Job{}, err
	}
	j := e.job
	q.detached.Add(1)
	go func() {
		defer q.detached.Done()
		q.run(e)
	}()
	return j, nil
}

// ActiveForKey returns the job of the kind and key that waits or runs, if there is one.
func (q *Queue) ActiveForKey(kind domain.JobKind, key string) (storage.Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range q.live {
		if e.job.Kind == kind && e.key == key && !e.cancelled && !e.job.Status.Done() {
			return e.job, true
		}
	}
	return storage.Job{}, false
}

// LiveForKey returns a job of the kind and key that has not stopped, also a cancelled job that still runs.
func (q *Queue) LiveForKey(kind domain.JobKind, key string) (storage.Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range q.live {
		if e.job.Kind == kind && e.key == key && !e.job.Status.Done() {
			return e.job, true
		}
	}
	return storage.Job{}, false
}

// SubmitOrJoin adds a job of the kind, unless a job of the kind waits in the
// queue and has not started. It then returns that job, because the job reads
// the data when it starts. Thus many quick changes give at most one running
// and one waiting analysis run.
func (q *Queue) SubmitOrJoin(ctx context.Context, kind domain.JobKind, fn Func) (storage.Job, error) {
	q.joinMu.Lock()
	defer q.joinMu.Unlock()
	q.mu.Lock()
	for _, e := range q.pending {
		if e.job.Kind == kind && !e.cancelled {
			j := e.job
			q.mu.Unlock()
			return j, nil
		}
	}
	q.mu.Unlock()
	return q.Submit(ctx, kind, "", fn)
}

// Get returns a job.
func (q *Queue) Get(ctx context.Context, id string) (storage.Job, error) {
	q.mu.Lock()
	e, ok := q.live[id]
	var j storage.Job
	if ok {
		j = e.job
	}
	q.mu.Unlock()
	if ok {
		return j, nil
	}
	return q.store.GetJob(ctx, id)
}

// List returns up to limit jobs, newest first, with the current state of live jobs.
func (q *Queue) List(ctx context.Context, statuses []domain.JobStatus, limit int) ([]storage.Job, error) {
	list, err := q.store.ListJobs(ctx, statuses, limit)
	if err != nil {
		return nil, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range list {
		if e, ok := q.live[list[i].ID]; ok {
			list[i] = e.job
		}
	}
	return list, nil
}

// ActiveForImport returns the queued or running job of an import, if there is one.
// A job that has ended stays live until the queue saves it, so its status decides.
func (q *Queue) ActiveForImport(importID string) (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, e := range q.live {
		if e.job.ImportID == importID && !e.job.Status.Done() {
			return id, true
		}
	}
	return "", false
}

// Cancel asks a job to stop. A queued job stops at once. A running job
// stops when its work sees the cancellation.
func (q *Queue) Cancel(ctx context.Context, id string) (storage.Job, error) {
	q.mu.Lock()
	e, ok := q.live[id]
	if !ok {
		q.mu.Unlock()
		j, err := q.store.GetJob(ctx, id)
		if err != nil {
			return storage.Job{}, err
		}
		return storage.Job{}, domain.Errorf(domain.KindConflict, "Nothing to do: the job is done.", "Job %s is already %s.", id, j.Status)
	}
	e.cancelled = true
	if !q.removePending(e) {
		// The worker has the job. It stops the job, or does not start it.
		if e.cancel != nil {
			e.cancel()
		}
		j := e.job
		q.mu.Unlock()
		return j, nil
	}
	q.mu.Unlock()
	q.finish(e, context.Canceled)
	return q.Get(ctx, id)
}

// Wait blocks until the job is done or ctx ends.
func (q *Queue) Wait(ctx context.Context, id string) (storage.Job, error) {
	events, stop, err := q.Subscribe(ctx, id)
	if err != nil {
		return storage.Job{}, err
	}
	defer stop()
	var last storage.Job
	for {
		select {
		case j, ok := <-events:
			if !ok {
				return last, nil
			}
			last = j
		case <-ctx.Done():
			return storage.Job{}, ctx.Err()
		}
	}
}

// Subscribe returns a channel with the current state of the job and then
// each change. The channel closes after the job is done. Call stop when you
// no longer need the events.
func (q *Queue) Subscribe(ctx context.Context, id string) (<-chan storage.Job, func(), error) {
	q.mu.Lock()
	e, ok := q.live[id]
	if !ok {
		q.mu.Unlock()
		j, err := q.store.GetJob(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		ch := make(chan storage.Job, 1)
		ch <- j
		close(ch)
		return ch, func() {}, nil
	}
	ch := make(chan storage.Job, 64)
	ch <- e.job
	e.subs = append(e.subs, ch)
	q.mu.Unlock()
	stop := func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for i, s := range e.subs {
			if s == ch {
				e.subs = append(e.subs[:i], e.subs[i+1:]...)
				close(ch)
				return
			}
		}
	}
	return ch, stop, nil
}

func (q *Queue) work() {
	defer close(q.done)
	for {
		q.mu.Lock()
		waiting := len(q.pending) > 0
		q.mu.Unlock()
		if !waiting {
			select {
			case <-q.wake:
				continue
			case <-q.ctx.Done():
				q.cancelPending()
				return
			}
		}
		select {
		case q.slot <- struct{}{}:
		case <-q.ctx.Done():
			q.cancelPending()
			return
		}
		// A cancel can take the job out of the queue while the worker waits for the slot.
		q.mu.Lock()
		var next *entry
		if len(q.pending) > 0 {
			next = q.pending[0]
			q.pending = q.pending[1:]
		}
		q.mu.Unlock()
		if next != nil {
			q.run(next)
		}
		<-q.slot
	}
}

func (q *Queue) cancelPending() {
	q.mu.Lock()
	pending := q.pending
	q.pending = nil
	q.mu.Unlock()
	for _, e := range pending {
		q.finish(e, context.Canceled)
	}
}

// removePending takes a job out of the queue. It reports false when the job is not waiting.
func (q *Queue) removePending(e *entry) bool {
	for i, p := range q.pending {
		if p == e {
			q.pending = append(q.pending[:i], q.pending[i+1:]...)
			return true
		}
	}
	return false
}

func (q *Queue) run(e *entry) {
	ctx, cancel := context.WithCancel(q.ctx)
	defer cancel()
	q.mu.Lock()
	if e.cancelled {
		q.mu.Unlock()
		q.finish(e, context.Canceled)
		return
	}
	e.cancel = cancel
	now := time.Now().UTC()
	e.job.Status, e.job.StartedAt, e.job.Message = domain.JobRunning, &now, "Starting"
	q.mu.Unlock()
	q.publish(e, true)
	err := runSafely(ctx, e.fn, &Run{q: q, id: e.job.ID})
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	q.finish(e, err)
}

func runSafely(ctx context.Context, fn Func, r *Run) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("the job stopped because of a program error: %v", p)
		}
	}()
	return fn(ctx, r)
}

// finish sets the final status of a job, saves it, and ends its events. The
// job stays live until the queue saves it, so a reader never sees an older state.
func (q *Queue) finish(e *entry, err error) {
	q.mu.Lock()
	now := time.Now().UTC()
	e.job.FinishedAt = &now
	switch {
	case err == nil:
		e.job.Status, e.job.Progress, e.job.Message = domain.JobSucceeded, 100, "Done"
	case e.cancelled || errors.Is(err, context.Canceled):
		e.job.Status, e.job.Message = domain.JobCancelled, "Cancelled. The tool wrote nothing."
	default:
		e.job.Status, e.job.Message = domain.JobFailed, "Failed"
		e.job.Error = jobError(err)
		if e.job.Kind == domain.JobConnectorFetch {
			// The titles of the error kinds name the AI provider for an upstream failure, but a fetch reads a connection.
			e.job.Error.Title = FetchFailed
		}
	}
	j := e.job
	q.mu.Unlock()
	q.saveOrLog(j)
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.live, j.ID)
	for _, s := range e.subs {
		sendLatest(s, j)
		close(s)
	}
	e.subs = nil
}

func jobError(err error) *storage.JobError {
	if e, ok := domain.AsError(err); ok {
		return &storage.JobError{Title: titles[e.Kind], Detail: e.Detail, Fix: e.Fix}
	}
	return &storage.JobError{Title: "Job failed", Detail: err.Error(), Fix: "Try again. If the problem stays, report it with this message."}
}

// FetchFailed is the title of the error of a failed fetch.
const FetchFailed = "Fetch failed"

var titles = map[domain.ErrorKind]string{
	domain.KindInvalid:     "Not valid",
	domain.KindNotFound:    "Not found",
	domain.KindConflict:    "Conflict",
	domain.KindForbidden:   "Not allowed",
	domain.KindTooLarge:    "Too large",
	domain.KindUnsupported: "Format not supported",
	domain.KindUpstream:    "AI provider failed",
}

func (q *Queue) update(id string, change func(*storage.Job)) {
	q.mu.Lock()
	e, ok := q.live[id]
	if !ok {
		q.mu.Unlock()
		return
	}
	change(&e.job)
	persist := time.Since(e.persisted) >= persistInterval
	if persist {
		e.persisted = time.Now()
	}
	q.mu.Unlock()
	q.publish(e, persist)
}

// publish sends the job to its subscribers and, if persist is true, saves it.
func (q *Queue) publish(e *entry, persist bool) {
	q.mu.Lock()
	j := e.job
	for _, s := range e.subs {
		sendLatest(s, j)
	}
	q.mu.Unlock()
	if persist {
		q.saveOrLog(j)
	}
}

// sendLatest sends j without waiting. When the channel is full, it drops the
// oldest state, so a slow subscriber misses intermediate states but always
// gets the latest one.
func sendLatest(ch chan storage.Job, j storage.Job) {
	for {
		select {
		case ch <- j:
			return
		default:
			select {
			case <-ch:
			default:
			}
		}
	}
}

// saveOrLog saves a job of the worker. Nobody waits for the result, so the queue only logs a failure.
func (q *Queue) saveOrLog(j storage.Job) {
	if err := q.save(context.Background(), j); err != nil {
		q.log.Error("save job", "job", j.ID, "error", err)
	}
}

func (q *Queue) save(ctx context.Context, j storage.Job) error {
	q.saveMu.Lock()
	defer q.saveMu.Unlock()
	return q.store.SaveJob(ctx, j)
}
