package connectors_test

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/daily"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/prometheus"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

// slowDays is a connector that reads the last 3 days with daily.Run. The third day waits until its context ends.
// The fetch has a short time limit in place of the 15 minutes of the service.
type slowDays struct {
	*prometheus.Connector
	limit time.Duration
}

func (c slowDays) Fetch(ctx context.Context, _ connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	to := req.To.Truncate(24 * time.Hour)
	run := daily.Run{
		Connector: "prometheus", Start: req.To, Dir: req.Dir,
		Kinds: []domain.ImportKind{domain.KindMetrics}, Headers: [][]string{{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"}},
		MaxRows: daily.MaxRows, DayFix: "Fetch again later.",
		ReadDay: func(ctx context.Context, from, _ time.Time, _ int) (daily.Rows, error) {
			if from.Equal(to.Add(-24 * time.Hour)) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return daily.Rows{domain.KindMetrics: {{"i-web-1", from.Format(time.RFC3339), domain.MetricCPU, "42.5", "percent", ""}}}, nil
		},
	}
	return run.Read(ctx, to.Add(-3*24*time.Hour), to)
}

// TestTimeLimitKeepsTheWholeDays proves that the time limit of the read phase imports the days that the
// connector read before the limit, and moves fetched_to to the end of the last of them (section 5.9.3).
func TestTimeLimitKeepsTheWholeDays(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	ctx := context.Background()
	w := openWorkspace(t)
	now := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	today := now.Truncate(24 * time.Hour)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := connectors.New(connectors.Options{
		Store: w.store, Ingest: w.in, Jobs: w.queue, Secrets: secrets.New(w.store.Dir()),
		Connectors: []connectors.Connector{slowDays{Connector: prometheus.New(log), limit: 200 * time.Millisecond}},
		Analyze:    func(context.Context, *jobs.Run) error { return nil }, Local: true, Log: log,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Create(ctx, connectors.Input{Connector: "prometheus", Config: map[string]any{"url": "http://127.0.0.1:9090"}})
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.Fetch(ctx, v.ID, connectors.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if j, err = w.queue.Wait(ctx, j.ID); err != nil || j.Status != domain.JobSucceeded {
		t.Fatalf("got %+v, %v", j, err)
	}
	runs, err := w.store.ListFetchRuns(ctx, v.ID, 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("got %+v, %v", runs, err)
	}
	f := runs[0]
	wantTo := today.Add(-24 * time.Hour)
	if f.Rows[domain.KindMetrics] != 2 || len(f.ImportIDs) != 1 || f.PeriodTo == nil || !f.PeriodTo.Equal(wantTo) ||
		!slices.Contains(f.Notes, daily.NoteContinues) {
		t.Fatalf("want 2 rows to %v and the note, got %+v", wantTo, f)
	}
	c, err := w.store.GetConnection(ctx, v.ID)
	if err != nil || c.FetchedTo == nil || !c.FetchedTo.Equal(wantTo) {
		t.Fatalf("want fetched_to %v, got %+v, %v", wantTo, c, err)
	}
}
