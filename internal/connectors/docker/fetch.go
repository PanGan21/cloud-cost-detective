package docker

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/sourcefile"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const (
	maxContainers = 500
	// maxInterval is the longest time between two fetches that gives a CPU sample. A longer interval would hide peaks.
	maxInterval = 2 * time.Hour
)

var metricsHeader = []string{"ResourceId", "Timestamp", "MetricName", "Value", "Unit", "Labels"}

// Notes of a fetch with no CPU sample (section 5.9.9).
const (
	noteFirst     = "CPU samples start with the next fetch."
	noteInterval  = "No CPU sample for this interval: the previous fetch is more than 2 hours ago."
	noteClock     = "No CPU sample for this interval: the clock of the computer went back."
	noteNoValue   = "No CPU sample for this interval: a container has no value from the previous fetch."
	noteRestarted = "No CPU sample for this interval: a container restarted."
)

type hostInfo struct {
	Name     string
	NCPU     int
	MemTotal int64
}

type container struct {
	ID      string `json:"Id"`
	Created int64  // Unix time in seconds
}

// sample is the use of one container at the time of the fetch.
type sample struct {
	cpu    uint64 // cpu_stats.cpu_usage.total_usage, in nanoseconds
	memory uint64 // memory_stats.usage minus the inactive file cache, in bytes
}

// state is the state of a Docker connection between two fetches.
type state struct {
	Time  time.Time         `json:"time"`  // the start time of the fetch
	Usage map[string]uint64 `json:"usage"` // total_usage of each running container
}

func (c *client) host(ctx context.Context) (hostInfo, error) {
	var h hostInfo
	if err := c.get(ctx, c.versioned("/info"), nil, &h); err != nil {
		return h, err
	}
	if h.Name == "" || h.NCPU <= 0 || h.MemTotal <= 0 {
		return h, domain.Errorf(domain.KindUpstream, "Report this problem.", "Docker did not send the host name, the CPU count, or the memory of the host.")
	}
	return h, nil
}

// containers lists the running containers.
func (c *client) containers(ctx context.Context) ([]container, error) {
	var list []container
	if err := c.get(ctx, c.versioned("/containers/json"), nil, &list); err != nil {
		return nil, err
	}
	if len(list) > maxContainers {
		return nil, domain.Errorf(domain.KindUpstream, "Report this problem. The tool supports at most 500 running containers on one host.", "The host runs more than 500 containers.")
	}
	return list, nil
}

// stats reads the use of one container. ok is false when the container stopped after the list, or when Docker
// sent empty stats with a zero read time, as for a container that stopped or restarts.
func (c *client) stats(ctx context.Context, id string) (s sample, ok bool, err error) {
	var body struct {
		Read     time.Time `json:"read"`
		CPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
		} `json:"cpu_stats"`
		MemoryStats struct {
			Usage uint64            `json:"usage"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
	}
	err = c.get(ctx, c.versioned("/containers/"+id+"/stats"), url.Values{"stream": {"false"}, "one-shot": {"true"}}, &body)
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	if body.Read.IsZero() {
		return s, false, nil
	}
	m := body.MemoryStats
	return sample{cpu: body.CPUStats.CPUUsage.TotalUsage, memory: memoryUse(m.Usage, m.Stats)}, true, nil
}

// memoryUse is the usage minus the inactive file cache: total_inactive_file with cgroup v1, else inactive_file with cgroup v2.
func memoryUse(usage uint64, stats map[string]uint64) uint64 {
	cache, v1 := stats["total_inactive_file"]
	if !v1 {
		cache = stats["inactive_file"]
	}
	if cache < usage {
		return usage - cache
	}
	return usage
}

// Fetch reads the containers and writes one memory sample and, after an earlier fetch, one CPU sample (section 5.9.9).
func (k *Connector) Fetch(ctx context.Context, c connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	start := k.now().UTC()
	cl, err := k.open(ctx, c)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	h, err := cl.host(ctx)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	running, err := cl.containers(ctx)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	now := state{Time: start, Usage: map[string]uint64{}}
	created := map[string]time.Time{}
	var memory uint64
	for _, ct := range running {
		s, ok, err := cl.stats(ctx, ct.ID)
		if err != nil {
			return connectors.FetchResult{}, err
		}
		if !ok {
			continue
		}
		now.Usage[ct.ID] = s.cpu
		created[ct.ID] = time.Unix(ct.Created, 0)
		memory += s.memory
	}

	at := start.Truncate(time.Second).Format(time.RFC3339)
	var rows [][]string
	var notes []string
	if cpu, note := cpuUse(previousState(req.State), now, created, h.NCPU); note != "" {
		notes = append(notes, note)
	} else {
		rows = append(rows, []string{h.Name, at, domain.MetricCPU, percent(cpu), domain.UnitPercent, ""})
	}
	rows = append(rows, []string{h.Name, at, domain.MetricMemory, percent(float64(memory) / float64(h.MemTotal) * 100), domain.UnitPercent, ""})

	st, err := json.Marshal(now)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	w, err := sourcefile.Create(req.Dir, ID, start, domain.KindMetrics, metricsHeader)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if err := w.Write(rows); err != nil {
		w.Discard()
		return connectors.FetchResult{}, err
	}
	f, _, err := w.Close()
	if err != nil {
		return connectors.FetchResult{}, err
	}
	return connectors.FetchResult{Files: []connectors.SourceFile{f}, State: st, Notes: notes}, nil
}

// previousState reads the state of the previous fetch. A state that is not valid counts as no state.
func previousState(raw json.RawMessage) *state {
	var s state
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil || s.Time.IsZero() {
		return nil
	}
	return &s
}

// cpuUse is C ÷ (T × NCPU) × 100: C is the CPU time of all containers since the previous fetch, and T is the time
// since the previous fetch, both in nanoseconds. A note says why the fetch has no CPU sample.
func cpuUse(prev *state, now state, created map[string]time.Time, ncpu int) (float64, string) {
	if prev == nil {
		return 0, noteFirst
	}
	interval := now.Time.Sub(prev.Time)
	switch {
	case interval <= 0:
		return 0, noteClock
	case interval > maxInterval:
		return 0, noteInterval
	}
	var used uint64
	var restarted, noValue bool
	for id, total := range now.Usage {
		before, known := prev.Usage[id]
		switch {
		case !known && created[id].Before(prev.Time.Truncate(time.Second)):
			noValue = true
		case !known:
			used += total // a new container counts with all of its use
		case total < before:
			restarted = true
		default:
			used += total - before
		}
	}
	switch {
	case restarted:
		return 0, noteRestarted
	case noValue:
		return 0, noteNoValue
	}
	return float64(used) / (float64(interval.Nanoseconds()) * float64(ncpu)) * 100, ""
}

// percent writes a percentage with at most 3 decimal places.
func percent(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}
