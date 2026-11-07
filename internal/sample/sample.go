package sample

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The sample covers 120 days that end on a fixed date, so that every run
// makes the same data.
var (
	FirstDate = domain.MustDate("2026-06-13")
	LastDate  = domain.MustDate("2026-10-10")
)

// File names of the sample data set.
const (
	BillingFile   = "sample-billing.csv"
	RestatedFile  = "sample-billing-2026-09-restated.csv"
	MetricsFile   = "sample-metrics.csv"
	InventoryFile = "sample-inventory.csv"
)

// InferenceResource is the resource ID of the inference endpoint in the bill.
// The metrics name it chat-prod, which the suffix method links.
const InferenceResource = "arn:sample:inference:us-east-1:111122223333:endpoint/chat-prod"

// Planted scenarios. The tests and expected_findings.yaml use these values.
var (
	PriceIncreaseDate = domain.MustDate("2026-09-06")
	CommitmentDate    = domain.MustDate("2026-07-22")
	SpikeDate         = domain.MustDate("2026-08-26")
	NewServiceDate    = domain.MustDate("2026-09-15")
)

// RestatedRows is the number of rows that the second September file changes.
const RestatedRows = 18

const (
	provider = "Sample Cloud"
	prodMain = "prod-main"
	euProd   = "eu-prod"
	seed1    = 20260613
	seed2    = 120
)

var columns = []string{
	"ChargePeriodStart", "ChargePeriodEnd", "BilledCost", "EffectiveCost", "ListCost", "BillingCurrency",
	"ServiceName", "ProviderName", "BillingAccountId", "SubAccountId", "ResourceId", "ResourceName", "RegionId",
	"SkuId", "SkuPriceId", "PricingCategory", "ConsumedQuantity", "ConsumedUnit", "ChargeCategory",
	"ChargeFrequency", "BillingPeriodStart", "Tags", "x_LineItemId",
}

// row is one charge of the sample. Amounts are in units of 0.0001.
type row struct {
	start, end    time.Time
	billed        int64
	effective     int64
	list          int64
	currency      string
	service       string
	account       string
	sub           string
	resource      string
	resourceName  string
	region        string
	sku           string
	skuPrice      string
	pricing       string
	quantity      int64 // units of 0.001
	unit          string
	category      string
	frequency     string
	tags          string
	lineItemID    string
	hasQuantity   bool
	hasListCost   bool
	billingPeriod domain.Date
}

// Files returns the six files of the sample: all billing data, a second
// September file of account prod-main in which 18 rows changed, the metrics,
// the inventory, and the allocated cost and the metrics of the Kubernetes cluster.
func Files() map[string][]byte {
	rows := generate()
	var september []row
	restated := 0
	for _, r := range rows {
		if r.account != prodMain || r.billingPeriod.Compare(domain.MustDate("2026-09-01")) != 0 {
			continue
		}
		if r.service == "Data Transfer" && restated < RestatedRows {
			restated++
			r.billed += r.billed * 7 / 100
			r.effective = r.billed
			r.list = r.billed
		}
		september = append(september, r)
	}
	return map[string][]byte{
		BillingFile: write(rows), RestatedFile: write(september), MetricsFile: metrics(), InventoryFile: inventory(),
		KubernetesCostFile: kubernetesCost(), KubernetesMetricsFile: kubernetesMetrics(),
	}
}

// generate makes all rows in charge date order.
func generate() []row {
	g := &generator{rnd: rand.New(rand.NewPCG(seed1, seed2))}
	for d := FirstDate; d.Compare(LastDate) <= 0; d = d.AddDays(1) {
		g.day(d)
	}
	return g.rows
}

type generator struct {
	rnd  *rand.Rand
	rows []row
	// next numbers the line items. The inference rows of milestone M5 have their own IDs, so the IDs of the other rows stay the same.
	next int
}

// noise returns v changed by up to plus or minus pct percent.
func (g *generator) noise(v int64, pct int) int64 {
	return v + v*int64(g.rnd.IntN(2*pct+1)-pct)/100
}

func weekend(d domain.Date) bool {
	w := d.Time().Weekday()
	return w == time.Saturday || w == time.Sunday
}

// partial reports whether d is one of the last 2 days, which have only part of their data.
func partial(d domain.Date) bool { return d.Compare(LastDate.AddDays(-2)) > 0 }

func (g *generator) day(d domain.Date) {
	g.prodMain(d)
	g.euProd(d)
	r := usageRow(d, prodMain, "AI Inference", InferenceResource, "endpoint-hours", "Hours", 24000, 5000, "env=prod;team=ml")
	g.append(d, r, fmt.Sprintf("li-%s-%s-inference", prodMain, d))
}

// usage adds a usage charge of one day.
func (g *generator) usage(d domain.Date, account, service, resource, sku, unit string, quantity, rate int64, tags string) {
	g.add(d, usageRow(d, account, service, resource, sku, unit, quantity, rate, tags))
}

// usageRow makes a usage charge of one day: quantity in units of 0.001, rate
// in units of 0.0001 per unit.
func usageRow(d domain.Date, account, service, resource, sku, unit string, quantity, rate int64, tags string) row {
	cost := quantity * rate / 1000
	return row{
		start: d.Time(), end: d.AddDays(1).Time(), billed: cost, effective: cost, list: cost,
		currency: currencyOf(account), service: service, account: account, resource: resource, resourceName: resource,
		region: regionOf(account), sku: sku, skuPrice: sku + "-hourly", pricing: "standard", quantity: quantity,
		unit: unit, category: "usage", frequency: "usage_based", tags: tags, hasQuantity: true, hasListCost: true,
	}
}

func (g *generator) add(d domain.Date, r row) {
	g.append(d, r, fmt.Sprintf("li-%s-%s-%03d", r.account, d, g.next))
	g.next++
}

// append adds a row with its line item ID.
func (g *generator) append(d domain.Date, r row, lineItemID string) {
	t := d.Time()
	r.billingPeriod = domain.NewDate(t.Year(), t.Month(), 1)
	r.sub = r.account + "-main"
	r.lineItemID = lineItemID
	g.rows = append(g.rows, r)
}

func currencyOf(account string) string {
	if account == euProd {
		return "EUR"
	}
	return "USD"
}

func regionOf(account string) string {
	if account == euProd {
		return "eu-west-1"
	}
	return "us-east-1"
}

func (g *generator) prodMain(d domain.Date) {
	const web = "env=prod;team=web"
	day := FirstDate.DaysUntil(d)
	rate := int64(2000)
	if d.Compare(PriceIncreaseDate) >= 0 {
		rate = 2300
	}
	g.usage(d, prodMain, "Compute", "i-web-1", "vm-standard-4", "Hours", 24000, rate, web)
	g.usage(d, prodMain, "Compute", "i-web-2", "vm-standard-4", "Hours", 24000, rate, web)
	g.compute(d)
	g.usage(d, prodMain, "Object Storage", "logs-archive", "storage-standard", "GB-Months",
		(4000000+int64(day/7)*240000+int64(day%7)*30000)/30, 230, "env=prod;team=platform")
	g.usage(d, prodMain, "Object Storage", "media-uploads", "storage-standard", "GB-Months", g.noise(2000000, 1)/30, 230, web)
	g.usage(d, prodMain, "Block Storage", "vol-db-1", "volume-ssd", "GB-Months", 500000/30, 1000, "env=prod;team=data")
	g.usage(d, prodMain, "Block Storage", "vol-orphan-1", "volume-ssd", "GB-Months", 200000/30, 1000, "")
	g.usage(d, prodMain, "Managed Database", "db-main", "db-large", "Hours", 24000, 2000, "env=prod;team=data")
	if d.Compare(NewServiceDate) >= 0 {
		g.usage(d, prodMain, "Vector DB", "vdb-prod", "vector-pod", "Hours", 24000, 2625, "env=prod;team=search")
	}
	g.monthly(d)
	if partial(d) {
		return
	}
	g.usage(d, prodMain, "GPU Compute", "gpu-node-1", "gpu-a10", "Hours", 24000, 11000, "env=prod;team=ml")
	g.usage(d, prodMain, "GPU Compute", "gpu-node-2", "gpu-a10", "Hours", 24000, 11000, "env=prod;team=ml")
	g.usage(d, prodMain, "Kubernetes", "k8s-prod", "cluster-fee", "Hours", 24000, 1000, "env=prod;team=platform")
	batch := int64(48000)
	if weekend(d) {
		batch = 16000
	}
	g.usage(d, prodMain, "Kubernetes", "k8s-batch-pool", "node-standard-2", "Hours", batch, 1500, "env=prod;team=platform")
	transfer := g.noise(120000, 4)
	if weekend(d) {
		transfer = transfer * 6 / 10
	}
	if d.Compare(SpikeDate) == 0 {
		transfer *= 8
	}
	g.usage(d, prodMain, "Data Transfer", "", "transfer-out", "GB", transfer, 900, "")
	g.usage(d, prodMain, "Load Balancer", "lb-web", "lb-hours", "Hours", 24000, 250, web)
	cdn := g.noise(180000, 5)
	if weekend(d) {
		cdn = cdn * 7 / 10
	}
	g.usage(d, prodMain, "CDN", "cdn-media", "cdn-requests", "10K requests", cdn, 100, web)
	g.usage(d, prodMain, "Monitoring", "", "metrics-ingest", "GB", g.noise(32000, 3), 1000, "env=prod;team=platform")
	g.usage(d, prodMain, "Message Queue", "queue-orders", "queue-requests", "1M requests", g.noise(20000, 5), 4000, web)
}

// compute adds the database host: on demand before the commitment purchase,
// covered by the commitment after it.
func (g *generator) compute(d domain.Date) {
	r := usageRow(d, prodMain, "Compute", "i-db-host", "vm-memory-8", "Hours", 24000, 12500, "env=prod;team=data")
	if d.Compare(CommitmentDate) < 0 {
		g.add(d, r)
		return
	}
	r.billed, r.effective, r.pricing = 0, 240000, "committed"
	g.add(d, r)
	if d.Compare(CommitmentDate) == 0 {
		g.add(d, row{
			start: d.Time(), end: d.AddDays(1).Time(), billed: 87600000, effective: 0, currency: "USD",
			service: "Compute", account: prodMain, region: "us-east-1", sku: "commitment-1yr", skuPrice: "commitment-1yr-upfront",
			pricing: "committed", category: "purchase", frequency: "one_time", tags: "env=prod;team=data",
		})
	}
}

// monthly adds the charges of the first day of a month:
//   - the support fee with no charge frequency, so that analytics infers it
//   - a credit
//   - the DNS zone fee for the whole month of each finished month
func (g *generator) monthly(d domain.Date) {
	t := d.Time()
	if t.Day() == 15 {
		g.add(d, row{
			start: d.Time(), end: d.AddDays(1).Time(), billed: -250000, effective: -250000, currency: "USD",
			service: "Compute", account: prodMain, region: "us-east-1", category: "credit", frequency: "one_time",
		})
	}
	if t.Day() != 1 {
		return
	}
	g.add(d, row{
		start: d.Time(), end: d.AddDays(1).Time(), billed: 1500000, effective: 1500000, currency: "USD",
		service: "Support", account: prodMain, category: "usage",
	})
	next := domain.NewDate(t.Year(), t.Month()+1, 1)
	if next.Compare(LastDate) <= 0 {
		g.add(d, row{
			start: d.Time(), end: next.Time(), billed: 150000, effective: 150000, list: 150000, hasListCost: true,
			currency: "USD", service: "DNS", account: prodMain, sku: "hosted-zone", pricing: "standard",
			category: "usage", frequency: "recurring", quantity: 3000, unit: "Zones", hasQuantity: true,
		})
	}
}

func (g *generator) euProd(d domain.Date) {
	const tags = "Environment=prod;team=eu"
	g.usage(d, euProd, "Compute", "i-eu-1", "vm-standard-4", "Hours", 24000, 2100, tags)
	g.usage(d, euProd, "Object Storage", "eu-assets", "storage-standard", "GB-Months", 800000/30, 210, tags)
	g.usage(d, euProd, "Managed Database", "db-eu", "db-medium", "Hours", 24000, 1625, tags)
	if partial(d) {
		return
	}
	transfer := g.noise(40000, 5)
	if weekend(d) {
		transfer = transfer * 6 / 10
	}
	g.usage(d, euProd, "Data Transfer", "", "transfer-out", "GB", transfer, 800, "")
}

func write(rows []row) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	// Writes to a bytes.Buffer cannot fail.
	_ = w.Write(columns)
	for _, r := range rows {
		quantity, unit, list := "", "", ""
		if r.hasQuantity {
			quantity, unit = decimal(r.quantity, 3), r.unit
		}
		if r.hasListCost {
			list = decimal(r.list, 4)
		}
		_ = w.Write([]string{
			r.start.Format(time.RFC3339), r.end.Format(time.RFC3339), decimal(r.billed, 4), decimal(r.effective, 4),
			list, r.currency, r.service, provider, r.account, r.sub, r.resource, r.resourceName, r.region,
			r.sku, r.skuPrice, r.pricing, quantity, unit, r.category, r.frequency, r.billingPeriod.String(),
			r.tags, r.lineItemID,
		})
	}
	w.Flush()
	return b.Bytes()
}

// decimal formats v × 10^-places, for example 123456 with 4 places as "12.3456".
func decimal(v int64, places int) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	unit := int64(1)
	for range places {
		unit *= 10
	}
	return fmt.Sprintf("%s%d.%0*d", sign, v/unit, places, v%unit)
}
