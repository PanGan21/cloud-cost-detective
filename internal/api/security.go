package api

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// The server makes a new access token at each start, so an old link or
// cookie stops working. A link shared to another browser has no token at all.
// The user needs the new address only. The UI uses the same words.
const (
	expiredDetail = "No access to this app."
	expiredFix    = "Open this app from the address that ccd start printed."
)

// TokenCookie is the cookie that holds the access token in the browser.
const TokenCookie = "ccd_token"

// tokenParam is the query parameter of the start URL that carries the access token.
const tokenParam = "token"

// Access holds the rules of section 10.1: the access token and the Host
// header values that the server accepts.
type Access struct {
	Token string
	Hosts []string
}

// secure checks the Host header of each request and the access token of
// each API request. A UI request with the token in the URL gets the token
// as an HttpOnly cookie. It also gets a redirect to the same URL without the token.
// The server sends no CORS headers, so other web origins cannot read answers.
func secure(next http.Handler, access Access) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		isAPI := r.URL.Path == Prefix || strings.HasPrefix(r.URL.Path, Prefix+"/")
		if !slices.Contains(access.Hosts, r.Host) {
			deny(w, r, isAPI, NewProblem(http.StatusForbidden, "The server does not accept the host name "+strconv.Quote(r.Host)+".",
				"Open the address that ccd start printed, for example http://127.0.0.1:8740."))
			return
		}
		if isAPI {
			if !hasToken(r, access.Token) {
				deny(w, r, true, NewProblem(http.StatusUnauthorized, expiredDetail, expiredFix))
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if token := r.URL.Query().Get(tokenParam); token != "" {
			if !sameToken(token, access.Token) {
				deny(w, r, false, NewProblem(http.StatusUnauthorized, expiredDetail, expiredFix))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: TokenCookie, Value: access.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			u := *r.URL
			q := u.Query()
			q.Del(tokenParam)
			u.RawQuery = q.Encode()
			http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hasToken(r *http.Request, token string) bool {
	if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return sameToken(strings.TrimSpace(bearer), token)
	}
	c, err := r.Cookie(TokenCookie)
	return err == nil && sameToken(c.Value, token)
}

func sameToken(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// deniedPage shows a refusal in the browser with the colors of the UI, in the light and the dark theme.
const deniedPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%[1]s – Cloud Cost Detective</title>
<style>
:root { color-scheme: light dark; --paper: #f5f6f8; --sheet: #ffffff; --ink: #1c2433; --graphite: #5b6475; --rule: #dce0e6; }
@media (prefers-color-scheme: dark) { :root { --paper: #151a22; --sheet: #1c222c; --ink: #e4e8ee; --graphite: #9aa3b2; --rule: #2c3440; } }
body { margin: 0; background: var(--paper); color: var(--ink); font: 16px/24px 'Atkinson Hyperlegible Next Variable', 'Atkinson Hyperlegible Next', system-ui, sans-serif; }
header { padding: 16px 24px; background: var(--sheet); border-bottom: 1px solid var(--rule); font-weight: 700; }
main { max-width: 72ch; padding: 48px 24px; }
h1 { margin: 0 0 8px; font-size: 26px; line-height: 34px; font-weight: 600; }
p { margin: 0; color: var(--graphite); }
</style></head>
<body><header>Cloud Cost Detective</header><main><h1>%[1]s</h1><p>%[2]s</p></main></body></html>
`

// deny answers with a Problem for API requests. A browser that opens a page
// gets a short HTML page, and other UI requests get the same words as plain text.
func deny(w http.ResponseWriter, r *http.Request, isAPI bool, p *Problem) {
	if isAPI {
		writeProblem(w, p)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(p.Status)
		_, _ = fmt.Fprintf(w, deniedPage, html.EscapeString(strings.TrimSuffix(p.Detail, ".")), html.EscapeString(p.Fix))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(p.Status)
	_, _ = w.Write([]byte(p.Detail + " " + p.Fix + "\n"))
}

// writeProblem answers with a Problem for a request that huma does not handle.
func writeProblem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// LocalHosts returns the Host header values of a server on a port of this
// computer, and of the extra host names that the user allows. An extra name
// without a port gets the port of the server.
func LocalHosts(port string, extra []string) []string {
	hosts := []string{"127.0.0.1:" + port, "localhost:" + port}
	for _, h := range extra {
		if _, _, err := net.SplitHostPort(h); err != nil {
			h = net.JoinHostPort(h, port)
		}
		hosts = append(hosts, h)
	}
	return hosts
}
