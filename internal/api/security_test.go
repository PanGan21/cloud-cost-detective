package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestExpiredTokenSaysToOpenTheNewAddress(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("app")}}, true)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/workspace", nil)
	req.Host = testHost
	req.Header.Set("Authorization", "Bearer old-token")
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	p := decodeProblem(t, rec, http.StatusUnauthorized)
	if p.Detail != "This link has expired." || p.Fix != "Open the address that ccd start printed in the terminal." {
		t.Fatalf("got %q %q", p.Detail, p.Fix)
	}
	if text := p.Detail + p.Fix; strings.Contains(text, "server.json") || strings.Contains(text, "Bearer") {
		t.Fatalf("the problem names internals: %q", text)
	}
}

func TestWrongTokenInURLGetsAPageForTheBrowser(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("app")}}, true)
	for accept, wantType := range map[string]string{
		"text/html,application/xhtml+xml,*/*;q=0.8": "text/html",
		"*/*": "text/plain",
	} {
		req := httptest.NewRequest(http.MethodGet, "/?token=old-token", nil)
		req.Host = testHost
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("Accept %q: got status %d", accept, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, wantType) {
			t.Errorf("Accept %q: got content type %q, want %s", accept, ct, wantType)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "This link has expired") || !strings.Contains(body, "Open the address that ccd start printed in the terminal.") {
			t.Errorf("Accept %q: got body %q", accept, body)
		}
		if wantType == "text/html" && (!strings.Contains(body, "<h1>This link has expired</h1>") ||
			!strings.Contains(body, "<title>This link has expired – Cloud Cost Detective</title>")) {
			t.Errorf("the page heading is not the short title: %q", body)
		}
	}
}

func TestWrongHostPageEscapesTheHostName(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("app")}}, true)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "<b>evil</b>:8740"
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "<b>evil") {
		t.Fatalf("got %d %q", rec.Code, rec.Body)
	}
}
