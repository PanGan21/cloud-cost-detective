package connectors

import (
	"context"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// scheduleEvery is the time between two examinations of the connections (section 5.9.4).
const scheduleEvery = time.Minute

// failRetry is the wait after a failed or cancelled fetch. A cause such as a network error often ends soon, so the
// next fetch does not wait for the full interval (section 5.9.4).
const failRetry = time.Hour

// nextFetch is the time of the next scheduled fetch after the fetch f.
func nextFetch(f storage.FetchRun, intervalHours int) time.Time {
	wait := time.Duration(intervalHours) * time.Hour
	if f.Status == domain.JobFailed || f.Status == domain.JobCancelled {
		wait = min(wait, failRetry)
	}
	return f.StartedAt.Add(wait)
}

// Schedule examines the connections at once and then each minute, until ctx ends. It starts each fetch that is due.
// A passed test also starts an examination, so that a new connection fetches at once.
func (s *Service) Schedule(ctx context.Context) {
	ticker := time.NewTicker(scheduleEvery)
	defer ticker.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// Tick starts a fetch of each connection that is due, and returns the started jobs (section 5.9.4). A connection is
// due when it is ready, available, has an interval of more than 0, has no fetch that waits or runs, and its last
// fetch started interval_hours or more ago, or failRetry or more ago after a failed or cancelled fetch. Thus a missed
// interval gives one fetch only.
func (s *Service) Tick(ctx context.Context) []storage.Job {
	list, err := s.opts.Store.ListConnections(ctx, false)
	if err != nil {
		s.opts.Log.Error("schedule fetches", "error", err)
		return nil
	}
	last, err := s.opts.Store.LastFetchRuns(ctx)
	if err != nil {
		s.opts.Log.Error("schedule fetches", "error", err)
		return nil
	}
	now := s.now()
	var started []storage.Job
	for _, c := range list {
		if !s.due(c, last, now) {
			continue
		}
		j, err := s.opts.Jobs.SubmitOrJoinKey(ctx, domain.JobConnectorFetch, c.ID, s.fetchFunc(c.ID, TriggerSchedule))
		if err != nil {
			s.opts.Log.Error("start a scheduled fetch", "connection", c.ID, "error", err)
			continue
		}
		started = append(started, j)
	}
	return started
}

func (s *Service) due(c storage.Connection, last map[string]storage.FetchRun, now time.Time) bool {
	r, ok := s.find(c.Connector)
	if !ok || c.IntervalHours <= 0 || c.TestResult == nil || s.unavailable(r, c.Config) != "" {
		return false
	}
	if t, err := decodeTest(c.TestResult); err != nil || !t.Ready() {
		return false
	}
	if f, ok := last[c.ID]; ok && now.Before(nextFetch(f, c.IntervalHours)) {
		return false
	}
	_, active := s.opts.Jobs.ActiveForKey(domain.JobConnectorFetch, c.ID)
	return !active
}
