package analytics_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// originWorkspace has the cost of the resources i-web-2 and checkout on Sep 1 and 2, 2026.
type originWorkspace struct {
	store *storage.Store
	in    *ingest.Ingester
	e     *analytics.Engine
	dir   string
}

func newOriginWorkspace(t *testing.T) *originWorkspace {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	w := &originWorkspace{store: store, in: ingest.New(store), e: analytics.New(store.DB()), dir: t.TempDir()}
	bill := "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,ChargeCategory,x_CostKind\n"
	for day := 1; day <= 2; day++ {
		bill += fmt.Sprintf("2026-09-%02d,10,10,USD,Compute,aws,acct-1,i-web-2,usage,actual\n", day)
		bill += fmt.Sprintf("2026-09-%02d,5,5,USD,Kubernetes,Kubernetes,prod-eks,checkout,usage,allocated\n", day)
	}
	w.commit(t, nil, "bill.csv", bill)
	return w
}

// commit imports a file of the user, or a file of a fetch of a connection when origin is set, and returns its import ID.
func (w *originWorkspace) commit(t *testing.T, origin *storage.ImportOrigin, name, body string) string {
	t.Helper()
	ctx := context.Background()
	var got ingest.Received
	var err error
	if origin == nil {
		got, err = w.in.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: []byte(body)})
	} else {
		p := filepath.Join(w.dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err = w.in.ReceiveFetched(ctx, *origin, p)
	}
	if err != nil {
		t.Fatal(err)
	}
	none := func(int, string) {}
	if _, err := w.in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := w.in.Validate(ctx, got.Import.ID, none); err != nil {
		t.Fatal(err)
	}
	if err := w.in.Commit(ctx, got.Import.ID, "", none); err != nil {
		t.Fatal(err)
	}
	return got.Import.ID
}

// samples makes a metrics file with one sample each step from the start for the hours, all with the value.
func samples(alias, metric string, from time.Time, hours int, step time.Duration, value float64) string {
	var b strings.Builder
	for ts := from; ts.Before(from.Add(time.Duration(hours) * time.Hour)); ts = ts.Add(step) {
		fmt.Fprintf(&b, "%s,%s,%s,%v\n", alias, ts.Format(time.RFC3339), metric, value)
	}
	return b.String()
}

const metricsHeader = "ResourceId,Timestamp,MetricName,Value\n"

var (
	sep1 = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	sep2 = sep1.Add(24 * time.Hour)
	day1 = domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-01")}
	day2 = domain.Period{From: domain.MustDate("2026-09-02"), To: domain.MustDate("2026-09-02")}
)

func connection(id string, added time.Time) *storage.ImportOrigin {
	return &storage.ImportOrigin{ConnectionID: id, Connector: "prometheus", ConnectionAddedAt: added}
}

func summary(t *testing.T, e *analytics.Engine, resource, metric string, p domain.Period) analytics.MetricSummary {
	t.Helper()
	s, err := e.MetricSummary(context.Background(), analytics.MetricSummaryRequest{Resource: resource, Metric: metric, Period: p})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The origin with the most samples on a day wins, and a tie goes to the file imports. The time of the samples differs,
// so duplicate detection does not find the copies. The samples of the connections start 1 minute after the hour for that reason.
func TestOneOriginForEachDay(t *testing.T) {
	w := newOriginWorkspace(t)
	// The file has hourly samples on both days. The connection has a step of 5 minutes on Sep 1 and hourly samples at :30 on Sep 2.
	w.commit(t, nil, "file.csv", metricsHeader+samples("i-web-2", domain.MetricCPU, sep1, 48, time.Hour, 10))
	w.commit(t, connection("c1", sep1), "fetch.csv", metricsHeader+samples("i-web-2", domain.MetricCPU, sep1.Add(time.Minute), 24, 5*time.Minute, 20)+
		samples("i-web-2", domain.MetricCPU, sep2.Add(30*time.Minute), 24, time.Hour, 30))
	if s := summary(t, w.e, "i-web-2", domain.MetricCPU, day1); s.Samples != 288 || *s.Max != 20 {
		t.Fatalf("Sep 1 must use the connection with 288 samples: got %d samples, maximum %v", s.Samples, *s.Max)
	}
	if s := summary(t, w.e, "i-web-2", domain.MetricCPU, day2); s.Samples != 24 || *s.Max != 10 {
		t.Fatalf("a tie on Sep 2 must go to the file imports: got %d samples, maximum %v", s.Samples, *s.Max)
	}
	// The records drawer shows only the samples that the tool uses.
	got, err := w.e.MetricSamples(context.Background(), analytics.MetricSamplesRequest{
		Resource: "i-web-2", Metric: domain.MetricCPU, Period: domain.Period{From: day1.From, To: day2.To}, Limit: 1000,
	})
	if err != nil || got.TotalCount != 288+24 || len(got.Samples) != 312 {
		t.Fatalf("got %v, %d samples", err, got.TotalCount)
	}
}

// A tie between two connections goes to the connection that the user added first, also when its import is the second one.
func TestTieGoesToTheConnectionAddedFirst(t *testing.T) {
	w := newOriginWorkspace(t)
	w.commit(t, connection("c-new", sep2), "new.csv", metricsHeader+samples("i-web-2", domain.MetricCPU, sep1, 24, time.Hour, 40))
	w.commit(t, connection("c-old", sep1), "old.csv", metricsHeader+samples("i-web-2", domain.MetricCPU, sep1.Add(time.Minute), 24, time.Hour, 50))
	if s := summary(t, w.e, "i-web-2", domain.MetricCPU, day1); s.Samples != 24 || *s.Max != 50 {
		t.Fatalf("got %d samples, maximum %v", s.Samples, *s.Max)
	}
}

// The rule uses only the data, so the import order does not change the samples. The deletion of an import selects the
// origin again.
func TestOriginsDoNotDependOnTheImportOrder(t *testing.T) {
	file := metricsHeader + samples("i-web-2", domain.MetricCPU, sep1, 48, time.Hour, 10)
	fetched := metricsHeader + samples("i-web-2", domain.MetricCPU, sep1.Add(time.Minute), 48, 15*time.Minute, 20)
	read := func(w *originWorkspace) []float64 {
		got, err := w.e.MetricSamples(context.Background(), analytics.MetricSamplesRequest{
			Resource: "i-web-2", Metric: domain.MetricCPU, Period: domain.Period{From: day1.From, To: day2.To}, Limit: 1000,
		})
		if err != nil {
			t.Fatal(err)
		}
		var out []float64
		for _, s := range got.Samples {
			out = append(out, s.Value)
		}
		return out
	}
	a := newOriginWorkspace(t)
	a.commit(t, nil, "file.csv", file)
	fetchID := a.commit(t, connection("c1", sep1), "fetch.csv", fetched)
	b := newOriginWorkspace(t)
	b.commit(t, connection("c1", sep1), "fetch.csv", fetched)
	fileID := b.commit(t, nil, "file.csv", file)
	if !slices.Equal(read(a), read(b)) || len(read(a)) != 192 {
		t.Fatalf("the import order changed the samples: %d and %d", len(read(a)), len(read(b)))
	}
	if _, err := a.in.Delete(context.Background(), fetchID, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := read(a); len(got) != 48 || got[0] != 10 {
		t.Fatalf("after the deletion of the fetch, the file must give the samples: got %d", len(got))
	}
	if _, err := b.in.Delete(context.Background(), fileID, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := read(b); len(got) != 192 || got[0] != 20 {
		t.Fatalf("after the deletion of the file, the connection must give the samples: got %d", len(got))
	}
}

// The two names of a Kubernetes pair count as one name, so both samples of a pair come from one origin.
func TestKubernetesPairsComeFromOneOrigin(t *testing.T) {
	w := newOriginWorkspace(t)
	// The file has hourly requests and usage. The connection has only usage samples, every 30 minutes.
	w.commit(t, nil, "file.csv", metricsHeader+samples("checkout", domain.MetricK8sCPURequest, sep1, 24, time.Hour, 4)+
		samples("checkout", domain.MetricK8sCPUUsage, sep1, 24, time.Hour, 1))
	w.commit(t, connection("c1", sep1), "fetch.csv", metricsHeader+samples("checkout", domain.MetricK8sCPUUsage, sep1.Add(time.Minute), 24, 30*time.Minute, 3))
	// The file has 48 samples of the pair and the connection 48, so the tie goes to the file imports, with all its pairs.
	got, err := w.e.RequestShares(context.Background(), "checkout", domain.MetricK8sCPURequest, domain.MetricK8sCPUUsage, day1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pairs != 24 || *got.Max != 0.25 || got.HoursWithPairs != 24 || got.DaysWithPairs != 1 || *got.UsageStep != 3600 {
		t.Fatalf("got %+v", got)
	}
}
