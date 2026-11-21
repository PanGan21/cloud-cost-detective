package analytics

import (
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// metricDailyDays is the number of UTC days of the metric values that a YAML rule reads.
const metricDailyDays = 400

// MetricDailyRows returns the query of the daily values of the linked billing resources and its args (section
// 5.11.4): one row for each billing resource, metric name, and UTC day of the 400 days that end at ref. The origin
// rule of section 5.1.8 selects the samples, the same as MetricSummary. The columns are billing_resource_id,
// metric_name, day, unit, samples, average, p95, and maximum. Storage copies the rows to the YAML rule sandbox.
func MetricDailyRows(ref domain.Date) (string, []any) {
	from := ref.AddDays(1 - metricDailyDays).Midnight(time.UTC)
	to := ref.AddDays(1).Midnight(time.UTC)
	q := `WITH l AS (` + linkedAliases + `),
	s AS (
		SELECT l.billing_resource_id, m.metric_name, m."value", m.unit, CAST(m.ts AS DATE) AS utc_day, ` + metricGroupSQL + ` AS grp,
			COALESCE(i.connection_id, '') AS origin, i.connection_id IS NOT NULL AS by_connection,
			i.connection_added_at AS added_at
		FROM metric_sample m JOIN l ON l.alias = m.alias LEFT JOIN import i ON i.id = m.import_id
		WHERE m.ts >= ? AND m.ts < ?),
	o AS (SELECT billing_resource_id, grp, utc_day, origin, bool_or(by_connection) AS by_connection, min(added_at) AS added_at,
			count(*) AS n
		FROM s GROUP BY billing_resource_id, grp, utc_day, origin),
	w AS (SELECT billing_resource_id, grp, utc_day, origin FROM o
		QUALIFY row_number() OVER (PARTITION BY billing_resource_id, grp, utc_day ORDER BY n DESC, by_connection, added_at, origin) = 1)
	SELECT s.billing_resource_id, s.metric_name, s.utc_day AS day, min(s.unit) AS unit, count(*) AS samples,
		avg(s."value") AS average, quantile_disc(s."value", 0.95) AS p95, max(s."value") AS maximum
	FROM s JOIN w ON w.billing_resource_id = s.billing_resource_id AND w.grp = s.grp AND w.utc_day = s.utc_day
		AND w.origin = s.origin
	GROUP BY s.billing_resource_id, s.metric_name, s.utc_day`
	return q, []any{"metrics", from, to}
}

// metricGroupSQL is the first name of the metric group of a sample (domain.MetricGroup), so that both names of a
// Kubernetes pair come from one origin.
var metricGroupSQL = func() string {
	out := "CASE"
	for _, pair := range [][]string{domain.MetricGroup(domain.MetricK8sCPURequest), domain.MetricGroup(domain.MetricK8sMemRequest)} {
		out += " WHEN m.metric_name IN (" + sqlString(pair[0]) + ", " + sqlString(pair[1]) + ") THEN " + sqlString(pair[0])
	}
	return out + " ELSE m.metric_name END"
}()
