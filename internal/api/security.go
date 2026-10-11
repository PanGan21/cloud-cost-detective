package api

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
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
// as an HttpOnly cookie and a redirect to the same URL without the token.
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
			deny(w, isAPI, NewProblem(http.StatusForbidden, "The server does not accept the host name "+strconv.Quote(r.Host)+".",
				"Open the address that ccd start printed, for example http://127.0.0.1:8740."))
			return
		}
		if isAPI {
			if !hasToken(r, access.Token) {
				deny(w, true, NewProblem(http.StatusUnauthorized, "The request has no valid access token.",
					"Open the address that ccd start printed, or send the token from server.json as \"Authorization: Bearer <token>\"."))
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if token := r.URL.Query().Get(tokenParam); token != "" {
			if !sameToken(token, access.Token) {
				deny(w, false, NewProblem(http.StatusUnauthorized, "The access link is not valid. The server makes a new token at each start.",
					"Open the address that the last ccd start printed."))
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

// deny answers with a Problem for API requests and with plain text for UI requests.
func deny(w http.ResponseWriter, isAPI bool, p *Problem) {
	if isAPI {
		writeProblem(w, p)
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
