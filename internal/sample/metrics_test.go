package sample

import (
	"context"
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestSampleLinksMatchTheExpectations(t *testing.T) {
	data, err := os.ReadFile("testdata/expected_findings.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Identity map[domain.AliasSource]map[domain.MatchMethod]yaml.Node `yaml:"identity"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for source, methods := range doc.Identity {
		for method, node := range methods {
			if method == domain.MatchNone {
				var aliases []string
				if err := node.Decode(&aliases); err != nil {
					t.Fatal(err)
				}
				for _, a := range aliases {
					want[string(source)+" "+a] = string(method)
				}
				continue
			}
			var links map[string]string
			if err := node.Decode(&links); err != nil {
				t.Fatal(err)
			}
			for a, id := range links {
				want[string(source)+" "+a] = string(method) + " " + id
			}
		}
	}
	w := importSample(t)
	rows, err := w.store.IdentityRows(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		v := string(r.Method)
		if r.BillingResourceID != "" {
			v += " " + r.BillingResourceID
		}
		got[string(r.Source)+" "+r.Alias] = v
	}
	if len(got) != len(want) {
		t.Errorf("got %d aliases, want %d", len(got), len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q, want %q", k, got[k], v)
		}
	}
}

func TestSampleMetricsHaveThePlantedValues(t *testing.T) {
	w := importSample(t)
	ctx := context.Background()
	window := period("2026-09-09", "2026-10-08")
	for _, c := range []struct {
		resource, metric string
		p95, max         float64
	}{
		{"i-web-1", domain.MetricCPU, 55, 75},
		{"i-web-2", domain.MetricCPU, 18, 45},
		{"i-web-2", domain.MetricMemory, 30, 38},
		{"i-eu-1", domain.MetricCPU, 2, 9},
		{"i-eu-1", domain.MetricMemory, 12, 15},
	} {
		s, err := w.an.MetricSummary(ctx, analytics.MetricSummaryRequest{Resource: c.resource, Metric: c.metric, Period: window})
		if err != nil {
			t.Fatal(err)
		}
		if s.Samples != 720 || *s.P95 != c.p95 || *s.Max != c.max || s.CoveragePct != 100 || s.DaysWithSamples != 30 ||
			!slices.Equal(s.Aliases, []string{c.resource + ":9100"}) || s.Unit != domain.UnitPercent {
			t.Errorf("%s %s: got %+v", c.resource, c.metric, s)
		}
	}
	gpu, err := w.an.MetricSummary(ctx, analytics.MetricSummaryRequest{Resource: "gpu-node-1", Metric: domain.MetricGPU, Period: window})
	if err != nil {
		t.Fatal(err)
	}
	if gpu.Samples != 720 || *gpu.P50 >= 5 || *gpu.Max > 75 {
		t.Errorf("gpu-node-1: got %+v", gpu)
	}
}

// The Kubernetes workloads have the planted shares of their requests (section 7.1).
func TestSampleKubernetesSharesHaveThePlantedValues(t *testing.T) {
	w := importSample(t)
	window := period("2026-09-09", "2026-10-08")
	for _, c := range []struct {
		resource string
		pc, mm   float64
	}{{CheckoutWorkload, 0.25, 0.4}, {CartWorkload, 0.8, 0.75}} {
		cpu, err := w.an.RequestShares(context.Background(), c.resource, domain.MetricK8sCPURequest, domain.MetricK8sCPUUsage, window)
		if err != nil {
			t.Fatal(err)
		}
		mem, err := w.an.RequestShares(context.Background(), c.resource, domain.MetricK8sMemRequest, domain.MetricK8sMemUsage, window)
		if err != nil {
			t.Fatal(err)
		}
		if cpu.Pairs != 720 || cpu.HoursWithPairs != 720 || cpu.DaysWithPairs != 30 || *cpu.P95 != c.pc || *mem.Max != c.mm || *cpu.UsageStep != 3600 {
			t.Errorf("%s: got CPU %+v and memory %+v", c.resource, cpu, mem)
		}
	}
}

func TestSampleInventoryRecords(t *testing.T) {
	w := importSample(t)
	res, err := w.an.InventoryRecords(context.Background(), analytics.InventoryRecordsRequest{Resource: "vol-orphan-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 2 || res.Records[0].ObservedAt.Format("2006-01-02") != "2026-10-03" ||
		res.Records[0].AttachedTo != "" || res.Records[0].ResourceType != "volume" || *res.Records[0].SizeBytes != 200e9 ||
		res.Records[0].SourceFile != InventoryFile {
		t.Fatalf("got %+v", res.Records)
	}
	logs, err := w.an.InventoryRecords(context.Background(), analytics.InventoryRecordsRequest{Resource: "logs-archive"})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs.Records) != 2 || logs.Records[0].Labels["purpose"] != "logs" || logs.Records[0].RetentionDays != nil {
		t.Fatalf("got %+v", logs.Records)
	}
}

func TestSampleMetricsCoverage(t *testing.T) {
	w := importSample(t)
	c, err := w.an.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := c.Metrics
	// The 7 resources of sample-metrics.csv and the 2 workloads of sample-kubernetes-metrics.csv.
	if m.LinkedResources != 9 || m.Metrics.Linked != 9 || m.Metrics.Unlinked != 1 || m.Inventory.Linked != 4 ||
		m.FirstSample.Format("2006-01-02") != MetricsFirstDate.String() || m.NewestObservation.Format("2006-01-02") != "2026-10-03" {
		t.Fatalf("got %+v", m)
	}
	// Metrics never change the dates of the billing data (section 5.1.8).
	if c.DataEndDate.String() != LastDate.String() || c.ReferenceDate.String() != "2026-10-08" {
		t.Fatalf("got %s and %s", c.DataEndDate, c.ReferenceDate)
	}
}
