package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// MetricDailyRequest selects the daily series of one metric of one billing resource.
type MetricDailyRequest struct {
	Resource string        `json:"resource" minLength:"1" doc:"The billing resource ID."`
	Metric   string        `json:"metric" minLength:"1" doc:"The metric name, for example cpu_utilization_pct."`
	Period   domain.Period `json:"period" doc:"The days in the time zone of the billing records of the resource (section 5.1.8)."`
	// IdleBelow asks for the share of idle hours of each day.
	IdleBelow *domain.Decimal `json:"idle_below,omitempty" doc:"When set, each point is the share of the hours with samples whose average is below this value, in percent. The chart of optimize.gpu_utilization uses it."`
}

// MetricDailyKind tells which values the points of a daily series have.
type MetricDailyKind string

const (
	// DailyLevels is a gauge metric: the p95, the maximum, and the average of each day.
	DailyLevels MetricDailyKind = "levels"
	// DailyTotal is a count metric: the sum of the samples of each day.
	DailyTotal MetricDailyKind = "total"
	// DailyIdleShare is the share of idle hours of each day.
	DailyIdleShare MetricDailyKind = "idle_share"
)

func (MetricDailyKind) Values() []MetricDailyKind {
	return []MetricDailyKind{DailyLevels, DailyTotal, DailyIdleShare}
}

// MetricDailyPoint is one day with samples. The kind of the series tells which values it has.
type MetricDailyPoint struct {
	Date      domain.Date     `json:"date"`
	Samples   int64           `json:"samples" minimum:"1"`
	P95       *float64        `json:"p95,omitempty" doc:"The nearest-rank 95th percentile of the samples of the day. Only for the kind levels."`
	Max       *float64        `json:"max,omitempty" doc:"Only for the kind levels."`
	Average   *float64        `json:"average,omitempty" doc:"Only for the kind levels."`
	Total     *float64        `json:"total,omitempty" doc:"The sum of the samples of the day. Only for the kind total."`
	IdleShare *domain.Decimal `json:"idle_share,omitempty" doc:"The idle hours of the day as a percent of its hours with samples. Only for the kind idle_share."`
}

// MetricDailyResponse is the daily series of a metric, for the chart of an optimization finding (section 13.5.6).
type MetricDailyResponse struct {
	QueryRef domain.QueryRef    `json:"query_ref"`
	Kind     MetricDailyKind    `json:"kind" doc:"levels for a gauge metric, total for a count metric, and idle_share when the request has idle_below."`
	Unit     string             `json:"unit" doc:"The unit of the values, for example percent, bytes, or requests. For idle_share it is percent."`
	Points   []MetricDailyPoint `json:"points" doc:"One point for each day with samples, oldest first. A day with no samples has no point."`
}

// maxDailyDays is the longest period of a daily metric series.
const maxDailyDays = 400

// MetricDaily returns the daily series of a metric: the levels of a gauge
// metric, the total of a count metric, or the share of idle hours.
func (e *Engine) MetricDaily(ctx context.Context, req MetricDailyRequest) (MetricDailyResponse, error) {
	out := MetricDailyResponse{Points: []MetricDailyPoint{}, Kind: DailyLevels, Unit: req.Metric}
	if req.Period.From.IsZero() || req.Period.To.Compare(req.Period.From) < 0 || req.Period.Days() > maxDailyDays {
		return out, domain.Errorf(domain.KindInvalid, fmt.Sprintf("Use a period of 1 to %d days.", maxDailyDays), "The period is not valid.")
	}
	var err error
	if out.QueryRef, err = domain.NewQueryRef(domain.QueryMetricDaily, req); err != nil {
		return out, err
	}
	if m, ok := domain.MetricOf(req.Metric); ok {
		out.Unit = m.Unit
		if m.Type == domain.MetricCount {
			out.Kind = DailyTotal
		}
	}
	if req.IdleBelow != nil {
		out.Kind, out.Unit = DailyIdleShare, domain.UnitPercent
		out.Points, err = e.idleShares(ctx, req)
		return out, err
	}
	loc, err := e.ResourceLocation(ctx, req.Resource)
	if err != nil {
		return out, err
	}
	// One row for each day with its UTC start and end, so that one query uses the day rule of section 5.1.8.
	var days []string
	var args []any
	for d := req.Period.From; d.Compare(req.Period.To) <= 0; d = d.AddDays(1) {
		from, to := instants(domain.Period{From: d, To: d}, loc)
		days = append(days, "(CAST(? AS DATE), CAST(? AS TIMESTAMP), CAST(? AS TIMESTAMP))")
		args = append(args, d.String(), from, to)
	}
	from, to := instants(req.Period, loc)
	samples, sampleArgs := resourceSamples(req.Resource, req.Metric, from, to)
	args = append(args, sampleArgs...)
	rows, err := e.db.QueryContext(ctx, `SELECT d.day, quantile_disc(s."value", 0.95), max(s."value"), avg(s."value"), sum(s."value"), count(*)
		FROM (VALUES `+strings.Join(days, ", ")+`) d(day, f, t) JOIN (`+samples+`) s ON s.ts >= d.f AND s.ts < d.t
		GROUP BY d.day ORDER BY d.day`, args...)
	if err != nil {
		return out, fmt.Errorf("read the daily metric: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p MetricDailyPoint
		var day sql.NullTime
		var p95, mx, avg, total float64
		if err := rows.Scan(&day, &p95, &mx, &avg, &total, &p.Samples); err != nil {
			return out, fmt.Errorf("read the daily metric: %w", err)
		}
		p.Date = domain.DateOf(day.Time)
		if out.Kind == DailyTotal {
			p.Total = &total
		} else {
			p.P95, p.Max, p.Average = &p95, &mx, &avg
		}
		out.Points = append(out.Points, p)
	}
	return out, rows.Err()
}

// idleShares returns the share of idle hours of each day: the whole UTC hours whose average is below
// the limit, as a percent of the hours with samples, the same as optimize.gpu_utilization counts them.
func (e *Engine) idleShares(ctx context.Context, req MetricDailyRequest) ([]MetricDailyPoint, error) {
	hours, err := e.MetricHours(ctx, req.Resource, req.Metric, req.Period)
	if err != nil {
		return nil, err
	}
	out := []MetricDailyPoint{}
	idle, total, samples := map[domain.Date]int64{}, map[domain.Date]int64{}, map[domain.Date]int64{}
	var order []domain.Date
	for _, h := range hours {
		if total[h.Day] == 0 {
			order = append(order, h.Day)
		}
		total[h.Day]++
		samples[h.Day] += int64(h.Count)
		if h.Average().CmpTo(*req.IdleBelow) < 0 {
			idle[h.Day]++
		}
	}
	slices.SortFunc(order, func(a, b domain.Date) int { return a.Compare(b) })
	for _, d := range order {
		share := domain.DecimalOf(100 * idle[d]).Quo(domain.DecimalOf(total[d])).Round(1)
		out = append(out, MetricDailyPoint{Date: d, Samples: samples[d], IdleShare: &share})
	}
	return out, nil
}
