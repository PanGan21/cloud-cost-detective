package sample

import (
	"bytes"
	"encoding/csv"
	"math"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The metrics cover the 70 days that end at the last date, with one sample each hour (section 7.1).
var (
	MetricsFirstDate = LastDate.AddDays(-69)
	// InferenceDropDate is the first day with 20 % fewer requests and tokens. It
	// is 29 days before the reference date, so the 30 days of the rule window
	// all have the lower volume.
	InferenceDropDate = LastDate.AddDays(-2 - 29)
	// PeakDate is the day of the highest CPU value of i-web-2 and i-eu-1. It is inside the rule window.
	PeakDate = domain.MustDate("2026-09-20")
	// ObservationDates are the dates of the two inventory observations.
	ObservationDates = []domain.Date{domain.MustDate("2026-09-24"), domain.MustDate("2026-10-03")}
)

// IdentityPattern is the pattern that the sample adds. It links the 3 compute aliases of the node exporter.
var IdentityPattern = domain.IdentityPattern{Source: domain.SourceMetrics, From: "*:9100", To: "*"}

const (
	metricsSeed = 70
	nodeLabels  = "job=node"
	gpuLabels   = "job=dcgm"
	// storageEnd is the stored size of logs-archive at the last hour, in bytes. It grows 6 % each week.
	storageEnd = 5.2e12
	// logsPerDay is the log volume of logs-archive each day, in bytes.
	logsPerDay = 31e9
)

// level is a gauge with a planned p95 and maximum. Each day has 22 hours
// below p95, one hour at p95, and one peak hour above p95. Thus the
// nearest-rank p95 of any whole number of days is p95. The peak of PeakDate is max.
type level struct {
	low, high  float64
	p95        float64
	peakLow    float64
	peakHigh   float64
	max        float64
	alias, tag string
	metric     string
}

var levels = []level{
	{30, 50, 55, 60, 75, 75, "i-web-1:9100", nodeLabels, domain.MetricCPU},
	{45, 58, 60, 62, 70, 70, "i-web-1:9100", nodeLabels, domain.MetricMemory},
	{4, 16, 18, 20, 30, 45, "i-web-2:9100", nodeLabels, domain.MetricCPU},
	{18, 28, 30, 31, 38, 38, "i-web-2:9100", nodeLabels, domain.MetricMemory},
	{0.5, 1.8, 2, 2.5, 4, 9, "i-eu-1:9100", nodeLabels, domain.MetricCPU},
	{8, 11.5, 12, 12.5, 15, 15, "i-eu-1:9100", nodeLabels, domain.MetricMemory},
	{20, 40, 45, 50, 60, 60, "10.0.3.4:9100", nodeLabels, domain.MetricCPU},
}

// metrics makes sample-metrics.csv.
func metrics() []byte {
	rnd := rand.New(rand.NewPCG(metricsSeed, seed2))
	var rows [][]string
	add := func(alias string, t time.Time, metric string, v float64, unit, labels string) {
		rows = append(rows, []string{alias, t.Format(time.RFC3339), metric, strconv.FormatFloat(v, 'f', -1, 64), unit, labels})
	}
	for d := MetricsFirstDate; d.Compare(LastDate) <= 0; d = d.AddDays(1) {
		for _, l := range levels {
			values := l.day(rnd, d == PeakDate)
			for h, v := range values {
				add(l.alias, d.Time().Add(time.Duration(h)*time.Hour), l.metric, v, domain.UnitPercent, l.tag)
			}
		}
		for h := range 24 {
			t := d.Time().Add(time.Duration(h) * time.Hour)
			for _, node := range []string{"gpu-node-1", "gpu-node-2"} {
				add(node, t, domain.MetricGPU, gpuValue(rnd, h), domain.UnitPercent, gpuLabels)
			}
			weeks := LastDate.Time().Add(23*time.Hour).Sub(t).Hours() / (7 * 24)
			add("logs-archive", t, domain.MetricStorageUsed, math.Round(storageEnd/math.Pow(1.06, weeks)), domain.UnitBytes, "")
			add("logs-archive", t, domain.MetricLogIngested, math.Round(logsPerDay/24*(0.95+0.1*rnd.Float64())), domain.UnitBytes, "")
			requests, tokens := 1000.0, 400000.0
			if d.Compare(InferenceDropDate) >= 0 {
				requests, tokens = 800, 320000
			}
			add("chat-prod", t, domain.MetricInferenceReqs, requests, domain.UnitRequests, "model=chat")
			add("chat-prod", t, domain.MetricInferenceToks, tokens, domain.UnitTokens, "model=chat")
		}
	}
	return writeCSV([]string{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"}, rows)
}

// day returns the 24 hourly values of one day.
func (l level) day(rnd *rand.Rand, peakDay bool) []float64 {
	out := make([]float64, 24)
	for h := range out {
		out[h] = tenths(l.low + (l.high-l.low)*rnd.Float64())
	}
	at, peak := rnd.IntN(24), rnd.IntN(23)
	if peak >= at {
		peak++
	}
	out[at] = l.p95
	out[peak] = tenths(l.peakLow + (l.peakHigh-l.peakLow)*rnd.Float64())
	if peakDay {
		out[peak] = l.max
	}
	return out
}

// gpuValue is below 5 % from 20:00 to 08:00 UTC and about 70 % at other hours.
func gpuValue(rnd *rand.Rand, hour int) float64 {
	if hour >= 20 || hour < 8 {
		return tenths(1 + 3.5*rnd.Float64())
	}
	return tenths(65 + 10*rnd.Float64())
}

func tenths(v float64) float64 { return math.Round(v*10) / 10 }

// inventory makes sample-inventory.csv: the same four resources on each observation date.
func inventory() []byte {
	var rows [][]string
	for _, d := range ObservationDates {
		at := d.String()
		rows = append(rows,
			[]string{"vol-orphan-1", "volume", at, "available", "", "200", "GB", "", "", ""},
			[]string{"vol-db-1", "volume", at, "in-use", "i-db-host", "500", "GB", "", "", ""},
			[]string{"i-web-2", "instance", at, "running", "", "", "", "vm-standard-4", "", ""},
			[]string{"logs-archive", "bucket", at, "", "", "", "", "", "", "purpose=logs"},
		)
	}
	return writeCSV([]string{"ResourceId", "ResourceType", "ObservedAt", "State", "AttachedTo", "Size", "SizeUnit",
		"InstanceType", "RetentionDays", "Labels"}, rows)
}

func writeCSV(header []string, rows [][]string) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	// Writes to a bytes.Buffer cannot fail.
	_ = w.Write(header)
	_ = w.WriteAll(rows)
	return b.Bytes()
}
