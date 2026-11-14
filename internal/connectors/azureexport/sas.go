package azureexport

import (
	"net/url"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// expiryWarning is the time before the expiry of a SAS token at which the test gives a warning.
const expiryWarning = 48 * time.Hour

const textNotContainer = "The SAS token is not for a container."

// sas is a parsed SAS token. It is a query string. Its values never go in a text or a log.
type sas struct {
	query url.Values
}

// parseSAS reads a SAS token, with or without "?" at the start. ok is false when it is not a query string.
func parseSAS(token string) (sas, bool) {
	q, err := url.ParseQuery(strings.TrimPrefix(strings.TrimSpace(token), "?"))
	if err != nil {
		return sas{}, false
	}
	return sas{query: q}, true
}

// names are the parameter names of the token, for the guard.
func (s sas) names() map[string]bool {
	out := map[string]bool{}
	for k := range s.query {
		out[k] = true
	}
	return out
}

// complete reports whether the token has the parameters sig, sp, and se.
func (s sas) complete() bool {
	return s.query.Get("sig") != "" && s.query.Get("sp") != "" && s.query.Get("se") != ""
}

// forContainer reports whether the token is for a container, or is an account SAS for the blob service.
func (s sas) forContainer() bool {
	if s.query.Get("sr") == "c" {
		return true
	}
	return !s.query.Has("sr") && strings.Contains(s.query.Get("ss"), "b")
}

// readOnly reports whether the permissions are only r and l.
func (s sas) readOnly() bool {
	return strings.Trim(s.query.Get("sp"), "rl") == ""
}

// expiry reads se: a date, or a date and a time in UTC (ISO 8601).
func (s sas) expiry() (time.Time, bool) {
	v := s.query.Get("se")
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// CheckSecret checks the form of a SAS token before the store keeps it (section 5.12.4, rule 7).
func (*Connector) CheckSecret(secret string) *connectors.FieldError {
	s, ok := parseSAS(secret)
	if !ok || !s.complete() {
		return &connectors.FieldError{Field: "secret", Text: "The secret is not a SAS token. A SAS token has the parameters sig, sp, and se.", Fix: "Copy the full SAS token, then store it again."}
	}
	if !s.forContainer() {
		return &connectors.FieldError{Field: "secret", Text: textNotContainer, Fix: "Make a SAS token for the container of the export."}
	}
	return nil
}

// sasLines are the test lines of a SAS token (section 5.12.6, test step 3). ok is false when a line failed.
func sasLines(secret, container string, now time.Time) (lines []connectors.TestLine, ok bool) {
	lines, ok = sasCheck(secret, container, now)
	if !ok {
		lines[0].Field = "secret"
	}
	return lines, ok
}

func sasCheck(secret, container string, now time.Time) (lines []connectors.TestLine, ok bool) {
	if strings.TrimSpace(secret) == "" {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: "Add the SAS token.", Fix: "Store the SAS token, then test again."}}, false
	}
	s, parsed := parseSAS(secret)
	if !parsed || !s.complete() {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: "The secret is not a SAS token.", Fix: "Copy the full SAS token, then store it again."}}, false
	}
	if !s.readOnly() {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: "The SAS token permits more than read and list.", Fix: "Make a SAS token with only the permissions Read and List."}}, false
	}
	if !s.forContainer() {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: textNotContainer, Fix: "Make a SAS token for the container " + container + "."}}, false
	}
	expires, valid := s.expiry()
	switch {
	case !valid:
		return []connectors.TestLine{{State: connectors.TestFailed, Text: "The SAS token has an expiry date that is not valid.", Fix: "Make a new SAS token, then store it."}}, false
	case !expires.After(now):
		return []connectors.TestLine{{State: connectors.TestFailed, Text: "The SAS token expired on " + day(expires) + ".", Fix: "Make a new SAS token, then store it."}}, false
	case expires.Sub(now) <= expiryWarning:
		return []connectors.TestLine{{State: connectors.TestWarning, Text: "The SAS token expires on " + day(expires) + ".", Fix: "Make a new SAS token before that date, or use the Azure CLI sign-in."}}, true
	}
	return nil, true
}

func day(t time.Time) string { return t.UTC().Format("Jan 2, 2006") }
