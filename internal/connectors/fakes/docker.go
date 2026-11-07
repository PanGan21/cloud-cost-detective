package fakes

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/docker
var dockerData embed.FS

// The IDs of the two containers of the golden files.
const (
	DockerWebID = "4b5e57f6eb2f42b9039b3d1e13929295f231749c510cbe341cd68036d9af97e2"
	DockerDBID  = "7bdc25d1694ef984782a16f6f1710c1c6bc83ba7a131b515baf532bea021d011"
)

// DockerRequest is one request that the fake Docker daemon received.
type DockerRequest struct {
	Method, Path string
	Query        url.Values
}

// dockerContainer is the state of one running container of the fake.
type dockerContainer struct {
	id       string
	created  time.Time
	cpu      uint64 // cpu_stats.cpu_usage.total_usage
	memory   uint64 // memory_stats.usage
	inactive uint64 // memory_stats.stats.inactive_file
	empty    bool   // the stats answer is empty, with a zero read time
}

// Docker is a fake Docker daemon on a Unix socket (section 10.4, item 13). It answers
// the four allowed paths from golden JSON files of Docker 20.10 (API 1.41) and records each request.
// Its CPU counters change with SetUsage, and Restart starts a container again.
type Docker struct {
	Socket string

	mu         sync.Mutex
	requests   []DockerRequest
	old        bool
	containers []*dockerContainer
}

var dockerStats = regexp.MustCompile(`^/v1\.41/containers/([0-9a-f]{64})/stats$`)

// NewDocker starts the fake daemon in a temporary folder. The test stops it at its end.
func NewDocker(t testing.TB) *Docker {
	// A short folder, because the path of a Unix socket has at most 104 bytes on macOS.
	dir, err := os.MkdirTemp("", "ccd-docker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	d := &Docker{Socket: filepath.Join(dir, "docker.sock")}
	created := time.Unix(1793440800, 0)
	d.containers = []*dockerContainer{
		{id: DockerWebID, created: created, cpu: 1_000_000_000_000, memory: 536870912, inactive: 134217728},
		{id: DockerDBID, created: created, cpu: 500_000_000_000, memory: 1073741824, inactive: 268435456},
	}
	l, err := net.Listen("unix", d.Socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(d.serve)}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return d
}

// Requests returns the recorded requests.
func (d *Docker) Requests() []DockerRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]DockerRequest(nil), d.requests...)
}

// UseOldDaemon makes GET /version answer as Docker 19.03 (API 1.40).
func (d *Docker) UseOldDaemon() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.old = true
}

// SetUsage sets total_usage of a container, in nanoseconds.
func (d *Docker) SetUsage(id string, ns uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.find(id).cpu = ns
}

// Restart starts a container again, so its total_usage starts again from a low value.
func (d *Docker) Restart(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.find(id).cpu = 1_000_000_000
}

// Start adds a running container.
func (d *Docker) Start(id string, created time.Time, ns uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.containers = append(d.containers, &dockerContainer{id: id, created: created, cpu: ns})
}

// EmptyStats makes the stats answer of a container empty, with a zero read time and no counters. Docker answers
// so for a container that stopped or restarts after the list.
func (d *Docker) EmptyStats(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.find(id).empty = true
}

// Stop removes a running container.
func (d *Docker) Stop(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i, c := range d.containers {
		if c.id == id {
			d.containers = append(d.containers[:i], d.containers[i+1:]...)
			return
		}
	}
}

func (d *Docker) find(id string) *dockerContainer {
	for _, c := range d.containers {
		if c.id == id {
			return c
		}
	}
	panic("fakes: no container " + id)
}

func (d *Docker) serve(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, DockerRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()})
	if r.Method != http.MethodGet {
		dockerError(w, http.StatusNotFound)
		return
	}
	var body []byte
	var err error
	switch m := dockerStats.FindStringSubmatch(r.URL.Path); {
	case r.URL.Path == "/version" && d.old:
		body, err = dockerData.ReadFile("testdata/docker/version-19.03.json")
	case r.URL.Path == "/version":
		body, err = dockerData.ReadFile("testdata/docker/version.json")
	case r.URL.Path == "/v1.41/info":
		body, err = dockerData.ReadFile("testdata/docker/info.json")
	case r.URL.Path == "/v1.41/containers/json":
		body, err = d.list()
	case m != nil:
		body, err = d.stats(m[1])
	default:
		dockerError(w, http.StatusNotFound)
		return
	}
	if errors.Is(err, errNoContainer) {
		dockerError(w, http.StatusNotFound)
		return
	}
	if err != nil {
		dockerError(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Api-Version", "1.41")
	w.Write(body)
}

var errNoContainer = errors.New("no such container")

// list is the golden container list with the running containers of the fake.
func (d *Docker) list() ([]byte, error) {
	var golden []map[string]any
	if err := readDockerJSON("containers.json", &golden); err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(d.containers))
	for _, c := range d.containers {
		item := map[string]any{}
		for k, v := range golden[0] {
			item[k] = v
		}
		item["Id"], item["Created"] = c.id, c.created.Unix()
		out = append(out, item)
	}
	return json.Marshal(out)
}

// stats is the golden stats answer with the counters of one container.
func (d *Docker) stats(id string) ([]byte, error) {
	var c *dockerContainer
	for _, x := range d.containers {
		if x.id == id {
			c = x
		}
	}
	if c == nil {
		return nil, errNoContainer
	}
	var s map[string]any
	if err := readDockerJSON("stats.json", &s); err != nil {
		return nil, err
	}
	s["id"] = c.id
	if c.empty {
		s["read"] = "0001-01-01T00:00:00Z"
		s["cpu_stats"] = map[string]any{"cpu_usage": map[string]any{"total_usage": 0}}
		s["memory_stats"] = map[string]any{}
		return json.Marshal(s)
	}
	s["cpu_stats"].(map[string]any)["cpu_usage"].(map[string]any)["total_usage"] = c.cpu
	mem := s["memory_stats"].(map[string]any)
	mem["usage"] = c.memory
	mem["stats"].(map[string]any)["inactive_file"] = c.inactive
	return json.Marshal(s)
}

func readDockerJSON(name string, v any) error {
	b, err := dockerData.ReadFile("testdata/docker/" + name)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return dec.Decode(v)
}

func dockerError(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"message": http.StatusText(code)})
}
