package sample

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// File names of the Kubernetes part of the sample (milestone M6). The files have the formats that the OpenCost
// connector writes, but the sample has no connection (section 7.1).
const (
	KubernetesCostFile    = "sample-kubernetes-cost.csv"
	KubernetesMetricsFile = "sample-kubernetes-metrics.csv"
)

// Cluster is the billing account of the Kubernetes sample, and Namespace its sub-account.
const (
	Cluster   = "prod-eks"
	Namespace = "shop"
)

// Workload IDs of the Kubernetes sample (section 5.1.8). checkout requests much more than it uses, and cart uses most of its requests.
const (
	CheckoutWorkload = "prod-eks/shop/deployment/checkout"
	CartWorkload     = "prod-eks/shop/deployment/cart"
)

// MemoryPeakHour is the hour of PeakDate with the highest memory use of each workload.
const MemoryPeakHour = 14

const (
	kubernetesSeed = 6
	gib            = 1 << 30
)

// costBillingHeader has the columns of the billing file of the OpenCost connector (section 5.9.7).
var costBillingHeader = []string{
	"ChargePeriodStart", "ChargePeriodEnd", "BilledCost", "EffectiveCost", "BillingCurrency",
	"ProviderName", "BillingAccountId", "SubAccountId", "ServiceName", "ServiceCategory",
	"ResourceId", "ResourceName", "SkuId", "ConsumedQuantity", "ConsumedUnit",
	"ChargeCategory", "ChargeFrequency", "Tags", "x_LineItemId", "x_CostKind",
}

// workload is one workload of the sample with its requests, its use, and its cost each day.
type workload struct {
	id, name string
	// cpuRequest is in cores, and memRequest in bytes. cpu is the level of the CPU use each hour.
	cpuRequest, memRequest float64
	cpu                    level
	// memLow and memHigh are the range of the memory use in GiB, and memPeak the use at MemoryPeakHour of PeakDate.
	memLow, memHigh, memPeak float64
	// The quantity and the cost of each SKU each day. The quantity is the request × 24 hours.
	cpuHours, memHours string
	cpuCost, memCost   string
}

var workloads = []workload{
	{
		id: CheckoutWorkload, name: "checkout", cpuRequest: 4, memRequest: 10 * gib,
		cpu:    level{low: 0.4, high: 0.9, p95: 1.0, peakLow: 1.1, peakHigh: 1.4, max: 1.4},
		memLow: 2.5, memHigh: 3.5, memPeak: 4,
		cpuHours: "96", memHours: "240", cpuCost: "3.84", memCost: "1.20",
	},
	{
		id: CartWorkload, name: "cart", cpuRequest: 1, memRequest: 2 * gib,
		cpu:    level{low: 0.6, high: 0.7, p95: 0.8, peakLow: 0.9, peakHigh: 0.9, max: 0.9},
		memLow: 1.2, memHigh: 1.4, memPeak: 1.5,
		cpuHours: "24", memHours: "48", cpuCost: "0.96", memCost: "0.24",
	},
}

// kubernetesCost makes sample-kubernetes-cost.csv: one row for each workload, SKU, and day of the 120 days, with the
// same amount and quantity on all days.
func kubernetesCost() []byte {
	var rows [][]string
	for d := FirstDate; d.Compare(LastDate) <= 0; d = d.AddDays(1) {
		day, next := d.String(), d.AddDays(1).String()
		for _, w := range workloads {
			tags := "app=" + w.name + ";env=prod;team=" + Namespace
			for _, sku := range []struct{ id, quantity, unit, cost string }{
				{"cpu", w.cpuHours, "core-hours", w.cpuCost}, {"memory", w.memHours, "GiB-hours", w.memCost},
			} {
				rows = append(rows, []string{
					day, next, sku.cost, sku.cost, "USD", "Kubernetes", Cluster, Namespace, "Kubernetes", "Compute",
					w.id, w.name, sku.id, sku.quantity, sku.unit, "usage", "usage_based", tags,
					fmt.Sprintf("%s|%s|%s", w.id, sku.id, day), string(domain.CostKindAllocated),
				})
			}
		}
	}
	return writeCSV(costBillingHeader, rows)
}

// kubernetesMetrics makes sample-kubernetes-metrics.csv: the 4 Kubernetes metric names of each workload, one sample
// each hour at the start of the hour, for the days of sample-metrics.csv.
func kubernetesMetrics() []byte {
	rnd := rand.New(rand.NewPCG(kubernetesSeed, seed2))
	var rows [][]string
	for d := MetricsFirstDate; d.Compare(LastDate) <= 0; d = d.AddDays(1) {
		for _, w := range workloads {
			cpu := w.cpu.day(rnd, d == PeakDate)
			for h := range 24 {
				t := d.Time().Add(time.Duration(h) * time.Hour).Format(time.RFC3339)
				mem := math.Round((w.memLow + (w.memHigh-w.memLow)*rnd.Float64()) * gib)
				if d == PeakDate && h == MemoryPeakHour {
					mem = w.memPeak * gib
				}
				for _, s := range []struct {
					metric, unit string
					value        float64
				}{
					{domain.MetricK8sCPURequest, domain.UnitCores, w.cpuRequest},
					{domain.MetricK8sCPUUsage, domain.UnitCores, cpu[h]},
					{domain.MetricK8sMemRequest, domain.UnitBytes, w.memRequest},
					{domain.MetricK8sMemUsage, domain.UnitBytes, mem},
				} {
					rows = append(rows, []string{w.id, t, s.metric, strconv.FormatFloat(s.value, 'f', -1, 64), s.unit, ""})
				}
			}
		}
	}
	return writeCSV([]string{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"}, rows)
}
