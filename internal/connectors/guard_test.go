package connectors

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGuardSendsOnlyAllowedOperations(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	var logs bytes.Buffer
	ops := []Operation{
		{http.MethodGet, "<base>/api/v1/query"},
		{http.MethodGet, "/v<version>/containers/<id>/stats"},
	}
	client := &http.Client{Transport: Guard(http.DefaultTransport, ops, host, "/prom", slog.New(slog.NewTextHandler(&logs, nil)), "prometheus", "c1")}
	id := strings.Repeat("a", 64)

	tests := []struct {
		method, path string
		ok           bool
	}{
		{http.MethodGet, "/prom/api/v1/query?query=up", true},
		{http.MethodGet, "/v1.47/containers/" + id + "/stats", true},
		{http.MethodPost, "/prom/api/v1/query", false},
		{http.MethodDelete, "/prom/api/v1/query", false},
		{http.MethodGet, "/api/v1/query", false},
		{http.MethodGet, "/prom/api/v1/query/", false},
		{http.MethodGet, "/prom/api/v1/../v1/query", false},
		{http.MethodGet, "/prom//api/v1/query", false},
		{http.MethodGet, "/prom/api%2Fv1/query", false},
		{http.MethodGet, "/prom/api/v1/query?watch=true", false},
		{http.MethodGet, "/prom/api/v1/status/config", false},
		{http.MethodGet, "/v2.0/containers/" + id + "/stats", false},
		{http.MethodGet, "/v1.47/containers/" + strings.Repeat("A", 64) + "/stats", false},
		{http.MethodGet, "/v1.47/containers/abc123abc123/stats", false},
		{http.MethodGet, "/v1.47/containers/" + id + "/logs", false},
	}
	for _, tt := range tests {
		got = nil
		req, err := http.NewRequest(tt.method, srv.URL+tt.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if res != nil {
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
		if tt.ok && (err != nil || len(got) != 1) {
			t.Errorf("%s %s: want sent, got err %v and %d requests", tt.method, tt.path, err, len(got))
		}
		if !tt.ok && (!errors.Is(err, ErrBlocked) || len(got) != 0) {
			t.Errorf("%s %s: want blocked, got err %v and %d requests", tt.method, tt.path, err, len(got))
		}
	}
	if strings.Contains(logs.String(), "query=") {
		t.Errorf("a log entry has the query string: %s", logs.String())
	}
	if n := strings.Count(logs.String(), "operation blocked"); n != 13 {
		t.Errorf("want 13 log entries, got %d", n)
	}
}

func TestGuardRejectsAnotherHost(t *testing.T) {
	client := &http.Client{Transport: Guard(http.DefaultTransport, []Operation{{http.MethodGet, "/version"}}, "docker", "", slog.New(slog.NewTextHandler(io.Discard, nil)), "docker", "c1")}
	_, err := client.Get("http://example.com/version")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("want ErrBlocked, got %v", err)
	}
}
