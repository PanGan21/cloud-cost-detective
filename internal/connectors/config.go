package connectors

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
)

// httpsFix is the fix of an address that is not local and does not use https (section 10.1, item 11).
const httpsFix = "Use an https address, or use kubectl port-forward or an SSH tunnel to localhost."

// normalize gives each missing key its default and checks the config against the fields of the connector.
// It returns the config as JSON, or the problems.
func normalize(cfg Configurable, d Description, config map[string]any) (json.RawMessage, []FieldError) {
	out := map[string]any{}
	var errs []FieldError
	known := map[string]bool{}
	for _, f := range d.Fields {
		if f.Type == FieldSecret {
			continue
		}
		known[f.Name] = true
		v, ok := config[f.Name]
		if !ok || v == nil {
			v = f.Default
		}
		if e := checkField(f, v); e != nil {
			errs = append(errs, *e)
			continue
		}
		out[f.Name] = v
	}
	for key := range config {
		if !known[key] {
			// The key comes from the request, so the text does not repeat it.
			errs = append(errs, FieldError{Text: "config has a field that is not known."})
			break
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, []FieldError{{Text: "config is not valid."}}
	}
	if errs := cfg.Check(b); len(errs) > 0 {
		return nil, errs
	}
	return b, nil
}

// checkField checks the type of one value and the rules of its field type.
func checkField(f Field, v any) *FieldError {
	fail := func(format string, args ...any) *FieldError {
		return &FieldError{Field: f.Name, Text: f.Name + " " + fmt.Sprintf(format, args...)}
	}
	switch f.Type {
	case FieldText, FieldPath, FieldURL, FieldSelect:
		s, ok := v.(string)
		if !ok {
			return fail("must be text.")
		}
		if f.Required && strings.TrimSpace(s) == "" {
			return fail("must not be empty.")
		}
		if f.Type == FieldSelect && !slices.Contains(f.Options, s) {
			return fail("must be one of: %s.", strings.Join(f.Options, ", "))
		}
		if f.Type == FieldURL && s != "" {
			return checkAddress(f.Name, s)
		}
	case FieldList:
		list, ok := v.([]any)
		if !ok {
			if _, typed := v.([]string); typed {
				return nil
			}
			return fail("must be a list of texts.")
		}
		for _, item := range list {
			if _, ok := item.(string); !ok {
				return fail("must be a list of texts.")
			}
		}
		if f.Required && len(list) == 0 {
			return fail("must not be empty.")
		}
	case FieldQueries:
		if v == nil {
			return fail("must be a list.")
		}
	}
	return nil
}

// checkAddress applies the address rules of section 10.1, item 11.
func checkAddress(name, address string) *FieldError {
	fail := func(text, fix string) *FieldError { return &FieldError{Field: name, Text: name + " " + text, Fix: fix} }
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fail("must start with http:// or https://.", "")
	}
	switch {
	case u.User != nil:
		return fail("must not contain a user name or a password.", "Remove the user name and the password from the address. Store the password or the token as the secret.")
	case u.RawQuery != "" || u.ForceQuery:
		return fail("must not contain a query.", "")
	case u.Fragment != "" || strings.Contains(address, "#"):
		return fail("must not contain a fragment.", "")
	case u.Hostname() == "":
		return fail("must contain a host name.", "")
	case u.Scheme == "http" && !isLocalHost(u.Hostname()):
		return fail("must use https for a host that is not local.", httpsFix)
	}
	return nil
}

// isLocalHost reports whether a host is localhost or a loopback address (section 1, "Local endpoint").
func isLocalHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// secretReset reports whether a change of the config deletes the stored secret (section 5.9.2): a change of the
// scheme, the host, the port, or the path of an address, or a change of auth between basic and bearer.
func secretReset(d Description, before, after json.RawMessage) bool {
	var old, cur map[string]any
	if json.Unmarshal(before, &old) != nil || json.Unmarshal(after, &cur) != nil {
		return true
	}
	for _, f := range d.Fields {
		if f.Type == FieldURL && !sameAddress(text(old[f.Name]), text(cur[f.Name])) {
			return true
		}
	}
	a, b := text(old["auth"]), text(cur["auth"])
	signIn := func(v string) bool { return v == "basic" || v == "bearer" }
	return a != b && signIn(a) && signIn(b)
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

// sameAddress compares the scheme, the host, the port, and the path of two addresses. Scheme and host ignore case.
func sameAddress(a, b string) bool {
	if a == b {
		return true
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Hostname(), ub.Hostname()) &&
		ua.Port() == ub.Port() && ua.Path == ub.Path
}

// usesLocalFiles reports whether a connection reads local files: a local-only connector, or a path field with a value.
func usesLocalFiles(d Description, config json.RawMessage) bool {
	if d.LocalOnly {
		return true
	}
	var values map[string]any
	if json.Unmarshal(config, &values) != nil {
		return false
	}
	for _, f := range d.Fields {
		if f.LocalPath && strings.TrimSpace(text(values[f.Name])) != "" {
			return true
		}
	}
	return false
}

// hasSecret reports whether the connector has a secret field.
func hasSecret(d Description) bool {
	return slices.ContainsFunc(d.Fields, func(f Field) bool { return f.Type == FieldSecret })
}
