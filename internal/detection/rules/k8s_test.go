package rules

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
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

const workload = "prod-eks/shop/deployment/checkout"

// k8sCost is 40 days of allocated cost of the workload: 10.00 USD of CPU and 5.00 USD of memory each day.
func k8sCost() *data {
	var d data
	for _, sku := range []struct {
		name  string
		cents int64
	}{{"cpu", 1000}, {"memory", 500}} {
		d.daily(0, optimizeDays-1, charge{service: "Kubernetes", resource: workload, name: "checkout", sku: sku.name, account: "prod-eks",
			tags: "app=checkout;env=prod", kind: domain.CostKindAllocated}, func(int) int64 { return sku.cents })
	}
	return &d
}

// pod gives the request and the usage of the workload at a time.
type pod func(h time.Time) (cpuRequest, cpuUsage, memRequest, memUsage float64)

// steady requests 4 cores and 10 GiB. The CPU use is 0.4 cores, and 1 core in 2 hours of each day, so the CPU p95
// share is 25 %. The memory use is 3 GiB, and memPeak GiB at 12:00 on each day.
func steady(memPeak float64) pod {
	return func(h time.Time) (float64, float64, float64, float64) {
		cpu, mem := 0.4, 3.0
		if h.Hour() == 3 || h.Hour() == 15 {
			cpu = 1
		}
		if h.Hour() == 12 && h.Minute() == 0 {
			mem = memPeak
		}
		return 4, cpu, 10 * (1 << 30), mem * (1 << 30)
	}
}

// metricsCSV is a metrics file with the 4 Kubernetes names of the alias, one sample each step from day fromDay to day toDay.
func metricsCSV(alias string, fromDay, toDay int, step time.Duration, p pod) string {
	var b strings.Builder
	b.WriteString("ResourceId,Timestamp,MetricName,Value\n")
	for ts := start.AddDays(fromDay).Midnight(time.UTC); ts.Before(start.AddDays(toDay + 1).Midnight(time.UTC)); ts = ts.Add(step) {
		cr, cu, mr, mu := p(ts)
		for _, s := range []struct {
			name  string
			value float64
		}{{domain.MetricK8sCPURequest, cr}, {domain.MetricK8sCPUUsage, cu}, {domain.MetricK8sMemRequest, mr}, {domain.MetricK8sMemUsage, mu}} {
			if s.value >= 0 {
				fmt.Fprintf(&b, "%s,%s,%s,%v\n", alias, ts.Format(time.RFC3339), s.name, s.value)
			}
		}
	}
	return b.String()
}

// importMetrics commits a metrics file. With an origin, the file comes from a fetch of that connection.
func importMetrics(t *testing.T, e *analytics.Engine, origin *storage.ImportOrigin, body string) {
	t.Helper()
	ctx := context.Background()
	store := stores[e]
	in := ingest.New(store)
	var got ingest.Received
	var err error
	if origin == nil {
		got, err = in.ReceiveFiles(ctx, domain.InputUpload, "metrics.csv", map[string][]byte{"metrics.csv": []byte(body)})
	} else {
		p := filepath.Join(t.TempDir(), "fetch.csv")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err = in.ReceiveFetched(ctx, *origin, p)
	}
	if err != nil {
		t.Fatal(err)
	}
	profile, err := store.GetProfile(ctx, mappings.IDGenericMetrics)
	if err != nil {
		t.Fatal(err)
	}
	mapping, _ := ingest.FitProfile(profile.Mapping, []string{"ResourceId", "Timestamp", "MetricName", "Value"})
	none := func(int, string) {}
	if _, err := in.SetMapping(ctx, got.Import.ID, mapping, profile.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, none); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, got.Import.ID, "", none); err != nil {
		t.Fatal(err)
	}
}

// k8sWorkspace has the allocated cost of the workload and hourly samples of the pod on all days.
func k8sWorkspace(t *testing.T, p pod) *analytics.Engine {
	t.Helper()
	e := k8sCost().workspace(t)
	importMetrics(t, e, nil, metricsCSV(workload, 0, optimizeDays-1, time.Hour, p))
	return e
}

func onlyFinding(t *testing.T, res detection.Result) detection.Finding {
	t.Helper()
	found := evaluated(t, res)
	if len(found) != 1 {
		t.Fatalf("got %d findings: %+v", len(found), res)
	}
	return found[0]
}

func evidenceValue(t *testing.T, f detection.Finding, label string) string {
	t.Helper()
	for _, e := range f.Evidence {
		if strings.HasPrefix(e.Label, label) {
			switch {
			case e.Value.Number != nil:
				return e.Value.Number.String() + " " + e.Value.Unit
			case e.Value.Money != nil:
				return e.Value.Money.Rounded().String()
			}
			return e.Value.Text
		}
	}
	t.Fatalf("no evidence %q in %+v", label, f.Evidence)
	return ""
}

func TestKubernetesRequestsTrueFinding(t *testing.T) {
	e := k8sWorkspace(t, steady(5))
	f := onlyFinding(t, evaluate(t, e, k8sRequests{}, domain.Date{}))
	if f.Title != "Workload checkout may request too much CPU and memory" || filterValue(f.Scope, domain.DimensionResource) != workload ||
		!slices.Equal(f.Scope.CostKinds, []domain.CostKind{domain.CostKindAllocated}) {
		t.Fatalf("got %q, scope %+v", f.Title, f.Scope)
	}
	if evidenceValue(t, f, "CPU p95") != "25 %" || evidenceValue(t, f, "Memory maximum") != "50 %" ||
		evidenceValue(t, f, "CPU request") != "4 cores" || evidenceValue(t, f, "Memory request") != "10 GiB" ||
		evidenceValue(t, f, "Allocated CPU cost") != "300.00" || evidenceValue(t, f, "Allocated memory cost") != "150.00" {
		t.Fatalf("got evidence %+v", f.Evidence)
	}
	// The hourly samples are the only point: high, one level lower.
	if f.Confidence != domain.ConfidenceMedium || !slices.ContainsFunc(f.ConfidenceReasons, func(r string) bool {
		return r == "The usage samples of checkout are hourly averages. Short CPU and memory peaks can be higher."
	}) {
		t.Fatalf("got %s: %v", f.Confidence, f.ConfidenceReasons)
	}
	// Bc = 300.00 × 30.44 ÷ 30 = 304.40 and Bm = 152.20. rc = 0.325 and rm = 0.65.
	s := f.Savings
	if s.PriceSource != savings.PriceAllocated || s.Baseline.Amount.Round(2).String() != "456.60" ||
		s.Expected.Round(2).String() != "258.74" || s.Low.Round(2).String() != "129.37" || s.High.Round(2).String() != "304.40" ||
		s.PriceDetail != "Allocated cost of checkout: CPU 304.40 USD and memory 152.20 USD a month" {
		t.Fatalf("got %+v", s)
	}
	if !slices.Equal(f.NextSteps.Change, []string{
		"Set the CPU request of each pod of checkout to about 33 % of its current value.",
		"Set the memory request of each pod of checkout to about 65 % of its current value.",
		"Watch the CPU throttling, the memory use, and the restarts of the pods of checkout for one week after the change.",
	}) {
		t.Fatalf("got steps %q", f.NextSteps.Change)
	}
	// The line of the chart is in cores, and the limit of the rule is in the unit of the observed share.
	o := f.Observation
	if f.Risk != domain.RiskHigh || o.ChartLimit.Number.String() != "2" || o.ChartLimit.Unit != "cores" ||
		o.Limit.Number.String() != "50" || o.Limit.Unit != "%" || o.Observed.Unit != "%" {
		t.Fatalf("got risk %s, chart limit %+v, limit %+v", f.Risk, o.ChartLimit, o.Limit)
	}
	// The monthly costs are totals, so they show with the decimals of the currency.
	for _, a := range s.Assumptions {
		if (a.ID == savings.ObservedCPUCost || a.ID == savings.ObservedMemoryCost) && (a.Unit != savings.UnitAmount || a.Currency != "USD") {
			t.Errorf("got %+v", a)
		}
	}
	// The same data with another run date gives the same finding.
	sameFindings(t, []detection.Finding{f}, evaluated(t, evaluate(t, e, k8sRequests{}, start.AddDays(optimizeDays-4))))
}

// Samples every 15 minutes show short peaks, so the finding keeps the confidence high.
func TestKubernetesRequestsShortStepsKeepHighConfidence(t *testing.T) {
	e := k8sCost().workspace(t)
	importMetrics(t, e, nil, metricsCSV(workload, 0, optimizeDays-1, 15*time.Minute, steady(5)))
	if f := onlyFinding(t, evaluate(t, e, k8sRequests{}, domain.Date{})); f.Confidence != domain.ConfidenceHigh {
		t.Fatalf("got %s: %v", f.Confidence, f.ConfidenceReasons)
	}
}

func TestKubernetesWorkloadThatUsesItsRequestsHasNoFinding(t *testing.T) {
	e := k8sWorkspace(t, func(time.Time) (float64, float64, float64, float64) { return 1, 0.8, 2 << 30, 1.6 * (1 << 30) })
	res := evaluate(t, e, k8sRequests{}, domain.Date{})
	if len(evaluated(t, res)) != 0 || !slices.Contains(res.Examined, savings.AnyAccountKey(workload)) {
		t.Fatalf("got %+v", res)
	}
}

func TestKubernetesPairsOnTenDaysAreNotEnough(t *testing.T) {
	e := k8sCost().workspace(t)
	importMetrics(t, e, nil, metricsCSV(workload, optimizeDays-12, optimizeDays-3, time.Hour, steady(5)))
	notEnoughHistory(t, evaluate(t, e, k8sRequests{}, domain.Date{}), 14)
}

// The samples are sums over the pods. When the replicas double, the requests and the use double at the same time.
func TestKubernetesReplicasThatChangeGiveTheSameShares(t *testing.T) {
	double := func(h time.Time) (float64, float64, float64, float64) {
		cr, cu, mr, mu := steady(5)(h)
		if h.Day()%2 == 0 {
			return 2 * cr, 2 * cu, 2 * mr, 2 * mu
		}
		return cr, cu, mr, mu
	}
	one := onlyFinding(t, evaluate(t, k8sWorkspace(t, steady(5)), k8sRequests{}, domain.Date{}))
	two := onlyFinding(t, evaluate(t, k8sWorkspace(t, double), k8sRequests{}, domain.Date{}))
	if one.Savings.Expected.CmpTo(*two.Savings.Expected) != 0 || evidenceValue(t, two, "CPU p95") != "25 %" {
		t.Fatalf("got %s and %s", one.Savings.Expected, two.Savings.Expected)
	}
}

// Request and usage samples with different times make no pairs, so the rule omits the workload.
func TestKubernetesSamplesAtDifferentTimesGiveNoPairs(t *testing.T) {
	e := k8sCost().workspace(t)
	requests := func(time.Time) (float64, float64, float64, float64) { return 4, -1, 10 << 30, -1 }
	usage := func(time.Time) (float64, float64, float64, float64) { return -1, 0.4, -1, 3 << 30 }
	importMetrics(t, e, nil, metricsCSV(workload, 0, optimizeDays-1, time.Hour, requests))
	shifted := strings.ReplaceAll(metricsCSV(workload, 0, optimizeDays-1, time.Hour, usage), ":00:00Z", ":30:00Z")
	importMetrics(t, e, nil, shifted)
	res := evaluate(t, e, k8sRequests{}, domain.Date{})
	if res.Status != domain.RuleNotEnoughHistory || len(res.Findings) != 0 {
		t.Fatalf("got %+v", res)
	}
}

// A request of 0 gives no pair. A workload with no memory pairs has a memory part of 0 and a lower confidence.
func TestKubernetesZeroRequestsGiveNoPairs(t *testing.T) {
	noMemory := func(h time.Time) (float64, float64, float64, float64) {
		cr, cu, _, mu := steady(5)(h)
		return cr, cu, 0, mu
	}
	f := onlyFinding(t, evaluate(t, k8sWorkspace(t, noMemory), k8sRequests{}, domain.Date{}))
	// The CPU part only: 304.40 × (1 − 0.325) = 205.47.
	if f.Title != "Workload checkout may request too much CPU" || f.Savings.Expected.Round(2).String() != "205.47" ||
		f.Confidence != domain.ConfidenceLow || !slices.Equal(f.MissingData, []string{"Memory metrics of checkout"}) {
		t.Fatalf("got %q, %s, %s, %v", f.Title, f.Savings.Expected, f.Confidence, f.MissingData)
	}
	zero := func(time.Time) (float64, float64, float64, float64) { return 0, 0.4, 0, 3 << 30 }
	res := evaluate(t, k8sWorkspace(t, zero), k8sRequests{}, domain.Date{})
	if res.Status != domain.RuleNotEnoughHistory || !strings.Contains(res.Reason, "0 days") {
		t.Fatalf("got %+v", res)
	}
}

// The note names the workloads with no request above 0, when the rule examined other workloads.
func TestKubernetesNoteNamesWorkloadsWithNoRequest(t *testing.T) {
	d := k8sCost()
	d.daily(0, optimizeDays-1, charge{service: "Kubernetes", resource: "prod-eks/shop/deployment/cart", name: "cart", sku: "cpu",
		account: "prod-eks", kind: domain.CostKindAllocated}, func(int) int64 { return 100 })
	e := d.workspace(t)
	importMetrics(t, e, nil, metricsCSV(workload, 0, optimizeDays-1, time.Hour, steady(5))+
		strings.TrimPrefix(metricsCSV("prod-eks/shop/deployment/cart", 0, optimizeDays-1, time.Hour,
			func(time.Time) (float64, float64, float64, float64) { return 0, 0.1, -1, -1 }), "ResourceId,Timestamp,MetricName,Value\n"))
	res := evaluate(t, e, k8sRequests{}, domain.Date{})
	if len(evaluated(t, res)) != 1 || !slices.Contains(res.Notes, "1 workload has no CPU request: cart.") {
		t.Fatalf("got %+v", res)
	}
}

// A memory maximum share of 70 % passes only the CPU condition.
func TestKubernetesMemoryAboveTheLimitGivesOnlyACPUStep(t *testing.T) {
	f := onlyFinding(t, evaluate(t, k8sWorkspace(t, steady(7)), k8sRequests{}, domain.Date{}))
	// 304.40 × (1 − 0.325) = 205.47, and the high value 304.40 × (1 − 0.25) = 228.30. The memory part is 0.
	if f.Title != "Workload checkout may request too much CPU" || f.Savings.Expected.Round(2).String() != "205.47" ||
		f.Savings.High.Round(2).String() != "228.30" {
		t.Fatalf("got %q, %+v", f.Title, f.Savings)
	}
	if len(f.NextSteps.Change) != 2 || !strings.HasPrefix(f.NextSteps.Change[0], "Set the CPU request") {
		t.Fatalf("got steps %q", f.NextSteps.Change)
	}
}

// Only the memory condition passes: the title says memory, and the observation compares with the memory limit.
func TestKubernetesOnlyMemory(t *testing.T) {
	busy := func(h time.Time) (float64, float64, float64, float64) {
		_, _, mr, mu := steady(4)(h)
		return 1, 0.8, mr, mu
	}
	f := onlyFinding(t, evaluate(t, k8sWorkspace(t, busy), k8sRequests{}, domain.Date{}))
	if f.Title != "Workload checkout may request too much memory" || f.Observation.Difference.Text != "10 points below the limit" ||
		f.Observation.Limit.Number.String() != "50" {
		t.Fatalf("got %q, %+v, limit %+v", f.Title, f.Observation.Difference, f.Observation.Limit)
	}
}

// Allocated cost is a share of actual cost, so the anomaly rules and the M5 optimization rules do not read it.
func TestAllocatedCostGivesNoAnomalyAndNoM5Finding(t *testing.T) {
	var d data
	d.daily(0, optimizeDays-1, charge{service: "Kubernetes", resource: "node-1", sku: "cpu", kind: domain.CostKindAllocated},
		func(day int) int64 {
			if day == optimizeDays-5 {
				return 100000
			}
			return 1000
		})
	e := d.workspace(t)
	for _, r := range []detection.Rule{spike{}, newCost{}} {
		if found := evaluated(t, evaluate(t, e, r, domain.Date{})); len(found) != 0 {
			t.Fatalf("%s: got %+v", r.ID(), found)
		}
	}
	sampleEach(t, e, "node-1", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	link(t, e, "metrics", "node-1", "node-1")
	if found := evaluated(t, evaluate(t, e, idleCompute{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("idle compute used allocated cost: %+v", found)
	}
}

// CPU samples of the Docker connector lower the confidence of the utilization rules (section 5.4.3, point 5).
func TestDockerSamplesLowerTheConfidence(t *testing.T) {
	e := computeData("host-1", "env=dev").workspace(t)
	var b strings.Builder
	b.WriteString("ResourceId,Timestamp,MetricName,Value\n")
	for ts := start.Midnight(time.UTC); ts.Before(start.AddDays(optimizeDays).Midnight(time.UTC)); ts = ts.Add(time.Hour) {
		fmt.Fprintf(&b, "host-1,%s,%s,2\n", ts.Format(time.RFC3339), domain.MetricCPU)
	}
	importMetrics(t, e, &storage.ImportOrigin{ConnectionID: "c1", Connector: dockerConnector, ConnectionAddedAt: start.Time()}, b.String())
	f := onlyFinding(t, evaluate(t, e, idleCompute{}, domain.Date{}))
	if !slices.Contains(f.ConfidenceReasons, "The Docker connection counts only the containers on host-1.") {
		t.Fatalf("got %v", f.ConfidenceReasons)
	}
}
