package kubernetes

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
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var fetchStart = time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)

func newTestConnector(logs io.Writer) *Connector {
	k := newConnector(slog.New(slog.NewTextHandler(logs, nil)))
	k.now = func() time.Time { return fetchStart }
	k.waits = []time.Duration{time.Millisecond, time.Millisecond}
	return k
}

func connection(t *testing.T, kubeconfig, context string) connectors.Connection {
	t.Helper()
	cfg, err := json.Marshal(Config{Kubeconfig: kubeconfig, Context: context})
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "Kubernetes", Config: cfg}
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

// operationsOf gives the operations of the requests, with <base> in place of the path of the cluster server.
func operationsOf(reqs []fakes.KubernetesRequest, base string) []connectors.Operation {
	var ops []connectors.Operation
	for _, r := range reqs {
		op := connectors.Operation{Method: r.Method, Path: "<base>" + strings.TrimPrefix(r.Path, base)}
		if !slices.Contains(ops, op) {
			ops = append(ops, op)
		}
	}
	return ops
}

func TestTestAndFetchOnTheFakeServer(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	c := connection(t, fake.Kubeconfig(t), "")
	k := newTestConnector(io.Discard)

	res, err := k.Test(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	want := []connectors.TestLine{
		{State: connectors.TestPassed, Text: "Connected to Kubernetes v1.31.2 with the context fake."},
		{State: connectors.TestPassed, Text: "Nodes: the tool can list them."},
		{State: connectors.TestPassed, Text: "Persistent volumes: the tool can list them."},
	}
	if !slices.Equal(res.Lines, want) {
		t.Fatalf("lines: got %+v, want %+v", res.Lines, want)
	}

	dir := t.TempDir()
	out, err := k.Fetch(context.Background(), c, connectors.FetchRequest{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 1 || out.Files[0].Kind != domain.KindInventory || out.Files[0].Rows != 9 {
		t.Fatalf("files: got %+v", out.Files)
	}
	if got := filepath.Base(out.Files[0].Path); got != "kubernetes-20261107T1000Z.inventory.csv.gz" {
		t.Errorf("file name: got %s", got)
	}
	golden, err := os.ReadFile("testdata/inventory.csv")
	if err != nil {
		t.Fatal(err)
	}
	if got := readGzip(t, out.Files[0].Path); got != string(golden) {
		t.Errorf("inventory file differs from testdata/inventory.csv:\n%s", got)
	}

	var pages []string
	for _, r := range fake.Requests() {
		if r.Path == "/api/v1/nodes" && r.Query.Get("limit") == "500" {
			pages = append(pages, r.Query.Get("continue"))
		}
		if r.Query.Has("watch") {
			t.Errorf("request with watch: %+v", r)
		}
	}
	if !slices.Equal(pages, []string{"", "nodes-2"}) {
		t.Errorf("node pages: got %q", pages)
	}
	if got := operationsOf(fake.Requests(), ""); !slices.Equal(got, k.AllowedOperations()) {
		t.Errorf("recorded operations %v differ from AllowedOperations %v", got, k.AllowedOperations())
	}
}

// A cluster behind a proxy such as Rancher has a server address with a path.
func TestServerWithAPath(t *testing.T) {
	const base = "/k8s/clusters/c-1"
	fake := fakes.NewKubernetes(t)
	fake.SetPrefix(base + "/")
	c := connection(t, fake.Kubeconfig(t), "")
	k := newTestConnector(io.Discard)
	res, err := k.Test(context.Background(), c)
	if err != nil || !res.Ready() {
		t.Fatalf("test: got %+v, %v", res, err)
	}
	out, err := k.Fetch(context.Background(), c, connectors.FetchRequest{Dir: t.TempDir()})
	if err != nil || len(out.Files) != 1 || out.Files[0].Rows != 9 {
		t.Fatalf("fetch: got %+v, %v", out, err)
	}
	for _, r := range fake.Requests() {
		if !strings.HasPrefix(r.Path, base+"/") {
			t.Errorf("request without the path of the server: %s", r.Path)
		}
	}
	if got := operationsOf(fake.Requests(), base); !slices.Equal(got, k.AllowedOperations()) {
		t.Errorf("recorded operations %v differ from AllowedOperations %v", got, k.AllowedOperations())
	}
}

func TestIgnoresTheProxyEnvironment(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	t.Setenv("HTTPS_PROXY", "http://proxy.example.com:3128")
	t.Setenv("HTTP_PROXY", "http://proxy.example.com:3128")
	cfg, err := ParseConfig(connection(t, fake.Kubeconfig(t), "").Config)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := loadCluster(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rc := newTestConnector(io.Discard).restConfig(cl, "c1")
	req, err := http.NewRequest(http.MethodGet, "https://cluster.example.com/api/v1/nodes", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Proxy == nil {
		t.Fatal("the config uses the proxy of the environment")
	}
	if u, err := rc.Proxy(req); u != nil || err != nil {
		t.Errorf("got the proxy %v, %v", u, err)
	}
}

// client-go sends a GET again after a connection reset or an EOF. The retry transport already made 3 tries.
func TestClosedConnectionGivesThreeTries(t *testing.T) {
	var mu sync.Mutex
	tries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tries++
		mu.Unlock()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer srv.Close()
	p := filepath.Join(t.TempDir(), "kubeconfig")
	kubeconfig := "apiVersion: v1\nkind: Config\ncurrent-context: local\nclusters:\n- name: local\n  cluster:\n    server: " + srv.URL +
		"\nusers:\n- name: local\n  user:\n    token: t\ncontexts:\n- name: local\n  context:\n    cluster: local\n    user: local\n"
	if err := os.WriteFile(p, []byte(kubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := newTestConnector(io.Discard).Test(context.Background(), connection(t, p, ""))
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(srv.URL, "http://")
	want := connectors.TestLine{State: connectors.TestFailed, Text: "Nothing answers at " + host + ".", Fix: "Start the cluster, or check the server address of the context. Then test again."}
	if !slices.Equal(res.Lines, []connectors.TestLine{want}) {
		t.Errorf("got %+v, want %+v", res.Lines, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if tries != 3 {
		t.Errorf("want 3 tries, got %d", tries)
	}
}

func TestForbiddenType(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	fake.Forbid("/api/v1/persistentvolumes")
	c := connection(t, fake.Kubeconfig(t), "")
	k := newTestConnector(io.Discard)

	res, err := k.Test(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	last := res.Lines[len(res.Lines)-1]
	want := connectors.TestLine{State: connectors.TestFailed, Text: "Persistent volumes: no access (403).", Fix: "Give this user the read role of the policy. Settings shows the policy of this connection."}
	if last != want || res.Ready() {
		t.Errorf("got %+v, want %+v", res.Lines, want)
	}

	_, err = k.Fetch(context.Background(), c, connectors.FetchRequest{Dir: t.TempDir()})
	if e, ok := domain.AsError(err); !ok || e.Detail != want.Text || e.Fix != want.Fix {
		t.Errorf("fetch error: got %v", err)
	}
}

func TestKubeconfigChecks(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	path := fake.Kubeconfig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KUBECONFIG", "")
	missing := filepath.Join(t.TempDir(), "none")

	tests := []struct {
		name, kubeconfig, context string
		text, fix                 string
	}{
		{"missing file", missing, "", "No kubeconfig at " + missing + ".", "Enter the path of your kubeconfig file."},
		{"missing default file", "", "", "No kubeconfig at ~/.kube/config.", "Enter the path of your kubeconfig file."},
		{"unknown context", path, "prod", "The kubeconfig has no context with this name.", "Use one of these contexts: fake, insecure, login, proxy, remote-http, staging."},
		{"insecure", path, "insecure", "The kubeconfig skips the certificate check for this cluster.", "Add the CA of the cluster to the kubeconfig. Then remove insecure-skip-tls-verify."},
		{"proxy", path, "proxy", "The kubeconfig sends the requests through a proxy.", "Use a context with no proxy-url."},
		{"http not local", path, "remote-http", "The cluster address uses http.", "Use the https address of the cluster."},
		{"login command", path, "login", "The login command of the kubeconfig failed.", "Run kubectl get nodes in a terminal to get new credentials. Then test again."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := connection(t, tt.kubeconfig, tt.context)
			k := newTestConnector(io.Discard)
			want := connectors.TestLine{State: connectors.TestFailed, Text: tt.text, Fix: tt.fix}
			res, err := k.Test(context.Background(), c)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(res.Lines, []connectors.TestLine{want}) {
				t.Errorf("test: got %+v, want %+v", res.Lines, want)
			}
			_, err = k.Fetch(context.Background(), c, connectors.FetchRequest{Dir: t.TempDir()})
			if e, ok := domain.AsError(err); !ok || e.Detail != tt.text || e.Fix != tt.fix {
				t.Errorf("fetch: got %v", err)
			}
		})
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("the fake server got %d requests", n)
	}
}

func TestKubeconfigFromEnvironment(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	t.Setenv("KUBECONFIG", fake.Kubeconfig(t))
	res, err := newTestConnector(io.Discard).Test(context.Background(), connection(t, "", "staging"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ready() || res.Lines[0].Text != "Connected to Kubernetes v1.31.2 with the context staging." {
		t.Errorf("got %+v", res.Lines)
	}
}

func TestGuardBlocksOtherOperations(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	var logs bytes.Buffer
	k := newTestConnector(&logs)
	cfg, err := ParseConfig(connection(t, fake.Kubeconfig(t), "").Config)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := loadCluster(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := k.clients(cl, "c1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	calls := map[string]func() error{
		"delete pod":   func() error { return cs.core.Pods("x").Delete(ctx, "x", metav1.DeleteOptions{}) },
		"delete node":  func() error { return cs.core.Nodes().Delete(ctx, "x", metav1.DeleteOptions{}) },
		"watch nodes":  func() error { _, err := cs.core.Nodes().Watch(ctx, metav1.ListOptions{}); return err },
		"get node":     func() error { _, err := cs.core.Nodes().Get(ctx, "x", metav1.GetOptions{}); return err },
		"list pods":    func() error { _, err := cs.core.Pods("").List(ctx, metav1.ListOptions{}); return err },
		"list secrets": func() error { _, err := cs.core.Secrets("default").List(ctx, metav1.ListOptions{}); return err },
		"post nodes":   func() error { return cs.rest.Post().AbsPath("/api/v1/nodes").Do(ctx).Error() },
		"put nodes":    func() error { return cs.rest.Put().AbsPath("/api/v1/nodes").Do(ctx).Error() },
		"patch nodes": func() error {
			return cs.rest.Patch("application/merge-patch+json").AbsPath("/api/v1/nodes").Do(ctx).Error()
		},
		"delete nodes":  func() error { return cs.rest.Delete().AbsPath("/api/v1/nodes").Do(ctx).Error() },
		"status config": func() error { return cs.rest.Get().AbsPath("/api/v1/status/config").Do(ctx).Error() },
		"slash at end":  func() error { return cs.rest.Get().AbsPath("/api/v1/nodes/").Do(ctx).Error() },
	}
	for name, call := range calls {
		err := call()
		if !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s: want ErrBlocked, got %v", name, err)
		}
		e, ok := domain.AsError(problem(ctx, err, cl.host, "Nodes"))
		if !ok || e.Detail != "The tool blocked a request that this connection does not need." || e.Fix != "Report this problem. The tool has an error in the Kubernetes connection." {
			t.Errorf("%s: problem text: got %v", name, e)
		}
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("the fake server got %d requests", n)
	}
	if n := strings.Count(logs.String(), "operation blocked"); n != len(calls) {
		t.Errorf("want %d log entries, got %d", len(calls), n)
	}
	if strings.Contains(logs.String(), "watch=") || strings.Contains(logs.String(), "fake-token") {
		t.Errorf("a log entry has the query string or the token: %s", logs.String())
	}
}

func TestObjectLimit(t *testing.T) {
	page := make([]int, pageSize)
	pages := 0
	_, err := listAll(context.Background(), "nodes", func(o metav1.ListOptions) ([]int, string, error) {
		pages++
		return page, fmt.Sprint(pages), nil
	})
	e, ok := domain.AsError(err)
	if !ok || e.Detail != "The cluster has more than 100,000 nodes." {
		t.Fatalf("got %v", err)
	}
	if pages != maxObjects/pageSize+1 {
		t.Errorf("pages: got %d", pages)
	}
}

func TestFetchStopsWhenCanceled(t *testing.T) {
	fake := fakes.NewKubernetes(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newTestConnector(io.Discard).Fetch(ctx, connection(t, fake.Kubeconfig(t), ""), connectors.FetchRequest{Dir: t.TempDir()})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

// The rules of docs/permissions/kubernetes.yaml equal AllowedOperations, with no rule for GET /version (section 5.9.11).
func TestPolicyMatchesAllowedOperations(t *testing.T) {
	f, err := os.Open("../../../docs/permissions/kubernetes.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	type rule struct {
		APIGroups []string `yaml:"apiGroups"`
		Resources []string `yaml:"resources"`
		Verbs     []string `yaml:"verbs"`
	}
	type document struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Rules    []rule                        `yaml:"rules"`
		RoleRef  struct{ Kind, Name string }   `yaml:"roleRef"`
		Subjects []struct{ Kind, Name string } `yaml:"subjects"`
	}
	var policy []connectors.Operation
	var bound bool
	d := yaml.NewDecoder(f)
	for {
		var doc document
		if err := d.Decode(&doc); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		switch doc.Kind {
		case "ClusterRole":
			if doc.Metadata.Name != "ccd-reader" {
				t.Errorf("role name: got %s", doc.Metadata.Name)
			}
			for _, r := range doc.Rules {
				if !slices.Equal(r.APIGroups, []string{""}) || !slices.Equal(r.Verbs, []string{"list"}) {
					t.Errorf("rule with other groups or verbs: %+v", r)
				}
				for _, res := range r.Resources {
					policy = append(policy, connectors.Operation{Method: http.MethodGet, Path: "/api/v1/" + res})
				}
			}
		case "ClusterRoleBinding":
			bound = doc.RoleRef.Kind == "ClusterRole" && doc.RoleRef.Name == "ccd-reader" &&
				len(doc.Subjects) == 1 && doc.Subjects[0].Kind == "Group" && doc.Subjects[0].Name == "ccd-readers"
		default:
			t.Errorf("unexpected kind %s", doc.Kind)
		}
	}
	if !bound {
		t.Error("no ClusterRoleBinding of ccd-reader to the group ccd-readers")
	}
	var want []connectors.Operation
	for _, op := range newConnector(slog.Default()).AllowedOperations() {
		if op.Path != "<base>/version" {
			want = append(want, connectors.Operation{Method: op.Method, Path: strings.TrimPrefix(op.Path, "<base>")})
		}
	}
	if !slices.Equal(policy, want) {
		t.Errorf("policy %v differs from AllowedOperations %v", policy, want)
	}
}

func TestDescribe(t *testing.T) {
	cfg, ok := New(slog.Default()).(connectors.Configurable)
	if !ok {
		t.Fatal("the connector does not implement Configurable")
	}
	if d := cfg.Describe(); !d.LocalOnly || d.DefaultIntervalHours != 24 {
		t.Errorf("got %+v", d)
	}
	if got := cfg.Target(json.RawMessage(`{"kubeconfig":"","context":"prod-eks"}`)); got != "Context prod-eks" {
		t.Errorf("target: got %q", got)
	}
	path := fakes.NewKubernetes(t).Kubeconfig(t)
	if got := cfg.Target(json.RawMessage(`{"kubeconfig":` + strconv.Quote(path) + `,"context":""}`)); got != "Context fake" {
		t.Errorf("target of the current context: got %q", got)
	}
	missing := filepath.Join(t.TempDir(), "none")
	if got := cfg.Target(json.RawMessage(`{"kubeconfig":` + strconv.Quote(missing) + `,"context":""}`)); got != "Current context" {
		t.Errorf("target with no kubeconfig: got %q", got)
	}
	if errs := cfg.Check(json.RawMessage(`{"kubeconfig":"","context":""}`)); errs != nil {
		t.Errorf("check: got %+v", errs)
	}
}
