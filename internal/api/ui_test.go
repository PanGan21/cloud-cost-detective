package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestUIAssetsAreCompressedAndKept(t *testing.T) {
	ui := fstest.MapFS{
		"index.html":            {Data: []byte("<html>app</html>")},
		"assets/app-1a2b.js":    {Data: []byte("console.log(1)")},
		"assets/font-1a2.woff2": {Data: []byte("font")},
	}
	s := newTestServer(t, ui, true)
	send := func(method, path, encoding string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Host = testHost
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("Accept-Encoding", encoding)
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		return rec
	}
	get := func(path, encoding string) *httptest.ResponseRecorder { return send(http.MethodGet, path, encoding) }

	rec := get("/assets/app-1a2b.js", "gzip, br")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("got %d with encoding %q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("got Cache-Control %q", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Errorf("got Content-Type %q", got)
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(zr)
	if err != nil || string(body) != "console.log(1)" {
		t.Fatalf("got %q, %v", body, err)
	}

	if rec := get("/assets/app-1a2b.js", ""); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "console.log(1)" {
		t.Errorf("without gzip: got encoding %q and body %q", rec.Header().Get("Content-Encoding"), rec.Body)
	}
	if rec := get("/assets/font-1a2.woff2", "gzip"); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "font" {
		t.Errorf("font: got encoding %q and body %q", rec.Header().Get("Content-Encoding"), rec.Body)
	}
	if rec := get("/findings", "gzip"); rec.Header().Get("Cache-Control") != "no-cache" || rec.Body.String() != "<html>app</html>" {
		t.Errorf("index: got Cache-Control %q and body %q", rec.Header().Get("Cache-Control"), rec.Body)
	}

	head := send(http.MethodHead, "/assets/app-1a2b.js", "gzip")
	if head.Code != http.StatusOK || head.Header().Get("Content-Encoding") != "gzip" || head.Body.Len() != 0 {
		t.Errorf("HEAD: got %d with encoding %q and %d body bytes", head.Code, head.Header().Get("Content-Encoding"), head.Body.Len())
	}
	for _, path := range []string{"/assets/app-old.js", "/assets/", "/favicon.ico"} {
		if rec := get(path, "gzip"); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", path, rec.Code)
		}
	}
}

func TestUnknownAPIPathIsANotFoundProblem(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}, true)
	for _, target := range []string{"/api/findings", "/api", "/api/v2/workspace", "/api/v1/nope"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req := httptest.NewRequest(method, target, nil)
			req.Host = testHost
			req.Header.Set("Authorization", "Bearer "+testToken)
			rec := httptest.NewRecorder()
			s.h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" || strings.Contains(rec.Body.String(), "<html>") ||
				strings.Contains(rec.Body.String(), `has the path`) {
				t.Errorf("%s %s: got %d %q: %s", method, target, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
			}
		}
	}
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/findings", nil)
	req.Host = testHost
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Errorf("a wrong method: got %d %q: %s", rec.Code, rec.Header().Get("Allow"), rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/apis", nil)
	req.Host = testHost
	rec = httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html>app</html>") {
		t.Errorf("a UI route that starts with api is not the app: got %d", rec.Code)
	}
}

func TestRequestWithNoBodyIsAPlainProblem(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings", nil)
	req.Host = testHost
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"detail":"The request has no body."`) {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPeriodThatEndsBeforeItStartsHasAPlainText(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	for _, path := range []string{"/api/v1/query/trend", "/api/v1/query/summary"} {
		body := strings.NewReader(`{"period": {"from": "2026-10-31", "to": "2026-10-01"}, "granularity": "day"}`)
		req := httptest.NewRequest(http.MethodPost, path, body)
		req.Host = testHost
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"detail":"period.to must not be before period.from."`) {
			t.Errorf("%s: got %d: %s", path, rec.Code, rec.Body.String())
		}
	}
}
