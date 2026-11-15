package connectors_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/prometheus"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/sample"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

type workspace struct {
	store    *storage.Store
	in       *ingest.Ingester
	queue    *jobs.Queue
	findings *findings.Service
}

func openWorkspace(t *testing.T) workspace {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	queue := jobs.New(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		queue.Close()
		_ = store.Close()
	})
	return workspace{store: store, in: ingest.New(store), queue: queue, findings: findings.New(store, analytics.New(store.DB()), rules.All(), "test")}
}

type noReport struct{}

func (noReport) Progress(int, string) {}
func (noReport) SetImport(string)     {}

// findingKeys runs the rules and returns the key and the title of each finding.
func (w workspace) findingKeys(t *testing.T) []string {
	t.Helper()
	if _, err := w.findings.Analyze(context.Background(), "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	all, err := w.store.Findings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(all))
	for i, f := range all {
		out[i] = f.Key + " " + f.Title
	}
	slices.Sort(out)
	return out
}

// sampleSeries gives the fake Prometheus the sample metrics: one query for each metric name, with the alias as the label instance.
func sampleSeries(t *testing.T, p *fakes.Prometheus) []prometheus.Query {
	t.Helper()
	rows, err := csv.NewReader(bytes.NewReader(sample.Files()[sample.MetricsFile])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	series := map[string]map[string]*fakes.PrometheusSeries{}
	var metrics []string
	for _, r := range rows[1:] {
		alias, ts, metric, value := r[0], r[1], r[2], r[3]
		at, err := time.Parse(time.RFC3339, ts)
		if err != nil {
			t.Fatal(err)
		}
		if series[metric] == nil {
			series[metric] = map[string]*fakes.PrometheusSeries{}
			metrics = append(metrics, metric)
		}
		s := series[metric][alias]
		if s == nil {
			s = &fakes.PrometheusSeries{Metric: map[string]string{"instance": alias}}
			series[metric][alias] = s
		}
		s.Values = append(s.Values, [2]any{float64(at.Unix()), value})
	}
	queries := make([]prometheus.Query, len(metrics))
	for i, m := range metrics {
		var list []fakes.PrometheusSeries
		for _, s := range series[m] {
			list = append(list, *s)
		}
		p.SetSeries(m, list)
		queries[i] = prometheus.Query{Label: "Query " + strconv.Itoa(i+1), Metric: m, Expression: m, AliasLabel: "instance"}
	}
	return queries
}

// TestPrometheusGivesTheSampleFindings fetches the sample metrics from the fake Prometheus in place of the sample
// metrics file. The findings are the same (section 10.4, item 13, "Same findings").
func TestPrometheusGivesTheSampleFindings(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	ctx := context.Background()
	fromFile := openWorkspace(t)
	if err := sample.Import(ctx, fromFile.in, fromFile.store, noReport{}); err != nil {
		t.Fatal(err)
	}
	want := fromFile.findingKeys(t)

	w := openWorkspace(t)
	if err := sample.Import(ctx, w.in, w.store, noReport{}); err != nil {
		t.Fatal(err)
	}
	imports, err := w.store.ListImports(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(imports, func(imp storage.Import) bool { return imp.SourceName == sample.MetricsFile })
	if _, err := w.in.Delete(ctx, imports[i].ID, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	fake := fakes.NewPrometheus(t)
	queries := sampleSeries(t, fake)
	end := sample.LastDate.AddDays(1).Time()
	s, err := connectors.New(connectors.Options{
		Store: w.store, Ingest: w.in, Jobs: w.queue, Secrets: secrets.New(w.store.Dir()),
		Connectors: []connectors.Connector{prometheus.New(slog.New(slog.NewTextHandler(io.Discard, nil)))},
		Analyze:    func(context.Context, *jobs.Run) error { return nil }, Local: true, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return end },
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Create(ctx, connectors.Input{Connector: "prometheus", Config: map[string]any{"url": fake.Server.URL, "queries": queries}})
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
	if err != nil || len(runs) != 1 || runs[0].Rows[domain.KindMetrics] == 0 {
		t.Fatalf("the fetch imported no samples: %+v, %v", runs, err)
	}
	got := w.findingKeys(t)
	if !slices.ContainsFunc(want, func(k string) bool { return strings.HasPrefix(k, "optimize.oversized.") }) {
		t.Fatalf("the sample gives no finding of the metrics: %q", want)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the findings differ:\ngot  %q\nwant %q", got, want)
	}
}
