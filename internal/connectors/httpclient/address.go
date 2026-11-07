package httpclient

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// LocalFix is the fix of an http address that is not local (section 10.1, item 11).
const LocalFix = "Use an https address, or use kubectl port-forward or an SSH tunnel to localhost."

// ParseAddress checks a connection address against the rules of section 10.1, item 11.
// The texts name the field and the rule, never the value, because the value can hold a secret.
func ParseAddress(field, raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New(field + " must be an http or https address, for example http://127.0.0.1:9090.")
	}
	if u.User != nil {
		return nil, errors.New(field + " must not contain a user name or a password.")
	}
	if strings.ContainsAny(raw, "?#") {
		return nil, errors.New(field + " must not contain a query or a fragment.")
	}
	if u.Scheme == "http" && !IsLocal(u.Hostname()) {
		return nil, errors.New(field + " must use https for a server that is not on this computer. " + LocalFix)
	}
	return u, nil
}

// IsLocal reports whether a host is localhost or a loopback address (section 1, "Local endpoint").
func IsLocal(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
