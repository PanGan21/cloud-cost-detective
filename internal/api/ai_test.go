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
	// A read-modify-write also sends the read-only fields, and PUT ignores them.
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
	for _, c := range []struct{ body, detail string }{
		{`{"key":987654321}`, "key must be text."},
		{`{"key":"sk-a","extra":"sk-b"}`, "The request has a field that is not known."},
		{`{"key":"x","sk-SECRETFIELD":1}`, "The request has a field that is not known."},
		{`{"key":"sk-cut`, "The request body is not valid JSON."},
		{`{"key":"a"}sk-x`, "The request body is not valid JSON."},
		{`"sk-bare"`, "The request body must be a JSON object."},
		{`["sk-list"]`, "The request body must be a JSON object."},
		{`{"key":["sk-x"]}`, "key must be text."},
	} {
		rec = s.do(t, http.MethodPut, Prefix+"/ai/key", "application/json", strings.NewReader(c.body))
		if rec.Code < 400 || strings.Contains(rec.Body.String(), "sk-") || strings.Contains(rec.Body.String(), "SECRET") || strings.Contains(rec.Body.String(), "987654321") {
			t.Fatalf("%s: got %d: %s", c.body, rec.Code, rec.Body)
		}
		var p Problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Detail != c.detail {
			t.Fatalf("%s: got detail %q, want %q", c.body, p.Detail, c.detail)
		}
	}
	// An endpoint error never repeats the address, which can hold a key in any part.
	for _, endpoint := range []string{"api.example.com/v1?api_key=sk-LEAK1", "ftp://u:sk-LEAK2@h/v1", "http://example.com/v1/sk-LEAK3"} {
		settings.Endpoint = endpoint
		body, _ := json.Marshal(settings.AssistantSettings)
		rec = s.do(t, http.MethodPut, Prefix+"/ai/settings", "application/json", bytes.NewReader(body))
		if rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Body.String(), "LEAK") {
			t.Fatalf("%s: got %d: %s", endpoint, rec.Code, rec.Body)
		}
	}
}

// A request that is not valid says what is wrong with each field in plain words.
func TestValidationErrorsInPlainWords(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	var raw map[string]any
	s.json(t, http.MethodGet, Prefix+"/ai/settings", nil, http.StatusOK, &raw)
	raw["request_timeout_seconds"], raw["endpoint"] = 1, ""
	body, _ := json.Marshal(raw)
	p := decodeProblem(t, s.do(t, http.MethodPut, Prefix+"/ai/settings", "application/json", bytes.NewReader(body)), http.StatusUnprocessableEntity)
	for _, want := range []string{"endpoint must not be empty.", "request_timeout_seconds must be 5 or more."} {
		if !strings.Contains(p.Detail, want) {
			t.Fatalf("detail %q does not contain %q", p.Detail, want)
		}
	}
	if strings.Contains(p.Detail, "validation failed") || strings.Contains(p.Fix, "send the request again") {
		t.Fatalf("got %+v", p)
	}
	raw["request_timeout_seconds"], raw["endpoint"] = 120, "http://user:pw@127.0.0.1:11434/v1"
	body, _ = json.Marshal(raw)
	p = decodeProblem(t, s.do(t, http.MethodPut, Prefix+"/ai/settings", "application/json", bytes.NewReader(body)), http.StatusUnprocessableEntity)
	if p.Type != "ai-endpoint-invalid" || strings.Contains(p.Detail+p.Fix, "pw") {
		t.Fatalf("got %+v", p)
	}
}
