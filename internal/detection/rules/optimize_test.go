package rules

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The test data of the optimization rules has 40 days, so the reference date
// is day 37 and the window is days 8 to 37.
const optimizeDays = 40

// db returns the database of a test workspace, to add metrics and inventory as fixtures.
func db(e *analytics.Engine) *sql.DB { return stores[e].DB() }

// sampleEach adds one sample of the metric each hour of the days, for the alias.
func sampleEach(t *testing.T, e *analytics.Engine, alias, metric string, fromDay, toDay int, value func(h time.Time) float64) {
	t.Helper()
	tx, err := db(e).Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO metric_sample VALUES ('imp-m', 'metrics.csv', ?, ?, ?, ?, ?, 'percent', MAP {}, '')`)
	if err != nil {
		t.Fatal(err)
	}
	row := 0
	for h := start.AddDays(fromDay).Midnight(time.UTC); h.Before(start.AddDays(toDay + 1).Midnight(time.UTC)); h = h.Add(time.Hour) {
		row++
		if _, err := stmt.Exec(row, alias, h, metric, value(h)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// link adds a link from an alias of a source to a billing resource.
func link(t *testing.T, e *analytics.Engine, source, alias, resource string) {
	t.Helper()
	_, err := db(e).Exec(`INSERT INTO resource_identity VALUES (?, ?, ?, 'exact', NULL, '[]', now())`, source, alias, resource)
	if err != nil {
		t.Fatal(err)
	}
}

// observe adds an inventory record of the alias on a day.
func observe(t *testing.T, e *analytics.Engine, alias, kind, attached, instanceType string, retention *int64, labels string, day int) {
	t.Helper()
	_, err := db(e).Exec(`INSERT INTO inventory_record VALUES ('imp-i', 'inventory.csv', 1, ?, ?, NULL, NULLIF(?, ''), NULL,
		NULLIF(?, ''), ?, `+labels+`, ?)`, alias, kind, attached, instanceType, retention, start.AddDays(day).Midnight(time.UTC))
	if err != nil {
		t.Fatal(err)
	}
}

// computeData is 40 days of 10.00 USD each day for the resource, with the tags.
func computeData(resource, tags string) *data {
	var d data
	d.daily(0, optimizeDays-1, charge{service: "Compute", resource: resource, sku: "vm-4", quantity: 24, tags: tags},
		func(int) int64 { return 1000 })
	return &d
}

// level is a level with a peak at 12:00 on each tenth day.
func level(base, peak float64) func(time.Time) float64 {
	return func(h time.Time) float64 {
		if h.Hour() == 12 && h.Day()%10 == 0 {
			return peak
		}
		return base
	}
}

func TestIdleComputeFindsAServerWithLowUse(t *testing.T) {
	e := computeData("i-1", "env=prod").workspace(t)
	sampleEach(t, e, "i-1:9100", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	sampleEach(t, e, "i-1:9100", domain.MetricMemory, 0, optimizeDays-1, level(12, 12))
	link(t, e, "metrics", "i-1:9100", "i-1")
	found := evaluated(t, evaluate(t, e, idleCompute{}, domain.Date{}))
	if len(found) != 1 || found[0].Title != "Server i-1 may be idle" {
		t.Fatalf("got %+v", found)
	}
	f := found[0]
	s := f.Savings
	// B = 300.00 × 30.44 ÷ 30 = 304.40.
	if s == nil || s.Expected.CmpTo(domain.MustDecimal("304.4")) != 0 || s.Low.CmpTo(domain.MustDecimal("152.2")) != 0 ||
		f.Impact.Amount.CmpTo(*s.Expected) != 0 || f.ImpactLabel != domain.ImpactPotentialSavings {
		t.Fatalf("got savings %+v, impact %s", s, f.Impact)
	}
	// The production tag raises the risk, but it does not change the confidence.
	if f.Confidence != domain.ConfidenceHigh || f.Risk != domain.RiskHigh || filterValue(f.Scope, domain.DimensionResource) != "i-1" {
		t.Fatalf("got %s %s %v", f.Confidence, f.Risk, f.ConfidenceReasons)
	}
	if f.Evidence[0].QueryRef == nil || f.Evidence[0].QueryRef.Function != domain.QueryMetricSamples {
		t.Fatalf("the CPU evidence does not open the samples: %+v", f.Evidence[0])
	}
}

func TestIdleComputeNormalUseMakesNoFinding(t *testing.T) {
	e := computeData("i-1", "env=prod").workspace(t)
	sampleEach(t, e, "i-1", domain.MetricCPU, 0, optimizeDays-1, level(55, 90))
	link(t, e, "metrics", "i-1", "i-1")
	if found := evaluated(t, evaluate(t, e, idleCompute{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestOptimizationRulesNeedFourteenDaysOfSamples(t *testing.T) {
	e := computeData("i-1", "env=prod").workspace(t)
	sampleEach(t, e, "i-1", domain.MetricCPU, 28, optimizeDays-1, level(2, 9))
	link(t, e, "metrics", "i-1", "i-1")
	res := evaluate(t, e, idleCompute{}, domain.Date{})
	if res.Status != domain.RuleNotEnoughHistory || !strings.Contains(res.Reason, "Needs samples on 14 days") {
		t.Fatalf("got %+v", res)
	}
}

// Metrics that end before the window are the only cause, so the rule says so and names the metrics as the need.
func TestOldMetricsAskForNewerMetrics(t *testing.T) {
	e := computeData("i-1", "env=prod").workspace(t)
	sampleEach(t, e, "i-1", domain.MetricCPU, 0, 5, level(2, 9))
	link(t, e, "metrics", "i-1", "i-1")
	res := evaluate(t, e, idleCompute{}, domain.Date{})
	if res.Status != domain.RuleNotEnoughHistory || !strings.HasPrefix(res.Reason, "Metrics for 1 resource end before ") ||
		!strings.HasSuffix(res.Reason, ". Import newer metrics.") || !slices.Equal(res.Needs, []domain.DataNeed{domain.NeedMetricCPU}) {
		t.Fatalf("got %+v", res)
	}
}

// Two resources with the same name in the bill get their IDs in their titles, so that the titles differ.
func TestSharedNamesGetTheirIDs(t *testing.T) {
	var d data
	for _, id := range []string{"i-1", "i-2"} {
		d.daily(0, optimizeDays-1, charge{service: "Compute", resource: id, name: "worker", sku: "vm-4", quantity: 24}, func(int) int64 { return 1000 })
	}
	e := d.workspace(t)
	for _, id := range []string{"i-1", "i-2"} {
		sampleEach(t, e, id, domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
		link(t, e, "metrics", id, id)
	}
	var titles []string
	for _, f := range evaluated(t, evaluate(t, e, idleCompute{}, domain.Date{})) {
		titles = append(titles, f.Title)
	}
	slices.Sort(titles)
	if !slices.Equal(titles, []string{"Server worker (i-1) may be idle", "Server worker (i-2) may be idle"}) {
		t.Fatalf("got %v", titles)
	}
}

func TestLimitDifferenceInPoints(t *testing.T) {
	for _, c := range []struct{ v, limit, want string }{
		{"18", "40", "22 points below the limit"}, {"50", "30", "20 points above the limit"}, {"41", "40", "1 point above the limit"},
		{"5", "5", "At the limit"}, {"2.5", "5", "2.5 points below the limit"},
	} {
		if got := limitDifference(domain.MustDecimal(c.v), domain.MustDecimal(c.limit)).Text; got != c.want {
			t.Errorf("%s against %s: got %q, want %q", c.v, c.limit, got, c.want)
		}
	}
}

func TestIdleComputeIsTheSameOnTwoRunDates(t *testing.T) {
	e := computeData("i-1", "env=prod").workspace(t)
	sampleEach(t, e, "i-1", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	link(t, e, "metrics", "i-1", "i-1")
	a := evaluated(t, evaluate(t, e, idleCompute{}, domain.Date{}))
	b := evaluated(t, evaluate(t, e, idleCompute{}, start.AddDays(optimizeDays-4)))
	sameFindings(t, a, b)
}

func TestIdleComputeLowersTheConfidenceForMissingDataAndTags(t *testing.T) {
	e := computeData("i-1", "").workspace(t)
	sampleEach(t, e, "i-1", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	link(t, e, "metrics", "i-1", "i-1")
	found := evaluated(t, evaluate(t, e, idleCompute{}, domain.Date{}))
	if len(found) != 1 {
		t.Fatalf("got %+v", found)
	}
	// No memory metrics and no tags lower it two levels.
	f := found[0]
	if f.Confidence != domain.ConfidenceLow || len(f.MissingData) != 1 || f.MissingData[0] != "Memory metrics of i-1" ||
		!strings.Contains(strings.Join(f.ConfidenceReasons, " "), "The tool cannot tell if i-1 is a standby.") {
		t.Fatalf("got %s %v %v", f.Confidence, f.ConfidenceReasons, f.MissingData)
	}
}

func TestOnlyTheGPURuleExaminesAGPUResource(t *testing.T) {
	e := computeData("g-1", "env=prod").workspace(t)
	sampleEach(t, e, "g-1", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	sampleEach(t, e, "g-1", domain.MetricGPU, 0, optimizeDays-1, func(h time.Time) float64 {
		if h.Hour() >= 20 || h.Hour() < 8 {
			return 3
		}
		return 70
	})
	link(t, e, "metrics", "g-1", "g-1")
	if res := evaluate(t, e, idleCompute{}, domain.Date{}); res.Status != domain.RuleMissingData {
		t.Fatalf("idle compute: got %+v", res)
	}
	found := evaluated(t, evaluate(t, e, gpuUtilization{}, domain.Date{}))
	if len(found) != 1 || found[0].Title != "GPU g-1 is idle in 50\u00a0% of its hours" {
		t.Fatalf("got %+v", found)
	}
	// h = 50 %, d = 80 %: expected 304.40 × 0.5 × 0.8.
	if s := found[0].Savings; s.Expected.CmpTo(domain.MustDecimal("121.76")) != 0 || s.High.CmpTo(domain.MustDecimal("152.2")) != 0 {
		t.Fatalf("got %+v", s)
	}
	if v := found[0].Evidence[1].Value.Text; v != "20:00 to 08:00" {
		t.Fatalf("got profile %q", v)
	}
}

func TestOptimizationRulesNeedLinks(t *testing.T) {
	e := computeData("i-1", "env=prod").workspace(t)
	sampleEach(t, e, "10.0.3.4:9100", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	res := evaluate(t, e, idleCompute{}, domain.Date{})
	if res.Status != domain.RuleMissingData || res.Reason != "Needs metrics or inventory with a link to the bill." ||
		len(res.Needs) != 1 || res.Needs[0] != domain.NeedIdentityLinks {
		t.Fatalf("got %+v", res)
	}
}

func TestOversizedUsesTheInstanceTypeAndSkipsIdleServers(t *testing.T) {
	e := computeData("i-2", "env=dev;team=web").workspace(t)
	sampleEach(t, e, "i-2", domain.MetricCPU, 0, optimizeDays-1, level(18, 45))
	sampleEach(t, e, "i-2", domain.MetricMemory, 0, optimizeDays-1, level(30, 30))
	link(t, e, "metrics", "i-2", "i-2")
	link(t, e, "inventory", "i-2", "i-2")
	observe(t, e, "i-2", "instance", "", "vm-standard-4", nil, "MAP {}", 30)
	found := evaluated(t, evaluate(t, e, oversized{}, domain.Date{}))
	if len(found) != 1 || found[0].Title != "Instance i-2 may be oversized" || found[0].Confidence != domain.ConfidenceHigh {
		t.Fatalf("got %+v", found)
	}
	// expected = 304.40 × (1 − 0.5), low = expected × 0.6.
	s := found[0].Savings
	if s.Expected.CmpTo(domain.MustDecimal("152.2")) != 0 || s.Low.CmpTo(domain.MustDecimal("91.32")) != 0 ||
		!strings.Contains(s.PriceDetail, "vm-standard-4 at") {
		t.Fatalf("got %+v", s)
	}
	idle := computeData("i-3", "env=dev").workspace(t)
	sampleEach(t, idle, "i-3", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	link(t, idle, "metrics", "i-3", "i-3")
	if found := evaluated(t, evaluate(t, idle, oversized{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("an idle server got an oversized finding: %+v", found)
	}
}

func TestUnattachedStorage(t *testing.T) {
	for name, c := range map[string]struct {
		days []int
		want domain.Confidence
	}{
		"two observations": {[]int{20, 30}, domain.ConfidenceHigh},
		"one observation":  {[]int{30}, domain.ConfidenceMedium},
		"less than 7 days": {[]int{25, 30}, domain.ConfidenceMedium},
	} {
		t.Run(name, func(t *testing.T) {
			e := computeData("vol-1", "env=prod").workspace(t)
			link(t, e, "inventory", "vol-1", "vol-1")
			for _, d := range c.days {
				observe(t, e, "vol-1", "volume", "", "", nil, "MAP {}", d)
			}
			found := evaluated(t, evaluate(t, e, unattachedStorage{}, domain.Date{}))
			if len(found) != 1 || found[0].Title != "Volume vol-1 is not attached" || found[0].Confidence != c.want ||
				found[0].NextSteps.Change[0] != "Take a snapshot before you delete the volume." {
				t.Fatalf("got %+v", found)
			}
			if s := found[0].Savings; s.Expected.CmpTo(domain.MustDecimal("304.4")) != 0 || s.Low.CmpTo(domain.MustDecimal("152.2")) != 0 {
				t.Fatalf("got %+v", s)
			}
		})
	}
	e := computeData("vol-2", "").workspace(t)
	link(t, e, "inventory", "vol-2", "vol-2")
	observe(t, e, "vol-2", "volume", "i-1", "", nil, "MAP {}", 30)
	if found := evaluated(t, evaluate(t, e, unattachedStorage{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("an attached volume got a finding: %+v", found)
	}
}

// storageData is a log bucket whose stored size grows 6 % each week.
func storageData(t *testing.T, retention *int64) *analytics.Engine {
	t.Helper()
	var d data
	d.daily(0, 59, charge{service: "Object Storage", resource: "logs-1", sku: "storage"}, func(int) int64 { return 1000 })
	e := d.workspace(t)
	link(t, e, "metrics", "logs-1", "logs-1")
	link(t, e, "inventory", "logs-1", "logs-1")
	observe(t, e, "logs-1", "bucket", "", "", retention, "MAP {'purpose': 'logs'}", 50)
	first := start.Midnight(time.UTC)
	sampleEach(t, e, "logs-1", domain.MetricStorageUsed, 0, 59, func(h time.Time) float64 {
		week := float64(h.Sub(first)/(7*24*time.Hour)) + 1
		return 4e12 * (1 + 0.06*week)
	})
	return e
}

func TestLogRetention(t *testing.T) {
	e := storageData(t, nil)
	found := evaluated(t, evaluate(t, e, logRetention{}, domain.Date{}))
	if len(found) != 1 || found[0].Title != "Logs in logs-1 may be kept too long" {
		t.Fatalf("got %+v", found)
	}
	// No retention setting and no log volume lower the confidence two levels.
	f := found[0]
	if f.Confidence != domain.ConfidenceLow || len(f.MissingData) != 2 || !f.Savings.Estimated() {
		t.Fatalf("got %s %v %+v", f.Confidence, f.MissingData, f.Savings)
	}
	thirty := int64(30)
	if found := evaluated(t, evaluate(t, storageData(t, &thirty), logRetention{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("a retention of 30 days got a finding: %+v", found)
	}
}

func TestInferenceUnitCostComparesWithItsOwnHistory(t *testing.T) {
	var d data
	d.daily(0, 69, charge{service: "AI Inference", resource: "arn:x:endpoint/chat", sku: "hours", quantity: 24}, func(int) int64 { return 1200 })
	e := d.workspace(t)
	// The reference date is day 67. The current window starts on day 38 and has 20 % fewer requests.
	sampleEach(t, e, "chat", domain.MetricInferenceReqs, 0, 69, func(h time.Time) float64 {
		if h.Before(start.AddDays(38).Midnight(time.UTC)) {
			return 1000
		}
		return 800
	})
	link(t, e, "metrics", "chat", "arn:x:endpoint/chat")
	found := evaluated(t, evaluate(t, e, inferenceUnitCost{}, domain.Date{}))
	if len(found) != 1 || found[0].Title != "Cost per 1,000 requests of chat rose 25\u00a0%" {
		t.Fatalf("got %+v", found)
	}
	// u0 = 12.00 ÷ 24 = 0.50, u1 = 0.625 for each 1,000 requests, V = 19.2 × 30.44 thousand requests a month.
	if s := found[0].Savings; s.Expected.Round(2).String() != "73.06" || s.Low.Round(2).String() != "36.53" {
		t.Fatalf("got %+v", s)
	}
	// On day 60, the current window has 7 days of the old volume, so the rise is 18 %, below the limit.
	if flat := evaluated(t, evaluate(t, e, inferenceUnitCost{}, start.AddDays(60))); len(flat) != 0 {
		t.Fatalf("a rise below the limit got a finding: %+v", flat)
	}
	short := evaluate(t, e, inferenceUnitCost{}, start.AddDays(36))
	if short.Status != domain.RuleNotEnoughHistory {
		t.Fatalf("an earlier window of 7 days: got %+v", short)
	}
}

func TestKubernetesRequestsIsMissingDataInM5(t *testing.T) {
	e := computeData("i-1", "").workspace(t)
	rc := ruleContext(t, e, domain.Date{}, domain.DefaultLookbackDays)
	outcomes, err := detection.Run(context.Background(), []detection.Rule{k8sRequests{}},
		map[string]detection.Setting{"optimize.k8s_requests": {Enabled: true}}, rc, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	r := outcomes[0].Result
	if r.Status != domain.RuleMissingData || !strings.Contains(r.Reason, "Kubernetes and OpenCost connectors") {
		t.Fatalf("got %+v", r)
	}
}

func TestOmittedResourcesAreNamed(t *testing.T) {
	d := computeData("i-1", "env=prod")
	d.daily(0, optimizeDays-1, charge{service: "Compute", resource: "i-9", sku: "vm-4"}, func(int) int64 { return 1000 })
	e := d.workspace(t)
	sampleEach(t, e, "i-1", domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
	link(t, e, "metrics", "i-1", "i-1")
	sampleEach(t, e, "i-9", domain.MetricCPU, 30, optimizeDays-1, level(2, 9))
	link(t, e, "metrics", "i-9", "i-9")
	res := evaluate(t, e, idleCompute{}, domain.Date{})
	if res.Status != domain.RuleEvaluated || !slices.Contains(res.Examined, "Test Cloud\x00acct-1\x00i-1") || slices.ContainsFunc(res.Examined, func(k string) bool { return strings.HasSuffix(k, "i-9") }) ||
		!strings.Contains(strings.Join(res.Notes, " "), "i-9") {
		t.Fatalf("got %+v", res)
	}
}

// A metric value that is not a finite number is an error, and a huge finite value keeps plain digits everywhere.
func TestMetricValuesThatAreNotFiniteOrHuge(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := analytics.FloatDecimal(v); err == nil {
			t.Errorf("FloatDecimal(%v) gave no error", v)
		}
	}
	huge, err := analytics.FloatDecimal(1e120)
	if err != nil {
		t.Fatal(err)
	}
	a := observedValue("stored_size", "Stored size", "bytes", huge)
	for _, text := range []string{pctText(huge), a.Value, pctValue(huge).Number.String(), cleanValue(huge, "bytes").Number.String()} {
		if strings.ContainsAny(text, "EN") {
			t.Errorf("got %q", text)
		}
	}
}

// A resource with no cost in its window has nothing to save, so the rule examined it and its finding can end.
// A resource with cost and no samples in the window keeps its finding, and the note names it.
func TestExaminedResourcesAndCostFirst(t *testing.T) {
	var d data
	d.daily(0, 5, charge{service: "Compute", resource: "gone", sku: "vm-4"}, func(int) int64 { return 1000 })
	d.daily(0, optimizeDays-1, charge{service: "Compute", resource: "late", sku: "vm-4"}, func(int) int64 { return 1000 })
	e := d.workspace(t)
	for _, alias := range []string{"gone", "ghost"} {
		sampleEach(t, e, alias, domain.MetricCPU, 0, optimizeDays-1, level(2, 9))
		link(t, e, "metrics", alias, alias)
	}
	sampleEach(t, e, "late", domain.MetricCPU, 0, 5, level(2, 9))
	link(t, e, "metrics", "late", "late")
	res := evaluate(t, e, idleCompute{}, domain.Date{})
	if len(evaluated(t, res)) != 0 {
		t.Fatalf("got findings %+v", res.Findings)
	}
	// gone has cost before the window, so the rule examined it in its account. ghost has no cost at all.
	if !slices.Equal(res.Examined, []string{"\x00\x00ghost", "\x00\x00gone", "Test Cloud\x00acct-1\x00gone"}) {
		t.Fatalf("got examined %v", res.Examined)
	}
	if notes := strings.Join(res.Notes, " "); !strings.Contains(notes, "end before") || !strings.Contains(notes, ": late.") {
		t.Fatalf("got notes %v", res.Notes)
	}
}
