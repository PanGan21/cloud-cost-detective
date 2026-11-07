package fakes

import (
	"embed"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

//go:embed testdata/kubernetes
var kubernetesData embed.FS

// KubernetesRequest is one request that the fake Kubernetes API server received.
type KubernetesRequest struct {
	Method, Path string
	Query        url.Values
}

// Kubernetes is a fake Kubernetes API server (section 10.4, item 13). It answers
// GET /version, GET /api/v1/nodes, and GET /api/v1/persistentvolumes from golden
// JSON files, with pages and continue tokens, and records each request.
type Kubernetes struct {
	Server *httptest.Server

	mu        sync.Mutex
	requests  []KubernetesRequest
	forbidden map[string]bool
	prefix    string
}

// NewKubernetes starts the fake server. The test stops it at its end.
func NewKubernetes(t testing.TB) *Kubernetes {
	k := &Kubernetes{forbidden: map[string]bool{}}
	// A TLS server, because client-go sends credentials and runs login commands only over https.
	k.Server = httptest.NewTLSServer(http.HandlerFunc(k.serve))
	t.Cleanup(k.Server.Close)
	return k
}

// Forbid makes the server answer 403 for a path, for example /api/v1/persistentvolumes.
func (k *Kubernetes) Forbid(path string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forbidden[path] = true
}

// SetPrefix makes the server answer only under a path, for example /k8s/clusters/c-1, as a cluster
// behind a proxy such as Rancher. A slash at the end is only in the kubeconfig. Call it before Kubeconfig.
// The recorded paths have the prefix.
func (k *Kubernetes) SetPrefix(p string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.prefix = p
}

// Requests returns the recorded requests.
func (k *Kubernetes) Requests() []KubernetesRequest {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]KubernetesRequest(nil), k.requests...)
}

// Kubeconfig writes the golden kubeconfig with the address of the server and returns its path.
// Its current context is "fake". The other contexts are "staging", "login" (a login command
// that fails), "insecure" (insecure-skip-tls-verify), "proxy" (proxy-url), and "remote-http".
func (k *Kubernetes) Kubeconfig(t testing.TB) string {
	b, err := kubernetesData.ReadFile("testdata/kubernetes/kubeconfig.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "kubeconfig")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.Server.Certificate().Raw})
	k.mu.Lock()
	server := k.Server.URL + k.prefix
	k.mu.Unlock()
	r := strings.NewReplacer("SERVER", server, "CA_DATA", base64.StdEncoding.EncodeToString(ca))
	if err := os.WriteFile(p, []byte(r.Replace(string(b))), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func (k *Kubernetes) serve(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	k.requests = append(k.requests, KubernetesRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()})
	p, under := strings.CutPrefix(r.URL.Path, strings.TrimSuffix(k.prefix, "/"))
	forbidden := k.forbidden[p]
	k.mu.Unlock()

	if !under {
		kubernetesStatus(w, http.StatusNotFound, "NotFound")
		return
	}
	if forbidden {
		kubernetesStatus(w, http.StatusForbidden, "Forbidden")
		return
	}
	var name string
	switch p {
	case "/version":
		name = "version"
	case "/api/v1/nodes":
		name = "nodes"
	case "/api/v1/persistentvolumes":
		name = "persistentvolumes"
	default:
		kubernetesStatus(w, http.StatusNotFound, "NotFound")
		return
	}
	// The continue token of a page is the name of the next file, for example "nodes-2".
	if c := r.URL.Query().Get("continue"); c != "" {
		name = c
	}
	b, err := kubernetesData.ReadFile("testdata/kubernetes/" + name + ".json")
	if err != nil || r.Method != http.MethodGet {
		kubernetesStatus(w, http.StatusNotFound, "NotFound")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func kubernetesStatus(w http.ResponseWriter, code int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","reason":%q,"code":%d}`, reason, code)
}
