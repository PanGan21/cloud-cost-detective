package analytics

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// linkedAliases selects the aliases of one source that have a link to a billing resource (section 5.1.10).
const linkedAliases = `SELECT alias, billing_resource_id FROM resource_identity
	WHERE alias_source = ? AND billing_resource_id IS NOT NULL AND match_method NOT IN ('none', 'none_manual')`

// MetricResource is a billing resource with links to aliases that have metric samples.
type MetricResource struct {
	ResourceID string
	// Metrics are the metric names of the samples of all its aliases, sorted.
	Metrics []string
}

// MetricResources returns the billing resources whose linked aliases have
// samples, sorted by resource ID. Rules use the samples of all aliases of a
// resource as one set.
func (e *Engine) MetricResources(ctx context.Context) ([]MetricResource, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT l.billing_resource_id, list(DISTINCT m.metric_name ORDER BY m.metric_name)
		FROM (`+linkedAliases+`) l JOIN (SELECT DISTINCT alias, metric_name FROM metric_sample) m ON m.alias = l.alias
		GROUP BY 1 ORDER BY 1`, "metrics")
	if err != nil {
		return nil, fmt.Errorf("read the resources with metrics: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []MetricResource
	for rows.Next() {
		var r MetricResource
		var names []any
		if err := rows.Scan(&r.ResourceID, &names); err != nil {
			return nil, fmt.Errorf("read the resources with metrics: %w", err)
		}
		for _, n := range names {
			r.Metrics = append(r.Metrics, fmt.Sprint(n))
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UnlinkedMetricAliases returns the number of aliases with samples of one of
// the metrics that have no link to a billing resource. A rule note gives it.
func (e *Engine) UnlinkedMetricAliases(ctx context.Context, metrics []string) (int, error) {
	var n int
	err := e.db.QueryRowContext(ctx, `SELECT count(DISTINCT alias) FROM metric_sample WHERE list_contains(`+anyList(metrics)+`, metric_name)
		AND alias NOT IN (SELECT alias FROM (`+linkedAliases+`))`, "metrics").Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count the aliases with no link: %w", err)
	}
	return n, nil
}

// UnlinkedInventoryAliases returns the number of aliases with inventory records and no link to a billing resource.
func (e *Engine) UnlinkedInventoryAliases(ctx context.Context) (int, error) {
	var n int
	err := e.db.QueryRowContext(ctx, `SELECT count(DISTINCT alias) FROM inventory_record
		WHERE alias NOT IN (SELECT alias FROM (`+linkedAliases+`))`, "inventory").Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count the aliases with no link: %w", err)
	}
	return n, nil
}

func anyList(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = sqlString(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// MetricNeeds reports which metric names have samples, which have samples
// of a linked alias, and whether inventory records exist (section 5.4.3, data needs).
type MetricNeeds struct {
	Metrics       []string
	LinkedMetrics []string
	Inventory     bool
	// LinkedInventory is true when an alias of an inventory record has a link.
	LinkedInventory bool
	// ResourceIDs is true when some usage cost has a resource ID.
	ResourceIDs bool
	// Allocated is true when some cost records have the cost kind allocated.
	Allocated bool
}

// Needs returns the metric and inventory data of the workspace.
func (e *Engine) Needs(ctx context.Context) (MetricNeeds, error) {
	var n MetricNeeds
	var err error
	if n.Metrics, err = e.strings(ctx, "SELECT DISTINCT metric_name FROM metric_sample ORDER BY 1"); err != nil {
		return n, err
	}
	if n.LinkedMetrics, err = e.strings(ctx, `SELECT DISTINCT metric_name FROM metric_sample
		WHERE alias IN (SELECT alias FROM (`+linkedAliases+`)) ORDER BY 1`, "metrics"); err != nil {
		return n, err
	}
	err = e.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM inventory_record),
		EXISTS (SELECT 1 FROM inventory_record WHERE alias IN (SELECT alias FROM (`+linkedAliases+`))),
		EXISTS (SELECT 1 FROM daily_cost WHERE resource_id IS NOT NULL AND charge_category = 'usage'),
		EXISTS (SELECT 1 FROM daily_cost WHERE cost_kind = 'allocated')`, "inventory").
		Scan(&n.Inventory, &n.LinkedInventory, &n.ResourceIDs, &n.Allocated)
	if err != nil {
		return n, fmt.Errorf("read the metrics and inventory data: %w", err)
	}
	return n, nil
}

func (e *Engine) strings(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := e.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("read the metrics and inventory data: %w", err)
	}
	return scanStrings(rows)
}

// ResourceLocation returns the time zone of the days of the samples of a
// billing resource: the source time zone of its active cost records, or UTC
// when they use more than one (section 5.1.8).
func (e *Engine) ResourceLocation(ctx context.Context, resourceID string) (*time.Location, error) {
	zones, err := e.strings(ctx, `SELECT DISTINCT source_time_zone FROM cost_record
		WHERE superseded_by_import IS NULL AND resource_id = ? ORDER BY 1`, resourceID)
	if err != nil {
		return nil, err
	}
	if len(zones) != 1 {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(zones[0])
	if err != nil {
		return nil, fmt.Errorf("read the time zone %q of resource %s: %w", zones[0], resourceID, err)
	}
	return loc, nil
}

// instants returns the UTC start and end of the days of p in the time zone.
func instants(p domain.Period, loc *time.Location) (time.Time, time.Time) {
	return p.From.Midnight(loc).UTC(), p.To.AddDays(1).Midnight(loc).UTC()
}

// resourceSamples selects the time and the value of the used samples of one metric of a resource in [from, to).
func resourceSamples(resource, metric string, from, to time.Time) (string, []any) {
	src, args := usedSamples(resource, metric, from, to)
	return `SELECT ts, "value" ` + src, args
}

// MetricHour is the samples of one metric of one resource in one whole UTC hour.
type MetricHour struct {
	Start time.Time
	// Day and HourOfDay are the day and the hour of Start in the time zone of the resource.
	Day       domain.Date
	HourOfDay int
	Sum       domain.Decimal
	Count     int
}

// Average returns the average of the samples of the hour.
func (h MetricHour) Average() domain.Decimal { return h.Sum.Quo(domain.DecimalOf(int64(h.Count))) }

// errNotFinite is the error of a metric value or a sum that is not a finite number.
var errNotFinite = errors.New("a metric value is not a finite number: check the values of the metrics file")

// FloatDecimal changes a metric value into an exact decimal. Metrics are DOUBLE in storage, and
// each calculation with them uses decimals. A value that is not a finite number is an error.
func FloatDecimal(v float64) (domain.Decimal, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return domain.Decimal{}, errNotFinite
	}
	return domain.ParseDecimal(strconv.FormatFloat(v, 'f', -1, 64))
}

// MetricHours returns the hours with samples of one metric of a resource in the days of the period, oldest first.
func (e *Engine) MetricHours(ctx context.Context, resourceID, metric string, p domain.Period) ([]MetricHour, error) {
	loc, err := e.ResourceLocation(ctx, resourceID)
	if err != nil {
		return nil, err
	}
	from, to := instants(p, loc)
	samples, args := resourceSamples(resourceID, metric, from, to)
	rows, err := e.db.QueryContext(ctx, `SELECT date_trunc('hour', ts) AS h, sum("value"), count(*) FROM (`+samples+`)
		GROUP BY h ORDER BY h`, args...)
	if err != nil {
		return nil, fmt.Errorf("read the hours of %s of %s: %w", metric, resourceID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []MetricHour
	for rows.Next() {
		var h MetricHour
		var sum float64
		if err := rows.Scan(&h.Start, &sum, &h.Count); err != nil {
			return nil, fmt.Errorf("read the hours of %s of %s: %w", metric, resourceID, err)
		}
		if h.Sum, err = FloatDecimal(sum); err != nil {
			return nil, fmt.Errorf("read the hours of %s of %s: %w", metric, resourceID, err)
		}
		h.Start = h.Start.UTC()
		local := h.Start.In(loc)
		h.Day, h.HourOfDay = domain.NewDate(local.Year(), local.Month(), local.Day()), local.Hour()
		out = append(out, h)
	}
	return out, rows.Err()
}

// MetricDay is the samples of one metric of one resource on one day.
type MetricDay struct {
	Day   domain.Date
	Sum   domain.Decimal
	Count int
}

// MetricDays adds the hours of MetricHours into the days of the resource.
func MetricDays(hours []MetricHour) []MetricDay {
	var out []MetricDay
	for _, h := range hours {
		if n := len(out); n > 0 && out[n-1].Day == h.Day {
			out[n-1].Sum = out[n-1].Sum.Add(h.Sum)
			out[n-1].Count += h.Count
			continue
		}
		out = append(out, MetricDay{Day: h.Day, Sum: h.Sum, Count: h.Count})
	}
	return out
}

// LatestSample returns the newest sample of one metric of a resource up to the end of the day, in the time zone of the resource.
func (e *Engine) LatestSample(ctx context.Context, resourceID, metric string, day domain.Date) (domain.Decimal, bool, error) {
	loc, err := e.ResourceLocation(ctx, resourceID)
	if err != nil {
		return domain.Decimal{}, false, err
	}
	_, to := instants(domain.Period{From: day, To: day}, loc)
	var v sql.NullFloat64
	src, args := usedSamples(resourceID, metric, time.Time{}, to)
	err = e.db.QueryRowContext(ctx, `SELECT arg_max("value", ts) `+src, args...).Scan(&v)
	if err != nil || !v.Valid {
		return domain.Decimal{}, false, err
	}
	d, err := FloatDecimal(v.Float64)
	if err != nil {
		return domain.Decimal{}, false, fmt.Errorf("read the newest %s of %s: %w", metric, resourceID, err)
	}
	return d, true, nil
}

// SampleConnectors returns the connectors of the imports of the used samples of one metric of a resource in the days
// of the period, sorted. A file of the user has no connector. Confidence point 5 of section 5.4.3 reads it.
func (e *Engine) SampleConnectors(ctx context.Context, resourceID, metric string, p domain.Period) ([]string, error) {
	_, from, to, err := e.resourceRange(ctx, resourceID, p)
	if err != nil {
		return nil, err
	}
	src, args := usedSamples(resourceID, metric, from, to)
	return e.strings(ctx, `SELECT DISTINCT i.connector FROM (SELECT import_id `+src+`) x JOIN import i ON i.id = x.import_id
		WHERE i.connector IS NOT NULL ORDER BY 1`, args...)
}

// InventoryResources returns the billing resources with links to aliases that have inventory records, sorted.
func (e *Engine) InventoryResources(ctx context.Context) ([]string, error) {
	return e.strings(ctx, `SELECT DISTINCT billing_resource_id FROM (`+linkedAliases+`)
		WHERE alias IN (SELECT alias FROM inventory_record) ORDER BY 1`, "inventory")
}

// ResourceTags returns the distinct tags of the records of the scope in the period, sorted by key and value. The key
// and the value stay apart, so that no text of a tag can become another tag.
func (e *Engine) ResourceTags(ctx context.Context, scope domain.Scope, p domain.Period) ([]domain.Tag, error) {
	if err := validateScope(scope); err != nil {
		return nil, err
	}
	src := partsSource(domain.TagValuesAsCharged)
	var w where
	w.scope(src, scope)
	w.period(p)
	rows, err := e.db.QueryContext(ctx, `SELECT DISTINCT e.key, COALESCE(e.value, '') FROM (SELECT unnest(map_entries(tags)) AS e FROM `+
		src.from+w.sql()+`) ORDER BY 1, 2`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("read the tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Tag
	for rows.Next() {
		var t domain.Tag
		if err := rows.Scan(&t.Key, &t.Value); err != nil {
			return nil, fmt.Errorf("read the tags: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RegionOf returns the regions of the active records of a resource in an account, sorted.
func (e *Engine) RegionOf(ctx context.Context, provider, account, resourceID string) ([]string, error) {
	regions, err := e.strings(ctx, `SELECT DISTINCT region_id FROM daily_cost WHERE provider = ? AND billing_account_id = ?
		AND resource_id = ? AND region_id IS NOT NULL ORDER BY 1`, provider, account, resourceID)
	if err != nil {
		return nil, err
	}
	return slices.Compact(regions), nil
}

// RateQuery selects the usage rows of one SKU for a price for each unit.
type RateQuery struct {
	Provider, Account, Region string
	Currency                  domain.Currency
	SKU, Unit                 string
	Period                    domain.Period
}

// SKURate returns the effective cost ÷ the consumed quantity of the usage rows
// of a SKU with the account, region, currency, and consumed unit, with the actual and the estimated cost. It reports
// false when the rows have no quantity.
func (e *Engine) SKURate(ctx context.Context, q RateQuery) (domain.Decimal, bool, error) {
	var cost, quantity sql.NullString
	err := e.db.QueryRowContext(ctx, `SELECT CAST(sum(effective_cost) AS VARCHAR), CAST(sum(consumed_quantity) AS VARCHAR)
		FROM daily_cost WHERE provider = ? AND billing_account_id = ? AND COALESCE(region_id, '') = ? AND currency = ? AND sku_id = ?
		AND consumed_unit = ? AND charge_category = 'usage' AND cost_kind IN ('actual', 'estimated') AND charge_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)`,
		q.Provider, q.Account, q.Region, string(q.Currency), q.SKU, q.Unit, q.Period.From.String(), q.Period.To.String()).Scan(&cost, &quantity)
	if err != nil {
		return domain.Decimal{}, false, fmt.Errorf("read the price of %s: %w", q.SKU, err)
	}
	if !cost.Valid || !quantity.Valid {
		return domain.Decimal{}, false, nil
	}
	c, err1 := domain.ParseDecimal(cost.String)
	n, err2 := domain.ParseDecimal(quantity.String)
	if err := errors.Join(err1, err2); err != nil {
		return domain.Decimal{}, false, fmt.Errorf("read the price of %s: %w", q.SKU, err)
	}
	if n.Sign() <= 0 {
		return domain.Decimal{}, false, nil
	}
	return c.Quo(n), true, nil
}

// ResourceUsage is the usage cost of a resource in one account and currency in a period.
type ResourceUsage struct {
	Cost domain.Decimal
	// Quantity is nil when the rows do not have a consumed quantity in exactly one unit.
	Quantity *domain.Decimal
	Unit     string
	SKUs     []string
}

// AllocatedSKUs are the SKUs of the allocated cost that optimize.k8s_requests uses (section 5.4.3, rule 2).
var AllocatedSKUs = []string{"cpu", "memory"}

// UsageOf returns the usage cost, the consumed quantity, and the SKUs of a resource in a period, with the cost of
// section 5.4.3, rule 2: the actual and the estimated cost, or with allocated only the allocated cost of AllocatedSKUs.
func (e *Engine) UsageOf(ctx context.Context, provider, account, resourceID string, currency domain.Currency, p domain.Period,
	allocated bool) (ResourceUsage, error) {
	u := ResourceUsage{Cost: domain.DecimalOf(0)}
	kinds := `cost_kind IN ('actual', 'estimated')`
	if allocated {
		kinds = `cost_kind = 'allocated' AND list_contains(` + anyList(AllocatedSKUs) + `, sku_id)`
	}
	rows, err := e.db.QueryContext(ctx, `SELECT COALESCE(consumed_unit, ''), CAST(sum(effective_cost) AS VARCHAR),
		CAST(sum(consumed_quantity) AS VARCHAR), list(DISTINCT sku_id ORDER BY sku_id) FILTER (WHERE sku_id IS NOT NULL)
		FROM daily_cost WHERE provider = ? AND billing_account_id = ? AND resource_id = ? AND currency = ?
		AND charge_category = 'usage' AND `+kinds+` AND charge_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE) GROUP BY 1 ORDER BY 1`,
		provider, account, resourceID, string(currency), p.From.String(), p.To.String())
	if err != nil {
		return u, fmt.Errorf("read the usage of %s: %w", resourceID, err)
	}
	defer func() { _ = rows.Close() }()
	units := 0
	for rows.Next() {
		var unit, cost string
		var quantity sql.NullString
		var skus []any
		if err := rows.Scan(&unit, &cost, &quantity, &skus); err != nil {
			return u, fmt.Errorf("read the usage of %s: %w", resourceID, err)
		}
		c, err := domain.ParseDecimal(cost)
		if err != nil {
			return u, fmt.Errorf("read the usage of %s: %w", resourceID, err)
		}
		u.Cost = u.Cost.Add(c)
		for _, s := range skus {
			u.SKUs = append(u.SKUs, fmt.Sprint(s))
		}
		if unit == "" || !quantity.Valid {
			continue
		}
		units++
		n, err := domain.ParseDecimal(quantity.String)
		if err != nil {
			return u, fmt.Errorf("read the usage of %s: %w", resourceID, err)
		}
		u.Quantity, u.Unit = &n, unit
	}
	if units != 1 {
		u.Quantity, u.Unit = nil, ""
	}
	slices.Sort(u.SKUs)
	u.SKUs = slices.Compact(u.SKUs)
	return u, rows.Err()
}

// DisplayNames returns the short name of each resource ID for the texts of
// the optimization rules: the resource name of the bill when it differs from
// the ID, else a linked alias that the ID ends with after "/" or ":", for
// example chat-prod for an ARN that ends with "endpoint/chat-prod". Both are
// identifiers that redaction replaces. Other IDs keep their ID. A name in
// shared (SharedNames) gets the ID after it, so that two resources with the
// same name have different texts.
func (e *Engine) DisplayNames(ctx context.Context, ids []string, shared map[string]bool) (map[string]string, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	names, err := e.resourceNames(ctx, args)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = id
		if n := names[id]; n != "" && n != id {
			out[id] = n
			// The whole ID stays, because redaction replaces whole identifiers only.
			if shared[n] {
				out[id] = n + " (" + id + ")"
			}
			continue
		}
		aliases, err := e.strings(ctx, `SELECT DISTINCT alias FROM resource_identity WHERE billing_resource_id = ?
			AND match_method NOT IN ('none', 'none_manual') ORDER BY length(alias), alias`, id)
		if err != nil {
			return nil, err
		}
		for _, a := range aliases {
			if a != id && (strings.HasSuffix(id, "/"+a) || strings.HasSuffix(id, ":"+a)) {
				out[id] = a
				break
			}
		}
	}
	return out, nil
}

// SharedNames returns the resource names of the bill that more than one resource ID has.
// An analysis run reads them one time for all rules.
func (e *Engine) SharedNames(ctx context.Context) (map[string]bool, error) {
	names, err := e.strings(ctx, `SELECT resource_name FROM cost_record WHERE superseded_by_import IS NULL
		AND resource_name IS NOT NULL AND resource_id IS NOT NULL GROUP BY resource_name HAVING count(DISTINCT resource_id) > 1`)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out, nil
}

// SKUsLike returns the SKUs of the usage rows of a provider with the consumed unit, in the services of a
// resource, sorted. It omits the SKUs of the resource itself, because they are its current type.
// The assumption "Smaller type" of optimize.oversized suggests them. The SKUs of allocated cost are no types of the bill.
func (e *Engine) SKUsLike(ctx context.Context, provider, resourceID, unit string) ([]string, error) {
	return e.strings(ctx, `SELECT DISTINCT sku_id FROM daily_cost WHERE provider = ? AND consumed_unit = ? AND sku_id IS NOT NULL
		AND charge_category = 'usage' AND cost_kind IN ('actual', 'estimated') AND service_name IN (SELECT service_name FROM daily_cost WHERE resource_id = ?)
		AND sku_id NOT IN (SELECT sku_id FROM daily_cost WHERE resource_id = ? AND sku_id IS NOT NULL) ORDER BY 1`,
		provider, unit, resourceID, resourceID)
}
