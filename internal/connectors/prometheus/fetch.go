package prometheus

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/daily"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var metricsHeader = []string{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"}

// Fetch reads the samples of each query for each UTC day of the period and writes one metrics file (section 5.9.6).
// req.From is fetched_to of the connection, or zero. A non-zero req.To ends the period earlier.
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
	to := start.Add(-2 * step).Truncate(step)
	if !req.To.IsZero() && req.To.Before(to) {
		to = req.To.UTC().Truncate(step)
	}
	from, note := daily.Period(req.From.UTC(), to)
	from = ceil(from)
	skipped := map[time.Time]int{}
	run := daily.Run{
		Connector: ID, Start: start, Dir: req.Dir,
		Kinds: []domain.ImportKind{domain.KindMetrics}, Headers: [][]string{metricsHeader},
		MaxRows: c.maxRows, DayFix: dayLimitFix,
		ReadDay: func(ctx context.Context, from, to time.Time, budget int) (daily.Rows, error) {
			rows, n, err := readDay(ctx, cl, cfg, from, to, budget)
			skipped[from] = n
			return daily.Rows{domain.KindMetrics: rows}, err
		},
		Ping: func(ctx context.Context) error {
			_, err := get(ctx, cl, "/api/v1/query", url.Values{"query": {"1"}}, "")
			return err
		},
	}
	res, err := run.Read(ctx, from, to)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if note != "" {
		res.Notes = append([]string{note}, res.Notes...)
	}
	if n := skippedBefore(skipped, res.FetchedTo); n > 0 {
		res.Notes = append(res.Notes, notNumbersNote(n))
	}
	return res, nil
}

// readDay sends one query_range request for each query. Each time is a multiple of the step, and end is the
// last step before the end of the day, so that two requests never give the same time.
// It returns the rows and the number of points that were not numbers.
func readDay(ctx context.Context, cl *httpclient.Client, cfg Config, from, to time.Time, budget int) ([][]string, int, error) {
	var rows [][]string
	skipped := 0
	for i, q := range cfg.Queries {
		unit := ""
		if m, ok := domain.MetricOf(q.Metric); ok {
			unit = m.Unit
		}
		params := url.Values{
			"query": {q.Expression},
			"start": {strconv.FormatInt(from.Unix(), 10)},
			"end":   {strconv.FormatInt(to.Add(-step).Unix(), 10)},
			"step":  {strconv.Itoa(int(step.Seconds()))},
		}
		ss, err := querySeries(ctx, cl, "/api/v1/query_range", params, q, i+1, "matrix")
		if err != nil {
			return nil, 0, err
		}
		for _, s := range ss {
			for _, p := range s.points {
				if notNumber(p.value) {
					skipped++
					continue
				}
				rows = append(rows, []string{s.alias, p.time.Format(time.RFC3339), q.Metric, p.value, unit, ""})
			}
		}
		if len(rows) > budget {
			return nil, 0, daily.ErrRowLimit
		}
	}
	return rows, skipped, nil
}

// ceil moves t to the next multiple of the step, so that a later fetch gives the same times.
func ceil(t time.Time) time.Time {
	if r := t.Truncate(step); !r.Equal(t) {
		return r.Add(step)
	}
	return t
}

// skippedBefore counts the points that were not numbers on the days that the files hold.
func skippedBefore(skipped map[time.Time]int, end time.Time) int {
	n := 0
	for day, s := range skipped {
		if day.Before(end) {
			n += s
		}
	}
	return n
}

func notNumbersNote(n int) string {
	if n == 1 {
		return "1 point was not a number. The fetch skipped it."
	}
	return fmt.Sprintf("%s points were not numbers. The fetch skipped them.", count(n))
}
