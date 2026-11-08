package opencost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/daily"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var (
	metricsHeader = []string{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"}
	billingHeader = []string{
		"ChargePeriodStart", "ChargePeriodEnd", "BilledCost", "EffectiveCost", "BillingCurrency",
		"ProviderName", "BillingAccountId", "SubAccountId", "ServiceName", "ServiceCategory",
		"ResourceId", "ResourceName", "SkuId", "ConsumedQuantity", "ConsumedUnit",
		"ChargeCategory", "ChargeFrequency", "Tags", "x_LineItemId", "x_CostKind",
	}
	gib = domain.DecimalOf(1 << 30)
)

const day = 24 * time.Hour

// Fetch reads the allocations of each hour of the period and writes one metrics file and one billing file
// (section 5.9.7). req.From is fetched_to of the connection, or zero. A non-zero req.To ends the period earlier.
func (c *Connector) Fetch(ctx context.Context, conn connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	cl, err := c.client(conn, cfg)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	start := c.now().UTC()
	to := start.Truncate(day)
	if !req.To.IsZero() && req.To.Before(to) {
		to = req.To.UTC().Truncate(day)
	}
	from, note := daily.Period(req.From.UTC(), to)
	run := daily.Run{
		Connector: ID, Start: start, Dir: req.Dir,
		Kinds: []domain.ImportKind{domain.KindMetrics, domain.KindBilling}, Headers: [][]string{metricsHeader, billingHeader},
		MaxRows: c.maxRows, DayFix: dayLimitFix,
		ReadDay: func(ctx context.Context, from, to time.Time, budget int) (daily.Rows, error) {
			return readDay(ctx, cl, cfg, from, to, budget)
		},
		Ping: func(ctx context.Context) error {
			_, err := allocations(ctx, cl, url.Values{"window": {"1d"}, "aggregate": {"cluster"}, "step": {"1d"}})
			return err
		},
	}
	res, err := run.Read(ctx, from.Truncate(day), to)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if note != "" {
		res.Notes = append([]string{note}, res.Notes...)
	}
	return res, nil
}

// readDay reads the 24 hours of one day, and then makes the rows of the day.
func readDay(ctx context.Context, cl *httpclient.Client, cfg Config, from, to time.Time, budget int) (daily.Rows, error) {
	var metrics [][]string
	costs := map[string]*dayCost{}
	for hour := from; hour.Before(to); hour = hour.Add(time.Hour) {
		all, err := allocations(ctx, cl, url.Values{
			"window":      {hour.Format(time.RFC3339) + "," + hour.Add(time.Hour).Format(time.RFC3339)},
			"aggregate":   {"cluster,namespace,controllerKind,controller"},
			"step":        {"1h"},
			"includeIdle": {"false"},
		})
		if err != nil {
			return nil, err
		}
		if len(all) > maxWorkloads {
			return nil, domain.Errorf(domain.KindUpstream, "The tool supports at most 10,000 workloads in one cluster. Report this problem if you need more.",
				"OpenCost gives more than 10,000 workloads in one hour.")
		}
		for _, a := range all {
			rows, err := metricRows(a, hour)
			if err != nil {
				return nil, err
			}
			metrics = append(metrics, rows...)
			if err := add(costs, a, cfg.LabelKeys); err != nil {
				return nil, err
			}
		}
		if len(metrics) > budget {
			return nil, daily.ErrRowLimit
		}
	}
	return daily.Rows{domain.KindMetrics: metrics, domain.KindBilling: billingRows(costs, from, cfg.Currency)}, nil
}

// metricRows are the four rows of one workload and one hour. Pods with no controller and volumes with no pod
// get no rows. A null value gives no row, because it is not a measured 0.
func metricRows(a *allocation, hour time.Time) ([][]string, error) {
	if a.notWorkload() {
		return nil, nil
	}
	fields := []struct {
		metric, unit string
		value        json.Number
	}{
		{domain.MetricK8sCPURequest, domain.UnitCores, a.CPUCoreRequestAverage},
		{domain.MetricK8sCPUUsage, domain.UnitCores, a.CPUCoreUsageAverage},
		{domain.MetricK8sMemRequest, domain.UnitBytes, a.RAMByteRequestAverage},
		{domain.MetricK8sMemUsage, domain.UnitBytes, a.RAMByteUsageAverage},
	}
	rows := make([][]string, 0, len(fields))
	for _, f := range fields {
		if f.value == "" {
			continue
		}
		v, err := number(f.value)
		if err != nil {
			return nil, err
		}
		rows = append(rows, []string{a.workload(), hour.Format(time.RFC3339), f.metric, plain(v), f.unit, ""})
	}
	return rows, nil
}

// part is one cost part of the billing file.
type part struct {
	sku, unit string
	cost      func(a *allocation) []json.Number // the cost and its adjustment
	quantity  func(a *allocation) json.Number   // nil for a part with no quantity
	perGiB    bool                              // the quantity is in byte-hours, and the file has GiB-hours
}

var parts = []part{
	{"cpu", "core-hours", func(a *allocation) []json.Number { return []json.Number{a.CPUCost, a.CPUCostAdjustment} },
		func(a *allocation) json.Number { return a.CPUCoreHours }, false},
	{"memory", "GiB-hours", func(a *allocation) []json.Number { return []json.Number{a.RAMCost, a.RAMCostAdjustment} },
		func(a *allocation) json.Number { return a.RAMByteHours }, true},
	{"gpu", "GPU-hours", func(a *allocation) []json.Number { return []json.Number{a.GPUCost, a.GPUCostAdjustment} },
		func(a *allocation) json.Number { return a.GPUHours }, false},
	{"storage", "GiB-hours", func(a *allocation) []json.Number { return []json.Number{a.PVCost, a.PVCostAdjustment} },
		func(a *allocation) json.Number { return a.PVByteHours }, true},
	{"network", "", func(a *allocation) []json.Number { return []json.Number{a.NetworkCost, a.NetworkCostAdjustment} }, nil, false},
	{"load_balancer", "", func(a *allocation) []json.Number {
		return []json.Number{a.LoadBalancerCost, a.LoadBalancerCostAdjustment}
	}, nil, false},
}

// dayCost is the sum of the hourly allocations of one workload on one day.
type dayCost struct {
	cluster, namespace, controller string
	cost, quantity                 []domain.Decimal // one for each part
	tags                           map[string]string
}

func add(costs map[string]*dayCost, a *allocation, labelKeys []string) error {
	id := a.workload()
	dc, ok := costs[id]
	if !ok {
		dc = &dayCost{
			cluster: a.Properties.Cluster, namespace: a.namespace(), controller: a.controller(),
			cost: make([]domain.Decimal, len(parts)), quantity: make([]domain.Decimal, len(parts)),
		}
		costs[id] = dc
	}
	for i, p := range parts {
		for _, n := range p.cost(a) {
			v, err := number(n)
			if err != nil {
				return err
			}
			dc.cost[i] = dc.cost[i].Add(v)
		}
		if p.quantity != nil {
			v, err := number(p.quantity(a))
			if err != nil {
				return err
			}
			dc.quantity[i] = dc.quantity[i].Add(v)
		}
	}
	// The labels of the latest hour win, so that the tags of a day do not depend on the order of the keys.
	if tags := allowedTags(a.Properties.Labels, labelKeys); len(tags) > 0 {
		dc.tags = tags
	}
	return nil
}

func allowedTags(labels map[string]string, keys []string) map[string]string {
	out := map[string]string{}
	for k, v := range labels {
		if slices.Contains(keys, k) {
			out[k] = v
		}
	}
	return out
}

// billingRows are the rows of one day: one row for each workload and each cost part with a sum that is not 0.
func billingRows(costs map[string]*dayCost, dayStart time.Time, currency string) [][]string {
	ids := make([]string, 0, len(costs))
	for id := range costs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	date, next := dayStart.Format(time.DateOnly), dayStart.Add(day).Format(time.DateOnly)
	var rows [][]string
	for _, id := range ids {
		dc := costs[id]
		tags := ""
		if len(dc.tags) > 0 {
			b, _ := json.Marshal(dc.tags) // A map of strings always encodes.
			tags = string(b)
		}
		for i, p := range parts {
			if dc.cost[i].IsZero() {
				continue
			}
			quantity, unit := "", ""
			if p.quantity != nil {
				q := dc.quantity[i]
				if p.perGiB {
					q = q.Quo(gib)
				}
				quantity, unit = plain(q), p.unit
			}
			cost := plain(dc.cost[i])
			rows = append(rows, []string{
				date, next, cost, cost, currency,
				"Kubernetes", dc.cluster, dc.namespace, "Kubernetes", "Compute",
				id, dc.controller, p.sku, quantity, unit,
				"usage", "usage_based", tags, fmt.Sprintf("%s|%s|%s", id, p.sku, date), "allocated",
			})
		}
	}
	return rows
}
