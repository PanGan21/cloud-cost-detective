package azureexport

import (
	"encoding/json"
	"maps"
	"net/url"
	"regexp"
	"slices"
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
	raw   string // the query string with no "?", as Azure signed it
	host  string // the host of a pasted SAS URL, else empty
}

// sasParamNames are the parameters of an account SAS, a service SAS, and a user delegation SAS. A token with another
// parameter could change the requests of the connector, for example comp or prefix.
var sasParamNames = map[string]bool{
	"sv": true, "ss": true, "srt": true, "sp": true, "se": true, "st": true, "spr": true, "sig": true, "sr": true,
	"si": true, "sip": true, "skoid": true, "sktid": true, "skt": true, "ske": true, "sks": true, "skv": true,
	"sdd": true, "ses": true,
}

// paramName is the form of a parameter name that a text can show.
var paramName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,31}$`)

// FixOnlyToken is the fix of a SAS token with a parameter that is not a SAS parameter. The CLI changes it into a
// command (section 9).
const FixOnlyToken = "Paste only the SAS token from the Azure portal."

// parseSAS reads a SAS token, with or without "?" at the start, or a SAS URL of the Azure portal, for example
// https://ccdbilling.blob.core.windows.net/exports?sv=...&sig=.... Of a URL, it keeps only the query.
// ok is false when it is not a query string.
func parseSAS(token string) (sas, bool) {
	raw := strings.TrimSpace(token)
	host := ""
	if strings.HasPrefix(strings.ToLower(raw), "https://") {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil {
			return sas{}, false
		}
		raw, host = u.RawQuery, strings.ToLower(u.Host)
	}
	raw = strings.TrimPrefix(raw, "?")
	q, err := url.ParseQuery(raw)
	if err != nil {
		return sas{}, false
	}
	return sas{query: q, raw: raw, host: host}, true
}

// badParam gives the text of a parameter that is not a SAS parameter or that the token has more than one time.
// bad is false when each parameter is a SAS parameter one time.
func (s sas) badParam() (text string, bad bool) {
	names := slices.Sorted(maps.Keys(s.query))
	for _, k := range names {
		if sasParamNames[k] && len(s.query[k]) == 1 {
			continue
		}
		switch {
		case !paramName.MatchString(k):
			return "The SAS token has a parameter that is not a SAS parameter.", true
		case sasParamNames[k]:
			return "The SAS token has the parameter " + k + " more than one time.", true
		}
		return "The SAS token has the parameter " + k + ".", true
	}
	return "", false
}

// otherHost reports whether a pasted SAS URL names a host that is not Azure Blob Storage, or that is not the host of
// the storage account when account is not empty.
func (s sas) otherHost(account string) bool {
	if s.host == "" {
		return false
	}
	if account == "" {
		return !strings.HasSuffix(s.host, ".blob.core.windows.net")
	}
	return s.host != account+".blob.core.windows.net"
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
	if s.otherHost("") {
		return &connectors.FieldError{Field: "secret", Text: "The SAS URL is not an address of Azure Blob Storage.", Fix: FixOnlyToken}
	}
	if text, bad := s.badParam(); bad {
		return &connectors.FieldError{Field: "secret", Text: text, Fix: FixOnlyToken}
	}
	if !s.forContainer() {
		return &connectors.FieldError{Field: "secret", Text: textNotContainer, Fix: "Make a SAS token for the container of the export."}
	}
	return nil
}

// NormalizeSecret keeps only the query of a pasted SAS URL, so the store never keeps the URL. A URL for another
// storage account than the account of the connection is not valid (section 5.12.4, rule 7).
func (*Connector) NormalizeSecret(config json.RawMessage, secret string) (string, error) {
	cfg, err := ParseConfig(config)
	if err != nil {
		return "", err
	}
	s, _ := parseSAS(secret)
	if cfg.Account != "" && s.otherHost(cfg.Account) {
		return "", &connectors.ConfigError{Errors: []connectors.FieldError{{Field: "secret", Text: textOtherAccount, Fix: fixOtherAccount(cfg.Account)}}}
	}
	return s.raw, nil
}

const textOtherAccount = "The SAS URL is for another storage account."

func fixOtherAccount(account string) string {
	return "Make a SAS token for the storage account " + account + "."
}

// sasLines are the test lines of a SAS token (section 5.12.6, test step 3). ok is false when a line failed.
func sasLines(secret, account, container string, now time.Time) (lines []connectors.TestLine, ok bool) {
	lines, ok = sasCheck(secret, account, container, now)
	if !ok {
		lines[0].Field = "secret"
	}
	return lines, ok
}

func sasCheck(secret, account, container string, now time.Time) (lines []connectors.TestLine, ok bool) {
	if strings.TrimSpace(secret) == "" {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: "Add the SAS token.", Fix: "Store the SAS token, then test again."}}, false
	}
	s, parsed := parseSAS(secret)
	if !parsed || !s.complete() {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: "The secret is not a SAS token.", Fix: "Copy the full SAS token, then store it again."}}, false
	}
	if s.otherHost(account) {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: textOtherAccount, Fix: fixOtherAccount(account)}}, false
	}
	if text, bad := s.badParam(); bad {
		return []connectors.TestLine{{State: connectors.TestFailed, Text: text, Fix: FixOnlyToken}}, false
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
