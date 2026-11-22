package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Limits of the strings that go to the AI provider (section 5.8.4).
const (
	maxDataRunes = 128
	// maxTextFieldRunes is the limit of the texts that the tool writes, for example finding titles and next steps.
	maxTextFieldRunes = 400
)

// textFields hold texts that the rules write. Other strings hold data and get the shorter limit.
var textFields = map[string]bool{
	"title": true, "observation": true, "method": true, "why_it_matters": true, "label": true,
	"missing_data": true, "investigate": true, "change": true, "reason": true, "notes": true,
	// The values of evidence items, the savings formula, and the assumption texts are rule texts too.
	"value": true, "text": true,
}

// redaction applies the privacy settings to the data that goes to the AI
// provider, and changes stand-in names back to the real values (section 5.8.3).
// One question uses one redaction, so that each new ID gets one number.
type redaction struct {
	r     *redact.Redactor
	store *storage.Store
	// save is false for a preview, which stores no new pseudonyms.
	save bool
}

// newRedaction loads the identifiers that the settings do not share. It also
// loads the pseudonym map, so that stand-in names change back to real values.
func newRedaction(ctx context.Context, store *storage.Store, set AssistantSettings, save bool) (*redaction, error) {
	ids, err := store.Identifiers(ctx)
	if err != nil {
		return nil, err
	}
	if set.ShareAccountIDs {
		ids.Accounts = nil
	}
	if set.ShareResourceIDs {
		ids.Resources, ids.ResourceNames = nil, map[string]string{}
	}
	if ids.Connections, err = connectionWords(ctx, store); err != nil {
		return nil, err
	}
	x := &redaction{r: redact.New(ids), store: store, save: save}
	if err := x.r.Assign(ctx, store, save); err != nil {
		return nil, err
	}
	return x, nil
}

// connectionWords returns the names and the targets of the connections: the address with its host and port,
// the kubeconfig and its context, and the socket path. The AI provider never gets them (section 10.4).
// A name that is the connector name with an optional number, for example "Prometheus 2", tells nothing, so it stays.
func connectionWords(ctx context.Context, store *storage.Store) ([]string, error) {
	list, err := store.ListConnections(ctx, false)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range list {
		base, _, _ := strings.Cut(c.Name, " ")
		if !strings.EqualFold(base, c.Connector) || strings.TrimLeft(strings.TrimPrefix(c.Name, base), " 0123456789") != "" {
			out = append(out, c.Name)
		}
		var config map[string]any
		if err := json.Unmarshal(c.Config, &config); err != nil {
			return nil, fmt.Errorf("read the connection %s: %w", c.ID, err)
		}
		for _, key := range []string{"context", "kubeconfig", "socket"} {
			if v, _ := config[key].(string); v != "" {
				out = append(out, v)
			}
		}
		if v, _ := config["url"].(string); v != "" {
			out = append(out, v, strings.TrimSuffix(v, "/"))
			if u, err := url.Parse(v); err == nil && u.Host != "" {
				out = append(out, u.Host, u.Hostname())
			}
		}
		out = append(out, billingWords(c.Connector, config)...)
	}
	return out, nil
}

// billingWords returns the target of a billing connection and the parts that name an account, a bucket, a table, or
// a path. A single folder name of a path, for example "billing", can be a plain word of a question, so it stays.
func billingWords(connector string, config map[string]any) []string {
	get := func(key string) string {
		v, _ := config[key].(string)
		return v
	}
	switch connector {
	case billing.AWSExport:
		path := joinParts(get("prefix"), get("export"))
		return []string{get("bucket"), path, joinParts(get("bucket"), path)}
	case billing.AzureExport:
		path := joinParts(get("folder"), get("export"))
		inContainer := joinParts(get("container"), path)
		return []string{get("account"), path, inContainer, joinParts(get("account"), inContainer)}
	case billing.BigQuery:
		table := get("table")
		out := []string{table}
		if parts := strings.Split(table, "."); len(parts) == 3 {
			out = append(out, parts[0], parts[1], parts[2], parts[1]+"."+parts[2])
		}
		return out
	case billing.AWSCostAPI:
		return []string{get("payer_account_id")}
	case billing.AzureCostAPI:
		return scopeWords(get("scope"))
	}
	return nil
}

// scopeIDs are the names of the Azure scope parts that an ID follows, in lower case.
var scopeIDs = map[string]bool{
	"billingaccounts": true, "billingprofiles": true, "invoicesections": true, "departments": true,
	"enrollmentaccounts": true, "customers": true, "subscriptions": true, "resourcegroups": true, "managementgroups": true,
}

// datedID is an ID of a Microsoft Customer Agreement billing account part, for example 3c4d..._2019-05-31.
var datedID = regexp.MustCompile(`^(.+)_[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// scopeWords returns an Azure billing scope and each ID in it. A Microsoft Customer Agreement billing account ID has two
// IDs with a colon between them, and a date at the end.
func scopeWords(scope string) []string {
	out := []string{scope, strings.TrimPrefix(scope, "/")}
	parts := strings.Split(strings.Trim(scope, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if !scopeIDs[strings.ToLower(parts[i])] {
			continue
		}
		id := parts[i+1]
		out = append(out, id)
		for _, p := range strings.Split(id, ":") {
			out = append(out, p)
			if m := datedID.FindStringSubmatch(p); m != nil {
				out = append(out, m[1])
			}
		}
	}
	return out
}

// joinParts joins the parts that are not empty with "/".
func joinParts(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), "/")
}

// question replaces the known identifiers in the question of the user. The match ignores case.
func (x *redaction) question(ctx context.Context, q string) (string, error) {
	q = clean(q)
	x.r.ScanFold(q)
	if err := x.r.Assign(ctx, x.store, x.save); err != nil {
		return "", err
	}
	return x.r.ReplaceFold(q), nil
}

// value returns v as a JSON tree with each string cleaned of control
// characters, redacted, and cut to its limit. The replacement comes before
// the cut, so that the cut never leaves a part of a real ID. The match ignores case and the difference between "-"
// and "_", because a text of a plugin rule can change an ID in these ways.
func (x *redaction) value(ctx context.Context, v any) (any, error) { return x.tree(ctx, v, true) }

// again redacts texts that went to the model before, for example the history
// of a conversation. They have their limits already, so it does not cut them.
func (x *redaction) again(ctx context.Context, v any) (any, error) { return x.tree(ctx, v, false) }

func (x *redaction) tree(ctx context.Context, v any, cut bool) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("write evidence: %w", err)
	}
	tree, err := decodeTree(data)
	if err != nil {
		return nil, fmt.Errorf("read evidence: %w", err)
	}
	walkStrings(tree, "", func(_ string, s string) string { return x.r.ScanFold(clean(s)) })
	if err := x.r.Assign(ctx, x.store, x.save); err != nil {
		return nil, err
	}
	return walkStrings(tree, "", func(field, s string) string {
		s = x.r.ReplaceFold(clean(s))
		if !cut {
			return s
		}
		limit := maxDataRunes
		if textFields[field] {
			limit = maxTextFieldRunes
		}
		return cutRunes(s, limit)
	}), nil
}

// decodeTree reads JSON with exact numbers.
func decodeTree(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	err := dec.Decode(&tree)
	return tree, err
}

// reverse changes the known stand-in names in s back to the real values.
func (x *redaction) reverse(s string) string { return x.r.Reverse(s) }

// walkStrings changes each string of a JSON tree with fn. field is the name of the object field that holds the string.
func walkStrings(v any, field string, fn func(field, s string) string) any {
	switch t := v.(type) {
	case string:
		return fn(field, t)
	case []any:
		for i := range t {
			t[i] = walkStrings(t[i], field, fn)
		}
	case map[string]any:
		// In the order of the keys, so that Scan finds the identifiers in the same order each time and a preview
		// gives the same new pseudonyms as the request.
		for _, k := range slices.Sorted(maps.Keys(t)) {
			t[k] = walkStrings(t[k], k, fn)
		}
	}
	return v
}

// clean deletes the control and format characters of a data string.
func clean(s string) string { return redact.Clean(s) }

func cutRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}
