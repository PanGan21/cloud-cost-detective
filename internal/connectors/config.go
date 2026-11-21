package connectors

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

// httpsFix is the fix of an address that is not local and does not use https (section 10.1, item 11).
const httpsFix = "Use an https address, or use kubectl port-forward or an SSH tunnel to localhost."

// normalize gives each missing key its default and checks the config against the fields of the connector.
// It returns the config as JSON, or the problems. At the create, a required field with no key and an empty default
// stays empty, so that the user can set it later. The test of the connection then names the field.
func normalize(cfg Configurable, d Description, config map[string]any, create bool) (json.RawMessage, []FieldError) {
	out := map[string]any{}
	var errs []FieldError
	known := map[string]bool{}
	var names []string
	for _, f := range d.Fields {
		if f.Type == FieldSecret {
			continue
		}
		known[f.Name] = true
		names = append(names, f.Name)
		v, ok := config[f.Name]
		if !ok && create && emptyDefault(f.Default) {
			out[f.Name] = f.Default
			continue
		}
		if !ok || v == nil {
			v = f.Default
		}
		if e := checkField(f, v); e != nil {
			errs = append(errs, *e)
			// The default lets the check of the connector examine the other fields, so the user sees all problems at once (section 8.1).
			out[f.Name] = f.Default
			continue
		}
		if s, ok := v.(string); ok && f.Capitals {
			v = strings.ToUpper(s)
		}
		if n, ok := wholeNumber(v); ok && f.Type == FieldNumber {
			v = n
		}
		out[f.Name] = v
	}
	for key := range config {
		if !known[key] {
			// The key comes from the request, so the text does not repeat it.
			errs = append(errs, FieldError{Text: "The settings have a field that is not known.", Fix: "Use only these fields: " + strings.Join(names, ", ") + "."})
			break
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, []FieldError{{Text: "The settings are not valid.", Fix: "Correct the settings, then try again."}}
	}
	for _, e := range cfg.Check(b) {
		if len(errs) == 0 || e.Field != "" && !slices.ContainsFunc(errs, func(x FieldError) bool { return x.Field == e.Field }) {
			errs = append(errs, e)
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return b, nil
}

// emptyDefault reports whether a default is an empty text or an empty list.
func emptyDefault(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) == ""
	case []string:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

// checkField checks the type of one value and the rules of its field type.
func checkField(f Field, v any) *FieldError {
	label := phrase(f.Label)
	fail := func(text, fix string) *FieldError {
		return &FieldError{Field: f.Name, Text: "The " + label + " " + text, Fix: fix}
	}
	switch f.Type {
	case FieldText, FieldPath, FieldURL, FieldSelect:
		s, ok := v.(string)
		if !ok {
			return fail("must be text.", "Type the "+label+" as text.")
		}
		if f.Required && strings.TrimSpace(s) == "" {
			return fail("must not be empty.", "Type the "+label+".")
		}
		if f.Type == FieldSelect && !slices.Contains(f.Options, s) {
			return fail("must be one of: "+strings.Join(f.Options, ", ")+".", "Select one of these values.")
		}
		if f.Type == FieldURL && s != "" {
			example, _ := f.Default.(string)
			return checkAddress(f.Name, label, s, example)
		}
	case FieldList:
		list, ok := v.([]any)
		if !ok {
			if _, typed := v.([]string); typed {
				return nil
			}
			return fail("must be a list of texts.", "Separate the values with commas.")
		}
		for _, item := range list {
			if _, ok := item.(string); !ok {
				return fail("must be a list of texts.", "Separate the values with commas.")
			}
		}
		if f.Required && len(list) == 0 {
			return fail("must not be empty.", "Type at least one value.")
		}
	case FieldQueries:
		if v == nil {
			return fail("must be a list.", "Give a list of queries.")
		}
	case FieldNumber:
		if n, ok := wholeNumber(v); !ok || n < f.Min || n > f.Max {
			return fail(fmt.Sprintf("must be a whole number from %d to %d.", f.Min, f.Max), fmt.Sprintf("Use the default %v, or another whole number in this range.", f.Default))
		}
	}
	return nil
}

// wholeNumber returns a value as an int: a JSON number with no fraction, or an int default.
func wholeNumber(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case float64:
		if x != math.Trunc(x) || math.Abs(x) > 1e9 {
			return 0, false
		}
		return int(x), true
	}
	return 0, false
}

// phrase is a field label in a sentence, for example "address" for "Address". A label that starts with an
// abbreviation, for example "CA file", stays.
func phrase(label string) string {
	if len(label) > 1 && unicode.IsUpper(rune(label[1])) {
		return label
	}
	return strings.ToLower(label[:1]) + label[1:]
}

// checkAddress applies the address rules of section 10.1, item 11. It also refuses a path that the guard
// blocks (section 5.9.5), because each request of the connection would then fail.
func checkAddress(name, label, address, example string) *FieldError {
	fail := func(text, fix string) *FieldError {
		return &FieldError{Field: name, Text: "The " + label + " " + text, Fix: fix}
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		text := "must start with http:// or https://."
		if example != "" {
			text = "must start with http:// or https://, for example " + example + "."
		}
		return fail(text, "Add http:// or https:// at the start of the "+label+".")
	}
	switch {
	case u.User != nil:
		return fail("must not contain a user name or a password.", "Remove the user name and the password from the "+label+". Store the password or the token as the secret.")
	case u.RawQuery != "" || u.ForceQuery:
		return fail("must not contain a query.", "Remove the query (the part after ?) from the "+label+".")
	case u.Fragment != "" || strings.Contains(address, "#"):
		return fail("must not contain a fragment.", "Remove the part after # from the "+label+".")
	case u.Hostname() == "":
		return fail("must contain a host name.", "Add the host name after http:// or https://.")
	case u.Scheme == "http" && !isLocalHost(u.Hostname()):
		return fail("must use https for a host that is not local.", httpsFix)
	case strings.Contains(strings.ToLower(u.EscapedPath()), "%2f"):
		return fail("must not contain %2F in its path.", "Use / in place of %2F in the "+label+".")
	}
	// The requests of a connection go to the path of the address with no slash at the end, and a request path.
	probe := strings.TrimSuffix(u.Path, "/") + "/api"
	if path.Clean(probe) == probe {
		return nil
	}
	if strings.Contains(probe, "//") {
		return fail("must not contain a double slash in its path.", "Remove the double slash from the "+label+".")
	}
	return fail("must not contain the parts . or .. in its path.", "Remove the parts . and .. from the "+label+".")
}

// isLocalHost reports whether a host is localhost or a loopback address (section 1, "Local endpoint").
func isLocalHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// secretReset reports whether a change of the config deletes the stored secret (sections 5.9.2 and 5.12.4): a change
// of the scheme, the host, the port, or the path of an address, a change of auth between basic and bearer, or a
// change of a field that the secret belongs to.
func secretReset(d Description, before, after json.RawMessage) bool {
	var old, cur map[string]any
	if json.Unmarshal(before, &old) != nil || json.Unmarshal(after, &cur) != nil {
		return true
	}
	for _, f := range d.Fields {
		if f.Type == FieldURL && !sameAddress(text(old[f.Name]), text(cur[f.Name])) {
			return true
		}
		if f.SecretBound && text(old[f.Name]) != text(cur[f.Name]) {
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
// A slash at the end of the path does not count, because the requests do not use it.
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
		ua.Port() == ub.Port() && strings.TrimSuffix(ua.Path, "/") == strings.TrimSuffix(ub.Path, "/")
}

// usesLocalFiles reports whether a connection reads local files: a local-only connector, a path field with a value,
// or the sign-in of this computer (section 5.12.4, rule 1).
func usesLocalFiles(d Description, config json.RawMessage) bool {
	if d.LocalOnly {
		return true
	}
	var values map[string]any
	if json.Unmarshal(config, &values) != nil {
		return false
	}
	if localAuth(d, values) {
		return true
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

// localAuth reports whether the config uses the sign-in of this computer, for example the AWS profile.
func localAuth(d Description, values map[string]any) bool {
	return slices.Contains(d.LocalAuth, text(values["auth"]))
}

// remoteDefaults is the description for a server that does not bind to 127.0.0.1 (section 5.12.4, rule 1). The field
// auth gets the first option that does not use the sign-in of this computer as its default. A connector with no
// such option needs a server on 127.0.0.1.
func remoteDefaults(d Description) Description {
	if len(d.LocalAuth) == 0 {
		return d
	}
	fields := slices.Clone(d.Fields)
	for i, f := range fields {
		if f.Name != "auth" || !slices.Contains(d.LocalAuth, text(f.Default)) {
			continue
		}
		j := slices.IndexFunc(f.Options, func(o string) bool { return !slices.Contains(d.LocalAuth, o) })
		if j < 0 {
			d.LocalOnly = true
			continue
		}
		fields[i].Default = f.Options[j]
	}
	d.Fields = fields
	return d
}
