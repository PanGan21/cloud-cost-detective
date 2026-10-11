//go:build e2e

package e2e

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestAccessToken(t *testing.T) {
	s := startServer(t)
	cases := []struct {
		name   string
		header map[string]string
	}{
		{"no token", nil},
		{"wrong bearer token", map[string]string{"Authorization": "Bearer wrong"}},
		{"wrong cookie", map[string]string{"Cookie": "ccd_token=wrong"}},
		{"token in a query parameter", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := "/api/v1/workspace"
			if c.name == "token in a query parameter" {
				path += "?token=" + s.token
			}
			r := s.send(http.MethodGet, path, nil, c.header)
			if r.status != http.StatusUnauthorized {
				t.Fatalf("GET %s with %v: status %d, want 401; answer %s", path, c.header, r.status, r.body)
			}
			if ct := r.header.Get("Content-Type"); ct != "application/problem+json" {
				t.Errorf("Content-Type %q, want application/problem+json", ct)
			}
			p := obj(decode(t, r.body).(map[string]any))
			if p.str("detail") == "" || p.str("fix") == "" {
				t.Errorf("the problem has no detail or fix: %s", r.body)
			}
		})
	}
	if r := s.api(http.MethodGet, "/workspace", nil); r.status != http.StatusOK {
		t.Fatalf("GET /workspace with the token: status %d; answer %s", r.status, r.body)
	}
	if r := s.send(http.MethodGet, "/api/v1/workspace", nil, map[string]string{"Cookie": "ccd_token=" + s.token}); r.status != http.StatusOK {
		t.Fatalf("GET /workspace with the token cookie: status %d; answer %s", r.status, r.body)
	}
}

func TestHostValidation(t *testing.T) {
	s := startServer(t)
	auth := "Bearer " + s.token
	port := strings.TrimPrefix(s.host, "127.0.0.1:")
	for _, host := range []string{"evil.example:" + port, "evil.example", "127.0.0.1:1", "localhost.evil.example:" + port} {
		for _, path := range []string{"/api/v1/workspace", "/"} {
			r := s.send(http.MethodGet, path, nil, map[string]string{"Host": host, "Authorization": auth})
			if r.status != http.StatusForbidden {
				t.Errorf("GET %s with Host %q: status %d, want 403; answer %s", path, host, r.status, r.body)
			}
		}
	}
	if r := s.send(http.MethodGet, "/api/v1/workspace", nil, map[string]string{"Host": "localhost:" + port, "Authorization": auth}); r.status != http.StatusOK {
		t.Errorf("GET /api/v1/workspace with Host localhost:%s: status %d, want 200; answer %s", port, r.status, r.body)
	}
}

func TestNoCORSHeaders(t *testing.T) {
	s := startServer(t)
	origin := "http://evil.example"
	requests := []struct {
		method, path string
		header       map[string]string
	}{
		{http.MethodGet, "/api/v1/workspace", map[string]string{"Origin": origin, "Authorization": "Bearer " + s.token}},
		{http.MethodGet, "/api/v1/workspace", map[string]string{"Origin": origin}},
		{http.MethodOptions, "/api/v1/query/summary", map[string]string{
			"Origin": origin, "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "authorization, content-type",
		}},
		{http.MethodOptions, "/api/v1/query/summary", map[string]string{"Origin": origin, "Authorization": "Bearer " + s.token, "Access-Control-Request-Method": "POST"}},
		{http.MethodGet, "/", map[string]string{"Origin": origin}},
	}
	for _, req := range requests {
		r := s.send(req.method, req.path, nil, req.header)
		for name := range r.header {
			if strings.HasPrefix(strings.ToLower(name), "access-control-") {
				t.Errorf("%s %s with Origin %s: the answer has the CORS header %s: %v", req.method, req.path, origin, name, r.header[name])
			}
		}
	}
}

func TestTokenLinkSetsCookie(t *testing.T) {
	s := startServer(t)
	r := s.send(http.MethodGet, "/?token="+s.token, nil, nil)
	if r.status != http.StatusSeeOther {
		t.Fatalf("GET /?token=...: status %d, want 303; answer %s", r.status, r.body)
	}
	if loc := r.header.Get("Location"); strings.Contains(loc, "token") {
		t.Errorf("the redirect keeps the token in the URL: %s", loc)
	}
	cookie := r.header.Get("Set-Cookie")
	for _, want := range []string{"ccd_token=" + s.token, "HttpOnly", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(cookie, want) {
			t.Errorf("Set-Cookie %q has no %q", cookie, want)
		}
	}
	if r := s.send(http.MethodGet, "/?token=wrong", nil, nil); r.status != http.StatusUnauthorized {
		t.Errorf("GET /?token=wrong: status %d, want 401", r.status)
	}
}

var assetRef = regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
var cssURL = regexp.MustCompile(`url\(([^)]+)\)`)

func TestUIServedFromTheExecutable(t *testing.T) {
	s := startServer(t)
	index := s.send(http.MethodGet, "/", nil, nil)
	if index.status != http.StatusOK || !strings.HasPrefix(index.header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET /: status %d, Content-Type %q", index.status, index.header.Get("Content-Type"))
	}
	html := string(index.body)
	if !strings.Contains(html, `<div id="root">`) || strings.Contains(html, "not in this build") {
		t.Fatalf("GET / does not serve the built app:\n%s", html)
	}
	refs := assetRef.FindAllStringSubmatch(html, -1)
	if len(refs) < 2 {
		t.Fatalf("index.html refers to %d assets, want the script and the style sheet:\n%s", len(refs), html)
	}
	wantTypes := map[string]string{".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2"}
	for _, ref := range refs {
		body := checkAsset(t, s, ref[1], wantTypes)
		if strings.HasSuffix(ref[1], ".css") {
			for _, u := range cssURL.FindAllStringSubmatch(string(body), -1) {
				p := strings.Trim(u[1], `"'`)
				if strings.HasPrefix(p, "data:") {
					continue
				}
				resolved, err := url.Parse(ref[1])
				if err != nil {
					t.Fatal(err)
				}
				rel, err := resolved.Parse(p)
				if err != nil {
					t.Fatalf("CSS URL %q: %v", p, err)
				}
				checkAsset(t, s, rel.Path, wantTypes)
			}
		}
	}
	route := s.send(http.MethodGet, "/explore", nil, nil)
	if route.status != http.StatusOK || string(route.body) != html {
		t.Errorf("GET /explore: status %d, want 200 with index.html", route.status)
	}
}

func checkAsset(t *testing.T, s *server, path string, wantTypes map[string]string) []byte {
	t.Helper()
	r := s.send(http.MethodGet, path, nil, nil)
	if r.status != http.StatusOK || len(r.body) == 0 {
		t.Errorf("GET %s: status %d, %d bytes", path, r.status, len(r.body))
		return nil
	}
	for ext, want := range wantTypes {
		if strings.HasSuffix(path, ext) && !strings.HasPrefix(r.header.Get("Content-Type"), want) {
			t.Errorf("GET %s: Content-Type %q, want %s", path, r.header.Get("Content-Type"), want)
		}
	}
	return r.body
}
