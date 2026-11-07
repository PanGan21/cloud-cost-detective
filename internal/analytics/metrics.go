package analytics

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// MetricSummaryRequest selects the samples of one metric of one billing resource.
type MetricSummaryRequest struct {
	Resource string        `json:"resource" minLength:"1" doc:"The billing resource ID."`
	Metric   string        `json:"metric" minLength:"1" doc:"The metric name, for example cpu_utilization_pct."`
	Period   domain.Period `json:"period" doc:"The days in the time zone of the billing records of the resource (section 5.1.8)."`
}

// MetricSummary describes the samples of one metric of one billing resource in a period (section 5.3.2).
type MetricSummary struct {
	QueryRef domain.QueryRef `json:"query_ref"`
	Unit     string          `json:"unit" doc:"The unit of the metric, for example percent or bytes."`
	Samples  int64           `json:"samples" minimum:"0"`
	// The statistics are absent when the period has no samples.
	Average          *float64   `json:"average,omitempty"`
	P50              *float64   `json:"p50,omitempty" doc:"The nearest-rank median of all samples."`
	P95              *float64   `json:"p95,omitempty" doc:"The nearest-rank 95th percentile of all samples."`
	Max              *float64   `json:"max,omitempty"`
	HoursWithSamples int64      `json:"hours_with_samples" minimum:"0" doc:"The whole UTC hours of the period with samples."`
	Hours            int64      `json:"hours" minimum:"0" doc:"The whole UTC hours of the period."`
	CoveragePct      float64    `json:"coverage_pct" minimum:"0" maximum:"100" doc:"The percent of the whole hours of the period with samples."`
	DaysWithSamples  int64      `json:"days_with_samples" minimum:"0"`
	FirstSample      *time.Time `json:"first_sample,omitempty"`
	LastSample       *time.Time `json:"last_sample,omitempty"`
	Aliases          []string   `json:"aliases" doc:"The aliases whose samples the summary uses, sorted."`
}

// resourceRange returns the UTC start and end of the days of a period in the time zone of a billing resource.
func (e *Engine) resourceRange(ctx context.Context, resource string, p domain.Period) (*time.Location, time.Time, time.Time, error) {
	if _, err := domain.NewPeriod(p.From, p.To); err != nil {
		return nil, time.Time{}, time.Time{}, domain.Errorf(domain.KindInvalid, "Send a period with from on or before to.", "%v.", err)
	}
	loc, err := e.ResourceLocation(ctx, resource)
	if err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	from, to := instants(p, loc)
	return loc, from, to, nil
}

// MetricSummary summarizes the samples of all aliases and labels of one metric
// of a billing resource as one set (section 5.3.2).
func (e *Engine) MetricSummary(ctx context.Context, req MetricSummaryRequest) (MetricSummary, error) {
	loc, from, to, err := e.resourceRange(ctx, req.Resource, req.Period)
	if err != nil {
		return MetricSummary{}, err
	}
	firstHour, endHour := wholeHours(from, to)
	out := MetricSummary{Aliases: []string{}, Hours: int64(endHour.Sub(firstHour) / time.Hour)}
	if out.QueryRef, err = domain.NewQueryRef(domain.QueryMetricSummary, req); err != nil {
		return MetricSummary{}, err
	}
	var avg, p50, p95, mx sql.NullFloat64
	var first, last sql.NullTime
	var unit sql.NullString
	var aliases []any
	src, args := usedSamples(req.Resource, req.Metric, from, to)
	err = e.db.QueryRowContext(ctx, `SELECT count(*), avg("value"), quantile_disc("value", 0.5), quantile_disc("value", 0.95),
			max("value"), count(DISTINCT date_trunc('hour', ts)) FILTER (WHERE ts >= ? AND ts < ?), min(ts), max(ts), any_value(unit),
			COALESCE(list(DISTINCT alias ORDER BY alias), []) `+src,
		append([]any{firstHour, endHour}, args...)...).
		Scan(&out.Samples, &avg, &p50, &p95, &mx, &out.HoursWithSamples, &first, &last, &unit, &aliases)
	if err != nil {
		return MetricSummary{}, fmt.Errorf("summarize %s of %s: %w", req.Metric, req.Resource, err)
	}
	out.Unit = unit.String
	if m, ok := domain.MetricOf(req.Metric); ok {
		out.Unit = m.Unit
	}
	for _, a := range aliases {
		out.Aliases = append(out.Aliases, fmt.Sprint(a))
	}
	if out.Samples == 0 {
		return out, nil
	}
	out.Average, out.P50, out.P95, out.Max = &avg.Float64, &p50.Float64, &p95.Float64, &mx.Float64
	f, l := first.Time.UTC(), last.Time.UTC()
	out.FirstSample, out.LastSample = &f, &l
	if out.Hours > 0 {
		out.CoveragePct = float64(out.HoursWithSamples) * 100 / float64(out.Hours)
	}
	days, err := e.sampleDays(ctx, req.Resource, req.Metric, from, to, loc)
	if err != nil {
		return MetricSummary{}, err
	}
	out.DaysWithSamples = days
	return out, nil
}

// wholeHours returns the first and the end of the whole UTC hours inside [from, to).
// A day in a time zone with a half-hour offset starts and ends inside a UTC hour,
// and these two parts of an hour do not count.
func wholeHours(from, to time.Time) (time.Time, time.Time) {
	first := from.Truncate(time.Hour)
	if first.Before(from) {
		first = first.Add(time.Hour)
	}
	end := to.Truncate(time.Hour)
	if end.Before(first) {
		end = first
	}
	return first, end
}

// sampleDays counts the days with samples in the time zone of the resource.
func (e *Engine) sampleDays(ctx context.Context, resource, metric string, from, to time.Time, loc *time.Location) (int64, error) {
	var n int64
	src, args := usedSamples(resource, metric, from, to)
	err := e.db.QueryRowContext(ctx, `SELECT count(DISTINCT CAST(timezone(?, timezone('UTC', ts)) AS DATE)) `+src,
		append([]any{loc.String()}, args...)...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count the days with samples of %s of %s: %w", metric, resource, err)
	}
	return n, nil
}

// MetricSamplesRequest selects the samples that make a metric number.
type MetricSamplesRequest struct {
	Resource string        `json:"resource" minLength:"1" doc:"The billing resource ID."`
	Metric   string        `json:"metric" minLength:"1" doc:"The metric name, for example cpu_utilization_pct."`
	Period   domain.Period `json:"period" doc:"The days in the time zone of the billing records of the resource (section 5.1.8)."`
	Limit    int           `json:"limit,omitempty" default:"100" minimum:"1" maximum:"1000" doc:"The number of samples."`
}

// MetricSample is one sample with its source.
type MetricSample struct {
	Time       time.Time         `json:"ts"`
	Alias      string            `json:"alias" doc:"The name of the resource in the metrics file."`
	MetricName string            `json:"metric_name"`
	Value      float64           `json:"value"`
	Unit       string            `json:"unit"`
	Labels     map[string]string `json:"labels"`
	ImportID   string            `json:"import_id"`
	SourceFile string            `json:"source_file"`
	SourceRow  int64             `json:"source_row"`
}

// MetricSamplesResponse has the samples of one metric of one billing resource.
type MetricSamplesResponse struct {
	QueryRef   domain.QueryRef `json:"query_ref"`
	TotalCount int64           `json:"total_count" minimum:"0" doc:"The number of samples of the resource, the metric, and the period."`
	Samples    []MetricSample  `json:"samples" doc:"Sorted by time, newest first, then by alias. At most limit samples."`
}

// usedSamplesSQL selects the samples that the tool uses of the linked aliases of one billing resource: the
// samples of one origin for each metric name and UTC day (section 5.1.8, origins). The names of a Kubernetes pair
// count as one name, so the query reads the names of one group (domain.MetricGroup). An origin is the file imports
// (connection_id NULL) or one connection. The origin with the most samples on a day wins. A tie goes to the file
// imports, then to the connection that the user added first. A sample whose import is not in the workspace counts
// as a file of the user. The args are the start and the end of the UTC days, the alias source, and the resource.
const usedSamplesSQL = `WITH s AS (
		SELECT m.*, COALESCE(i.connection_id, '') AS origin, i.connection_id IS NOT NULL AS by_connection,
			i.connection_added_at AS added_at, CAST(m.ts AS DATE) AS utc_day
		FROM metric_sample m LEFT JOIN import i ON i.id = m.import_id
		WHERE list_contains(%s, m.metric_name) AND m.ts >= ? AND m.ts < ?
			AND m.alias IN (SELECT alias FROM (` + linkedAliases + `) WHERE billing_resource_id = ?)),
	o AS (SELECT utc_day, origin, bool_or(by_connection) AS by_connection, min(added_at) AS added_at, count(*) AS n
		FROM s GROUP BY utc_day, origin),
	w AS (SELECT utc_day, origin FROM o
		QUALIFY row_number() OVER (PARTITION BY utc_day ORDER BY n DESC, by_connection, added_at, origin) = 1)
	SELECT s.* FROM s JOIN w ON w.utc_day = s.utc_day AND w.origin = s.origin`

// usedSamples returns "FROM (<the used samples>) WHERE metric_name = ? AND ts >= ? AND ts < ?" for one metric of a
// billing resource in [from, to), with its args. The origin rule counts the samples of whole UTC days, so the inner
// query reads the UTC days that hold the range.
func usedSamples(resource, metric string, from, to time.Time) (string, []any) {
	return usedGroupSamples(domain.MetricGroup(metric)) + ` WHERE metric_name = ? AND ts >= ? AND ts < ?`,
		[]any{utcDayStart(from), utcDayEnd(to), "metrics", resource, metric, from, to}
}

// usedGroupSamples returns "FROM (<the used samples>) u" of the names of one metric group. Its args are the
// start and the end of the UTC days, "metrics", and the resource.
func usedGroupSamples(group []string) string {
	return `FROM (` + fmt.Sprintf(usedSamplesSQL, anyList(group)) + `) u`
}

func utcDayStart(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }

// utcDayEnd returns the end of the UTC day of the instant before t.
func utcDayEnd(t time.Time) time.Time {
	return t.UTC().Add(-time.Nanosecond).Truncate(24 * time.Hour).Add(24 * time.Hour)
}

// MetricSamples returns the samples of all aliases of a billing resource that make a metric number (section 5.3.2).
func (e *Engine) MetricSamples(ctx context.Context, req MetricSamplesRequest) (MetricSamplesResponse, error) {
	_, from, to, err := e.resourceRange(ctx, req.Resource, req.Period)
	if err != nil {
		return MetricSamplesResponse{}, err
	}
	if req.Limit <= 0 {
		req.Limit = defaultRecordsLimit
	}
	out := MetricSamplesResponse{Samples: []MetricSample{}}
	if out.QueryRef, err = domain.NewQueryRef(domain.QueryMetricSamples, req); err != nil {
		return MetricSamplesResponse{}, err
	}
	src, args := usedSamples(req.Resource, req.Metric, from, to)
	if err := e.db.QueryRowContext(ctx, "SELECT count(*) "+src, args...).Scan(&out.TotalCount); err != nil {
		return MetricSamplesResponse{}, fmt.Errorf("count the samples of %s: %w", req.Resource, err)
	}
	err = e.eachSample(ctx, src, args, " LIMIT "+strconv.Itoa(req.Limit), func(s MetricSample) error {
		out.Samples = append(out.Samples, s)
		return nil
	})
	return out, err
}

// eachSample calls fn for each sample of src (usedSamples), newest first. limit is empty or " LIMIT n".
func (e *Engine) eachSample(ctx context.Context, src string, args []any, limit string, fn func(MetricSample) error) error {
	rows, err := e.db.QueryContext(ctx, `SELECT ts, alias, metric_name, "value", unit, CAST(to_json(labels) AS VARCHAR), import_id,
		source_file, source_row `+src+` ORDER BY ts DESC, alias, source_row`+limit, args...)
	if err != nil {
		return fmt.Errorf("read the samples: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s MetricSample
		var labels string
		if err := rows.Scan(&s.Time, &s.Alias, &s.MetricName, &s.Value, &s.Unit, &labels, &s.ImportID, &s.SourceFile, &s.SourceRow); err != nil {
			return fmt.Errorf("read the samples: %w", err)
		}
		s.Time = s.Time.UTC()
		if err := json.Unmarshal([]byte(labels), &s.Labels); err != nil {
			return fmt.Errorf("read the samples: %w", err)
		}
		if err := fn(s); err != nil {
			return err
		}
	}
	return rows.Err()
}

// WriteMetricSamplesCSV writes all samples of MetricSamples as CSV, one row at a
// time. It escapes text from the source. The labels are key=value pairs, sorted.
func (e *Engine) WriteMetricSamplesCSV(ctx context.Context, req MetricSamplesRequest, out io.Writer) error {
	_, from, to, err := e.resourceRange(ctx, req.Resource, req.Period)
	if err != nil {
		return err
	}
	w := csv.NewWriter(out)
	if err := w.Write([]string{"ts", "alias", "metric_name", "value", "unit", "labels", "source_file", "source_row"}); err != nil {
		return err
	}
	src, args := usedSamples(req.Resource, req.Metric, from, to)
	err = e.eachSample(ctx, src, args, "", func(s MetricSample) error {
		return w.Write([]string{
			s.Time.Format(time.RFC3339), domain.SafeCSVText(s.Alias), domain.SafeCSVText(s.MetricName),
			strconv.FormatFloat(s.Value, 'f', -1, 64), domain.SafeCSVText(s.Unit), domain.SafeCSVText(labelText(s.Labels)),
			domain.SafeCSVText(s.SourceFile), strconv.FormatInt(s.SourceRow, 10),
		})
	})
	if err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}

func labelText(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := ""
	for i, k := range keys {
		if i > 0 {
			out += ";"
		}
		out += k + "=" + labels[k]
	}
	return out
}

// InventoryRecordsRequest selects the inventory records of one billing resource.
type InventoryRecordsRequest struct {
	Resource string `json:"resource" minLength:"1" doc:"The billing resource ID."`
}

// InventoryRecord is one inventory record with its source.
type InventoryRecord struct {
	Alias         string            `json:"alias" doc:"The name of the resource in the inventory file."`
	ResourceType  string            `json:"resource_type"`
	State         string            `json:"state,omitempty"`
	AttachedTo    string            `json:"attached_to,omitempty" doc:"Empty for a volume that is not attached."`
	SizeBytes     *float64          `json:"size_bytes,omitempty"`
	InstanceType  string            `json:"instance_type,omitempty"`
	RetentionDays *int64            `json:"retention_days,omitempty" doc:"Absent when it is not known. 0 means that the data never expires."`
	Labels        map[string]string `json:"labels"`
	ObservedAt    time.Time         `json:"observed_at"`
	ImportID      string            `json:"import_id"`
	SourceFile    string            `json:"source_file"`
	SourceRow     int64             `json:"source_row"`
}

// InventoryRecordsResponse has the inventory records of a billing resource.
type InventoryRecordsResponse struct {
	QueryRef domain.QueryRef   `json:"query_ref"`
	Records  []InventoryRecord `json:"records" doc:"The newest first."`
}

// InventoryRecords returns the inventory records of all aliases of a billing resource, the newest first (section 5.3.2).
func (e *Engine) InventoryRecords(ctx context.Context, req InventoryRecordsRequest) (InventoryRecordsResponse, error) {
	out := InventoryRecordsResponse{Records: []InventoryRecord{}}
	var err error
	if out.QueryRef, err = domain.NewQueryRef(domain.QueryInventoryRecords, req); err != nil {
		return InventoryRecordsResponse{}, err
	}
	rows, err := e.db.QueryContext(ctx, `SELECT alias, resource_type, COALESCE(state, ''), COALESCE(attached_to, ''), size_bytes,
		COALESCE(instance_type, ''), retention_days, CAST(to_json(labels) AS VARCHAR), observed_at, import_id, source_file, source_row
		FROM inventory_record
		WHERE alias IN (SELECT alias FROM (`+linkedAliases+`) WHERE billing_resource_id = ?)
		ORDER BY observed_at DESC, alias, source_row`, "inventory", req.Resource)
	if err != nil {
		return InventoryRecordsResponse{}, fmt.Errorf("read the inventory of %s: %w", req.Resource, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var r InventoryRecord
		var size sql.NullFloat64
		var retention sql.NullInt64
		var labels string
		if err := rows.Scan(&r.Alias, &r.ResourceType, &r.State, &r.AttachedTo, &size, &r.InstanceType, &retention, &labels,
			&r.ObservedAt, &r.ImportID, &r.SourceFile, &r.SourceRow); err != nil {
			return InventoryRecordsResponse{}, fmt.Errorf("read the inventory of %s: %w", req.Resource, err)
		}
		if size.Valid {
			r.SizeBytes = &size.Float64
		}
		if retention.Valid {
			r.RetentionDays = &retention.Int64
		}
		r.ObservedAt = r.ObservedAt.UTC()
		if err := json.Unmarshal([]byte(labels), &r.Labels); err != nil {
			return InventoryRecordsResponse{}, fmt.Errorf("read the inventory of %s: %w", req.Resource, err)
		}
		out.Records = append(out.Records, r)
	}
	return out, rows.Err()
}

// MetricsCoverage describes the metrics and the inventory of the workspace (section 5.3.2, coverage).
type MetricsCoverage struct {
	LinkedResources   int64      `json:"linked_resources" minimum:"0" doc:"The billing resources with links to aliases that have samples."`
	FirstSample       *time.Time `json:"first_sample,omitempty" doc:"The oldest sample time that is not after today in UTC."`
	LastSample        *time.Time `json:"last_sample,omitempty" doc:"The newest sample time that is not after today in UTC. An import warns about a later time, so it does not count."`
	NewestObservation *time.Time `json:"newest_observation,omitempty" doc:"The newest observed_at of the inventory records that is not after today in UTC. An import warns about a later date, so it does not count."`
	Metrics           AliasCount `json:"metrics" doc:"The aliases of the metric samples."`
	Inventory         AliasCount `json:"inventory" doc:"The aliases of the inventory records."`
}

// AliasCount counts the aliases of one source with and without a link to a billing resource.
type AliasCount struct {
	Linked   int64 `json:"linked" minimum:"0"`
	Unlinked int64 `json:"unlinked" minimum:"0"`
}

// tomorrowUTC is the start of the next UTC day. A sample or an observation from that time on is in the future.
func tomorrowUTC() time.Time {
	return time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
}

// coverageMetrics adds the metrics and the inventory to the coverage.
func (e *Engine) coverageMetrics(ctx context.Context, c *Coverage) error {
	m := &c.Metrics
	var first, last, newest sql.NullTime
	err := e.db.QueryRowContext(ctx, `WITH a AS (
			SELECT 'metrics' AS src, alias FROM (SELECT DISTINCT alias FROM metric_sample)
			UNION ALL SELECT 'inventory', alias FROM (SELECT DISTINCT alias FROM inventory_record)),
		l AS (SELECT a.src, a.alias, i.billing_resource_id FROM a LEFT JOIN resource_identity i
			ON i.alias_source = a.src AND i.alias = a.alias)
		SELECT count(DISTINCT billing_resource_id) FILTER (WHERE src = 'metrics'),
			count(*) FILTER (WHERE src = 'metrics' AND billing_resource_id IS NOT NULL),
			count(*) FILTER (WHERE src = 'metrics' AND billing_resource_id IS NULL),
			count(*) FILTER (WHERE src = 'inventory' AND billing_resource_id IS NOT NULL),
			count(*) FILTER (WHERE src = 'inventory' AND billing_resource_id IS NULL),
			(SELECT min(ts) FROM metric_sample WHERE ts < $1), (SELECT max(ts) FROM metric_sample WHERE ts < $1),
			(SELECT max(observed_at) FROM inventory_record WHERE observed_at < $1)
		FROM l`, tomorrowUTC()).Scan(&m.LinkedResources, &m.Metrics.Linked, &m.Metrics.Unlinked, &m.Inventory.Linked, &m.Inventory.Unlinked,
		&first, &last, &newest)
	if err != nil {
		return fmt.Errorf("read the metrics coverage: %w", err)
	}
	for _, t := range []struct {
		src sql.NullTime
		dst **time.Time
	}{{first, &m.FirstSample}, {last, &m.LastSample}, {newest, &m.NewestObservation}} {
		if t.src.Valid {
			v := t.src.Time.UTC()
			*t.dst = &v
		}
	}
	return nil
}
