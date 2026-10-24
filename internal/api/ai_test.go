package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

func TestAIEndpointsWhenAIIsOff(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	var status AssistantStatus
	s.json(t, http.MethodGet, Prefix+"/ai/status", nil, http.StatusOK, &status)
	if status.Ready || status.Mode != "not_tested" || status.Reason == "" {
		t.Fatalf("got %+v", status)
	}
	var settings AssistantSettingsResponse
	s.json(t, http.MethodGet, Prefix+"/ai/settings", nil, http.StatusOK, &settings)
	// A read-modify-write sends the read-only fields back, and PUT ignores them.
	var raw map[string]any
	s.json(t, http.MethodGet, Prefix+"/ai/settings", nil, http.StatusOK, &raw)
	raw["model"] = "m"
	s.json(t, http.MethodPut, Prefix+"/ai/settings", raw, http.StatusOK, nil)
	settings.Endpoint = "http://api.example.com/v1"
	body, _ := json.Marshal(settings.AssistantSettings)
	p := decodeProblem(t, s.do(t, http.MethodPut, Prefix+"/ai/settings", "application/json", bytes.NewReader(body)), http.StatusUnprocessableEntity)
	if !strings.Contains(p.Fix, "https") {
		t.Fatalf("got %+v", p)
	}
	p = decodeProblem(t, s.do(t, http.MethodPost, Prefix+"/ai/conversations", "application/json", strings.NewReader("{}")), http.StatusConflict)
	if p.Type != "ai-not-ready" {
		t.Fatalf("got type %q", p.Type)
	}
	key := strings.NewReader(`{"key":"sk-secret"}`)
	rec := s.do(t, http.MethodPut, Prefix+"/ai/key", "application/json", key)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "sk-secret") {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(s.store.Dir() + "/" + secrets.FileName); err != nil {
		t.Fatal(err)
	}
	decodeProblem(t, s.do(t, http.MethodPost, Prefix+"/ai/log/restore", "", nil), http.StatusConflict)
	// An error never repeats the key.
	long := strings.Repeat("sk", 2100)
	rec = s.do(t, http.MethodPut, Prefix+"/ai/key", "application/json", strings.NewReader(`{"key":"`+long+`"}`))
	if rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Body.String(), long[:50]) {
		t.Fatalf("got %d: %.200s", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"key":987654321}`, `{"key":"sk-a","extra":"sk-b"}`, `{"key":"sk-cut`, `"sk-bare"`, `["sk-list"]`, `{"key":["sk-x"]}`} {
		rec = s.do(t, http.MethodPut, Prefix+"/ai/key", "application/json", strings.NewReader(body))
		if rec.Code < 400 || strings.Contains(rec.Body.String(), "sk-") || strings.Contains(rec.Body.String(), "987654321") {
			t.Fatalf("%s: got %d: %s", body, rec.Code, rec.Body)
		}
	}
}
