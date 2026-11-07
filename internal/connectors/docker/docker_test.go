package docker

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var t0 = time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)

func newTestConnector(logs io.Writer, now *time.Time) *Connector {
	k := newConnector(slog.New(slog.NewTextHandler(logs, nil)))
	k.now = func() time.Time { return *now }
	k.waits = []time.Duration{time.Millisecond, time.Millisecond}
	return k
}

func connection(t *testing.T, socket string) connectors.Connection {
	t.Helper()
	cfg, err := json.Marshal(Config{Socket: socket})
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "Docker", Config: cfg}
}

func readGzip(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func golden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	versionPart = regexp.MustCompile(`^/v1\.[0-9]+/`)
	idPart      = regexp.MustCompile(`/[0-9a-f]{64}/`)
)

// operationsOf changes the recorded paths back into the paths with placeholders.
func operationsOf(reqs []fakes.DockerRequest) []connectors.Operation {
	var ops []connectors.Operation
	for _, r := range reqs {
		p := versionPart.ReplaceAllString(r.Path, "/v<version>/")
		p = idPart.ReplaceAllString(p, "/<id>/")
		op := connectors.Operation{Method: r.Method, Path: p}
		if !slices.Contains(ops, op) {
			ops = append(ops, op)
		}
	}
	return ops
}

func fetch(t *testing.T, k *Connector, c connectors.Connection, st json.RawMessage) connectors.FetchResult {
	t.Helper()
	res, err := k.Fetch(context.Background(), c, connectors.FetchRequest{State: st, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestTwoFetchesGiveTheCPUAverage(t *testing.T) {
	fake := fakes.NewDocker(t)
	now := t0
	k := newTestConnector(io.Discard, &now)
	c := connection(t, fake.Socket)

	res, err := k.Test(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	want := []connectors.TestLine{{State: connectors.TestPassed, Text: "Connected to Docker 20.10.24 on host-1. 2 containers run."}}
	if !slices.Equal(res.Lines, want) {
		t.Fatalf("test: got %+v", res.Lines)
	}

	first := fetch(t, k, c, nil)
	if !slices.Equal(first.Notes, []string{"CPU samples start with the next fetch."}) {
		t.Errorf("notes: got %q", first.Notes)
	}
	if len(first.Files) != 1 || first.Files[0].Rows != 1 || first.Files[0].Kind != domain.KindMetrics {
		t.Fatalf("files: got %+v", first.Files)
	}
	if got := filepath.Base(first.Files[0].Path); got != "docker-20261107T1000Z.metrics.csv.gz" {
		t.Errorf("file name: got %s", got)
	}
	if got := readGzip(t, first.Files[0].Path); got != golden(t, "fetch-1.csv") {
		t.Errorf("first file differs from testdata/fetch-1.csv:\n%s", got)
	}

	// One hour on 4 CPUs is 4 hours of CPU time. The containers use 1 hour of it: 25 %.
	fake.SetUsage(fakes.DockerWebID, 3_400_000_000_000)
	fake.SetUsage(fakes.DockerDBID, 1_700_000_000_000)
	now = t0.Add(time.Hour)
	second := fetch(t, k, c, first.State)
	if len(second.Notes) != 0 {
		t.Errorf("notes: got %q", second.Notes)
	}
	if got := readGzip(t, second.Files[0].Path); got != golden(t, "fetch-2.csv") {
		t.Errorf("second file differs from testdata/fetch-2.csv:\n%s", got)
	}

	if got := operationsOf(fake.Requests()); !slices.Equal(got, k.AllowedOperations()) {
		t.Errorf("recorded operations %v differ from AllowedOperations %v", got, k.AllowedOperations())
	}
	for _, r := range fake.Requests() {
		if strings.HasSuffix(r.Path, "/stats") && (r.Query.Get("stream") != "false" || r.Query.Get("one-shot") != "true") {
			t.Errorf("stats request without stream=false and one-shot=true: %v", r.Query)
		}
	}
}

func TestNoCPUSample(t *testing.T) {
	const newID = "87eba76e7f3164534045ba922e7770fb58bbd14ad732bbf5ba6f11cc56989e6e"
	tests := []struct {
		name   string
		change func(*fakes.Docker)
		after  time.Duration
		note   string
	}{
		{"restart", func(d *fakes.Docker) { d.Restart(fakes.DockerWebID) }, time.Hour, "No CPU sample for this interval: a container restarted."},
		{"more than 2 hours", func(*fakes.Docker) {}, 2*time.Hour + time.Second, "No CPU sample for this interval: the previous fetch is more than 2 hours ago."},
		{"container with no value", func(d *fakes.Docker) { d.Start(newID, t0.Add(-time.Hour), 1) }, time.Hour, "No CPU sample for this interval: a container has no value from the previous fetch."},
		{"clock went back", func(*fakes.Docker) {}, -time.Minute, "No CPU sample for this interval: the clock of the computer went back."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakes.NewDocker(t)
			now := t0
			k := newTestConnector(io.Discard, &now)
			c := connection(t, fake.Socket)
			first := fetch(t, k, c, nil)
			tt.change(fake)
			now = t0.Add(tt.after)
			second := fetch(t, k, c, first.State)
			if !slices.Equal(second.Notes, []string{tt.note}) {
				t.Errorf("notes: got %q", second.Notes)
			}
			if second.Files[0].Rows != 1 {
				t.Errorf("rows: got %d, want only the memory sample", second.Files[0].Rows)
			}
		})
	}
}

func TestNewAndStoppedContainers(t *testing.T) {
	const newID = "87eba76e7f3164534045ba922e7770fb58bbd14ad732bbf5ba6f11cc56989e6e"
	fake := fakes.NewDocker(t)
	now := t0
	k := newTestConnector(io.Discard, &now)
	c := connection(t, fake.Socket)
	first := fetch(t, k, c, nil)

	// The new container counts with all of its use. The stopped container does not count.
	fake.Stop(fakes.DockerDBID)
	fake.Start(newID, t0.Add(time.Minute), 1_200_000_000_000)
	fake.SetUsage(fakes.DockerWebID, 3_400_000_000_000)
	now = t0.Add(time.Hour)
	second := fetch(t, k, c, first.State)
	got := readGzip(t, second.Files[0].Path)
	if !strings.Contains(got, "cpu_utilization_pct,25,percent") {
		t.Errorf("want a CPU sample of 25 %%, got:\n%s", got)
	}
	var st state
	if err := json.Unmarshal(second.State, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Usage) != 2 || st.Usage[newID] != 1_200_000_000_000 || !st.Time.Equal(now) {
		t.Errorf("state: got %+v", st)
	}
}

// Docker sends empty stats with a zero read time for a container that stopped or restarts after the list.
// The fetch skips the container, the same as a container that is gone (404).
func TestEmptyStatsSkipTheContainer(t *testing.T) {
	fake := fakes.NewDocker(t)
	now := t0
	k := newTestConnector(io.Discard, &now)
	c := connection(t, fake.Socket)
	first := fetch(t, k, c, nil)

	fake.EmptyStats(fakes.DockerDBID)
	fake.SetUsage(fakes.DockerWebID, 3_400_000_000_000)
	now = t0.Add(time.Hour)
	second := fetch(t, k, c, first.State)
	if len(second.Notes) != 0 {
		t.Errorf("notes: got %q", second.Notes)
	}
	if got := readGzip(t, second.Files[0].Path); !strings.Contains(got, "cpu_utilization_pct,16.667,percent") {
		t.Errorf("want a CPU sample of the web container only, got:\n%s", got)
	}
	var st state
	if err := json.Unmarshal(second.State, &st); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Usage[fakes.DockerDBID]; ok || len(st.Usage) != 1 {
		t.Errorf("state: got %+v", st)
	}
}

func TestCheckFailures(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "docker.sock")
	closed := fakes.NewDocker(t)
	if err := os.Chmod(closed.Socket, 0); err != nil {
		t.Fatal(err)
	}
	old := fakes.NewDocker(t)
	old.UseOldDaemon()
	tests := []struct {
		name, socket, text, fix string
	}{
		{"missing socket", missing, "No Docker socket at " + missing + ".", "Start Docker, or enter the path of its socket."},
		{"no permission", closed.Socket, "This user cannot open " + closed.Socket + ".", "Add the user to the docker group, or use a user with access to the socket."},
		{"old daemon", old.Socket, "Docker 19.03.15 is too old.", "Use Docker 20.10 or later."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := t0
			k := newTestConnector(io.Discard, &now)
			c := connection(t, tt.socket)
			res, err := k.Test(context.Background(), c)
			if err != nil {
				t.Fatal(err)
			}
			want := []connectors.TestLine{{State: connectors.TestFailed, Text: tt.text, Fix: tt.fix}}
			if !slices.Equal(res.Lines, want) {
				t.Errorf("test: got %+v, want %+v", res.Lines, want)
			}
			_, err = k.Fetch(context.Background(), c, connectors.FetchRequest{Dir: t.TempDir()})
			if e, ok := domain.AsError(err); !ok || e.Detail != tt.text || e.Fix != tt.fix {
				t.Errorf("fetch: got %v", err)
			}
		})
	}
	if n := len(closed.Requests()); n != 0 {
		t.Errorf("the closed socket got %d requests", n)
	}
}

func TestDefaultSocket(t *testing.T) {
	fake := fakes.NewDocker(t)
	// A short home folder, because the path of a Unix socket has at most 104 bytes on macOS.
	home, err := os.MkdirTemp("", "home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".docker", "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fake.Socket, filepath.Join(home, ".docker", "run", "docker.sock")); err != nil {
		t.Fatal(err)
	}
	saved := DefaultSockets
	t.Cleanup(func() { DefaultSockets = saved })
	DefaultSockets = []string{filepath.Join(t.TempDir(), "none.sock"), "~/.docker/run/docker.sock"}

	now := t0
	res, err := newTestConnector(io.Discard, &now).Test(context.Background(), connection(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ready() {
		t.Errorf("got %+v", res.Lines)
	}

	DefaultSockets = []string{DefaultSockets[0]}
	res, err = newTestConnector(io.Discard, &now).Test(context.Background(), connection(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if want := "No Docker socket at " + DefaultSockets[0] + "."; res.Lines[0].Text != want {
		t.Errorf("got %+v, want %s", res.Lines, want)
	}
}

func TestContainerLimit(t *testing.T) {
	fake := fakes.NewDocker(t)
	for i := range maxContainers - 1 {
		fake.Start(fmt.Sprintf("%064x", i+1), t0, 1)
	}
	now := t0
	_, err := newTestConnector(io.Discard, &now).Fetch(context.Background(), connection(t, fake.Socket), connectors.FetchRequest{Dir: t.TempDir()})
	if e, ok := domain.AsError(err); !ok || e.Detail != "The host runs more than 500 containers." {
		t.Errorf("got %v", err)
	}
}

func TestGuardBlocksOtherOperations(t *testing.T) {
	fake := fakes.NewDocker(t)
	var logs bytes.Buffer
	now := t0
	k := newTestConnector(&logs, &now)
	cl, err := k.open(context.Background(), connection(t, fake.Socket))
	if err != nil {
		t.Fatal(err)
	}
	sent := len(fake.Requests())
	id := fakes.DockerWebID
	tests := []struct{ method, url string }{
		{http.MethodPost, "http://docker/version"},
		{http.MethodPut, "http://docker/v1.41/info"},
		{http.MethodPatch, "http://docker/v1.41/containers/json"},
		{http.MethodDelete, "http://docker/v1.41/containers/" + id + "/stats"},
		{http.MethodPost, "http://docker/v1.41/containers/" + id + "/stop"},
		{http.MethodGet, "http://docker/v1.41/containers/" + id + "/logs?stdout=true"},
		{http.MethodGet, "http://docker/v1.41/containers/json/"},
		{http.MethodGet, "http://docker/v1.41/../v1.41/info"},
		{http.MethodGet, "http://docker/v2.0/info"},
		{http.MethodGet, "http://docker/v1.41/containers/" + strings.ToUpper(id) + "/stats"},
		{http.MethodGet, "http://docker/v1.41/containers/4b5e57f6eb2f/stats"},
		{http.MethodGet, "http://example.com/version"},
	}
	for _, tt := range tests {
		req, err := http.NewRequest(tt.method, tt.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = cl.http.Do(req)
		if !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s %s: want ErrBlocked, got %v", tt.method, tt.url, err)
		}
		e, ok := domain.AsError(requestProblem(context.Background(), err, cl.socket))
		if !ok || e.Detail != "The tool blocked a request that this connection does not need." || e.Fix != "Report this problem. The tool has an error in the Docker connection." {
			t.Errorf("%s %s: problem text: got %v", tt.method, tt.url, e)
		}
	}
	if n := len(fake.Requests()) - sent; n != 0 {
		t.Errorf("the fake daemon got %d requests", n)
	}
	if n := strings.Count(logs.String(), "operation blocked"); n != len(tests) {
		t.Errorf("want %d log entries, got %d", len(tests), n)
	}
	if strings.Contains(logs.String(), "stdout=") {
		t.Errorf("a log entry has the query string: %s", logs.String())
	}
}

func TestMemoryUse(t *testing.T) {
	tests := []struct {
		name  string
		usage uint64
		stats map[string]uint64
		want  uint64
	}{
		{"cgroup v2", 1000, map[string]uint64{"inactive_file": 300}, 700},
		{"cgroup v1", 1000, map[string]uint64{"total_inactive_file": 200, "inactive_file": 300}, 800},
		{"no cache", 1000, nil, 1000},
		{"cache above usage", 1000, map[string]uint64{"inactive_file": 2000}, 1000},
	}
	for _, tt := range tests {
		if got := memoryUse(tt.usage, tt.stats); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestDescribe(t *testing.T) {
	cfg, ok := New(slog.Default()).(connectors.Configurable)
	if !ok {
		t.Fatal("the connector does not implement Configurable")
	}
	if d := cfg.Describe(); !d.LocalOnly || d.DefaultIntervalHours != 1 || d.MaxIntervalHours != 2 {
		t.Errorf("got %+v", d)
	}
	if got := cfg.Target(json.RawMessage(`{"socket":"/run/ccd/docker.sock"}`)); got != "/run/ccd/docker.sock" {
		t.Errorf("target: got %q", got)
	}
	if errs := cfg.Check(json.RawMessage(`{"socket":""}`)); errs != nil {
		t.Errorf("check: got %+v", errs)
	}
}
