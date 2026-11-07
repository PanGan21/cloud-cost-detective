package httpclient

import (
	"context"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func newClient(t *testing.T, address, caFile string) *Client {
	t.Helper()
	u, err := ParseAddress("url", address)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Address: u, Auth: AuthNone, CAFile: caFile, Name: "Prometheus", Connector: "prometheus", ConnectionID: "c1",
		Operations:      []connectors.Operation{{Method: http.MethodGet, Path: "<base>/api/v1/query"}},
		BodyTooLargeFix: "The fix of the connector.", Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantError(t *testing.T, err error, text, fix string) {
	t.Helper()
	e, ok := domain.AsError(err)
	if !ok {
		t.Fatalf("want the error %q, got %v", text, err)
	}
	if e.Detail != text || e.Fix != fix {
		t.Errorf("want %q with the fix %q, got %q with the fix %q", text, fix, e.Detail, e.Fix)
	}
	if strings.Contains(e.Detail, "marker") {
		t.Errorf("the error shows the query: %s", e.Detail)
	}
}

var query = url.Values{"query": {"marker"}}

func TestNothingAnswers(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	address := srv.URL
	srv.Close()
	c := newClient(t, address, "")
	c.Retry.Waits = nil
	_, err := c.Get(context.Background(), "/api/v1/query", query)
	wantError(t, err, "Nothing answers at "+strings.TrimPrefix(address, "http://")+".",
		"Start the server, or start kubectl port-forward to it. Then test again.")
}

func TestRedirect(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Redirect(w, r, "/api/v1/query?moved=1", http.StatusFound)
	}))
	defer srv.Close()
	_, err := newClient(t, srv.URL, "").Get(context.Background(), "/api/v1/query", query)
	wantError(t, err, "The server sent a redirect to another address.", "Use the final address of the server.")
	if requests != 1 {
		t.Errorf("the client followed the redirect: %d requests", requests)
	}
}

func TestBodyTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1<<20)
		for range 101 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	_, err := newClient(t, srv.URL, "").Get(context.Background(), "/api/v1/query", query)
	wantError(t, err, "The server sent more than 100 MB in one answer.", "The fix of the connector.")
}

func TestCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "{}")
	}))
	defer srv.Close()
	_, err := newClient(t, srv.URL, "").Get(context.Background(), "/api/v1/query", query)
	wantError(t, err, "The certificate of 127.0.0.1 is not trusted.", "Add the CA file of the server.")

	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	body, err := newClient(t, srv.URL, ca).Get(context.Background(), "/api/v1/query", query)
	if err != nil || string(body) != "{}" {
		t.Errorf("with the CA file: want the body, got %q and %v", body, err)
	}
}

func TestCAFileWithNoCertificate(t *testing.T) {
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	u, _ := ParseAddress("url", "https://prom.example.com")
	_, err := New(Options{Address: u, CAFile: ca})
	wantError(t, err, "The CA file has no PEM certificate.", "Use a PEM file with one or more CA certificates.")
}

func TestBlockedRequest(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := newClient(t, srv.URL, "").Get(context.Background(), "/api/v1/status/config", query)
	wantError(t, err, "The tool blocked a request that this connection does not need.",
		"Report this problem. The tool has an error in the Prometheus connection.")
}

func TestOtherStatus(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := newClient(t, srv.URL, "").Get(context.Background(), "/api/v1/query", query)
	wantError(t, err, "The server rejected the request (404).", "Check the address of the server.")
	if Status(err) != http.StatusNotFound {
		t.Errorf("want the status 404, got %d", Status(err))
	}
}

func TestParseAddress(t *testing.T) {
	tests := []struct{ address, want string }{
		{"http://127.0.0.1:9090", ""},
		{"http://localhost:9090/prometheus", ""},
		{"http://[::1]:9090", ""},
		{"https://prom.example.com", ""},
		{"ftp://127.0.0.1", "url must be an http or https address, for example http://127.0.0.1:9090."},
		{"127.0.0.1:9090", "url must be an http or https address, for example http://127.0.0.1:9090."},
		{"https://user:pass@prom.example.com", "url must not contain a user name or a password."},
		{"https://prom.example.com/?token=x", "url must not contain a query or a fragment."},
		{"https://prom.example.com/#x", "url must not contain a query or a fragment."},
		{"http://prom.example.com", "url must use https for a server that is not on this computer. " + LocalFix},
	}
	for _, tt := range tests {
		_, err := ParseAddress("url", tt.address)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != tt.want {
			t.Errorf("%s: want %q, got %q", tt.address, tt.want, got)
		}
	}
}

func TestIgnoresTheProxyEnvironment(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.example.com:3128")
	t.Setenv("HTTP_PROXY", "http://proxy.example.com:3128")
	c := newClient(t, "https://prometheus.example.com", "")
	if tr, ok := c.Retry.Next.(*http.Transport); !ok || tr.Proxy != nil {
		t.Errorf("the transport uses a proxy")
	}
}
