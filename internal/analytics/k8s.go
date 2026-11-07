package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// RequestShares describes the pairs of a request metric and a usage metric of one workload in a period, for
// optimize.k8s_requests (section 5.4.3). A pair is a request sample and a usage sample with the same alias, origin,
// and time. Its share is usage ÷ request. A request of 0 gives no pair.
type RequestShares struct {
	// Requests is the number of request samples, and PositiveRequests the number of request samples above 0.
	Requests, PositiveRequests int64
	Pairs                      int64
	// P95 and Max are the nearest-rank 95th percentile and the maximum of the shares, as fractions. Nil with no pairs.
	P95, Max *float64
	// DaysWithPairs counts the days with pairs in the time zone of the resource. HoursWithPairs counts the whole
	// UTC hours of the period with pairs, and Hours the whole UTC hours of the period.
	DaysWithPairs, HoursWithPairs, Hours int64
	// UsageStep is the largest usual step of the usage series, in seconds: the median time between two samples of
	// a series. Nil when no series has 2 samples.
	UsageStep *float64
}

// RequestShares returns the pairs of the request and the usage metric of a Kubernetes pair of a billing resource,
// for example k8s_cpu_request_cores and k8s_cpu_usage_cores. It reads the samples through the origin rule, so both
// samples of a pair come from one origin.
func (e *Engine) RequestShares(ctx context.Context, resource, request, usage string, p domain.Period) (RequestShares, error) {
	loc, from, to, err := e.resourceRange(ctx, resource, p)
	if err != nil {
		return RequestShares{}, err
	}
	firstHour, endHour := wholeHours(from, to)
	out := RequestShares{Hours: int64(endHour.Sub(firstHour) / time.Hour)}
	var p95, mx, step sql.NullFloat64
	args := []any{utcDayStart(from), utcDayEnd(to), "metrics", resource, from, to, request, usage, usage, request, request,
		firstHour, endHour, loc.String()}
	err = e.db.QueryRowContext(ctx, `WITH u AS (SELECT alias, ts, metric_name, label_key, "value" `+usedGroupSamples(domain.MetricGroup(request))+`
			WHERE ts >= ? AND ts < ?),
		t AS (SELECT alias, ts, sum("value") FILTER (WHERE metric_name = ?) AS req, sum("value") FILTER (WHERE metric_name = ?) AS used
			FROM u GROUP BY alias, ts),
		pairs AS (SELECT ts, used / req AS share FROM t WHERE req > 0 AND used IS NOT NULL),
		steps AS (SELECT median(gap) AS step FROM (
			SELECT alias, label_key, epoch(ts) - epoch(lag(ts) OVER (PARTITION BY alias, label_key ORDER BY ts)) AS gap
			FROM u WHERE metric_name = ?) WHERE gap IS NOT NULL GROUP BY alias, label_key)
		SELECT (SELECT count(*) FILTER (WHERE metric_name = ?) FROM u),
			(SELECT count(*) FILTER (WHERE metric_name = ? AND "value" > 0) FROM u),
			count(*), quantile_disc(share, 0.95), max(share),
			count(DISTINCT date_trunc('hour', ts)) FILTER (WHERE ts >= ? AND ts < ?),
			count(DISTINCT CAST(timezone(?, timezone('UTC', ts)) AS DATE)),
			(SELECT max(step) FROM steps)
		FROM pairs`, args...).
		Scan(&out.Requests, &out.PositiveRequests, &out.Pairs, &p95, &mx, &out.HoursWithPairs, &out.DaysWithPairs, &step)
	if err != nil {
		return RequestShares{}, fmt.Errorf("read the requests and the usage of %s: %w", resource, err)
	}
	if out.Pairs > 0 {
		out.P95, out.Max = &p95.Float64, &mx.Float64
	}
	if step.Valid {
		out.UsageStep = &step.Float64
	}
	return out, nil
}
