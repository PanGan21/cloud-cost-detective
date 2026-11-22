package reports

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
)

// redact replaces the account IDs, resource IDs, and resource names of all
// cost records in each text of the snapshot (section 5.8.3). With save false,
// it stores no new pseudonyms.
func (s *Service) redact(ctx context.Context, snap *Snapshot, save bool) error {
	ids, err := s.store.Identifiers(ctx)
	if err != nil {
		return err
	}
	keys, err := redact.TagKeys(ctx, s.store)
	if err != nil {
		return err
	}
	if err := hideTags(snap, keys); err != nil {
		return err
	}
	r := redact.New(ids)
	// The match ignores case and the difference between "-" and "_", because a text of a plugin rule can change an
	// ID in these ways, for example upper(billing_account_id).
	if err := walkText(snap, r.ScanFold); err != nil {
		return err
	}
	if err := r.Assign(ctx, s.store, save); err != nil {
		return err
	}
	for i := range snap.Findings {
		// The key is a hash of the real scope, so a person could check a guess of the IDs against it.
		snap.Findings[i].Key = ""
	}
	return walkText(snap, r.ReplaceFold)
}

// minHiddenInText is the shortest tag value that redaction also replaces inside texts. A shorter value, such as "1",
// would change unrelated words and numbers.
const minHiddenInText = 3

// hideTags applies the tag allowlist of the AI settings to a redacted report (section 5.7). A tag whose key is not
// on the allowlist keeps its key, and its value becomes "hidden": in the tag lists of the evidence, in the scopes, in
// the changes by tag, and in the query references. The texts of the rules can also name such a value, so each
// value of these places also changes in all texts.
func hideTags(snap *Snapshot, keys []string) error {
	hidden := map[string]bool{}
	hide := func(d domain.Dimension, values []string) []string {
		key, ok := d.TagKey()
		if !ok || redact.TagShared(keys, key) {
			return values
		}
		out := make([]string, len(values))
		for i, v := range values {
			hidden[v] = true
			out[i] = redact.HiddenTagValue
		}
		return out
	}
	for _, g := range snap.Changes {
		for i := range g.Contributors {
			c := &g.Contributors[i]
			if v := hide(c.Dimension, []string{c.Key.Value}); v[0] != c.Key.Value {
				c.Key.Value, c.Key.Label = v[0], v[0]
			}
		}
	}
	for i := range snap.Findings {
		f := &snap.Findings[i]
		for j := range f.Scope.Filters {
			f.Scope.Filters[j].Values = hide(f.Scope.Filters[j].Dimension, f.Scope.Filters[j].Values)
		}
		refs := []*domain.QueryRef{f.Observation.Chart}
		for j := range f.Evidence {
			e := &f.Evidence[j]
			switch {
			case len(e.Value.Tags) > 0:
				e.Value.Tags, _ = redact.FilterTags(e.Value.Tags, keys, true)
			case e.Label == redact.TagsLabel && e.Value.Text != domain.NoTagsText:
				// A finding of an older version stored its tags as one text, which does not show which part is a key.
				// The report hides it all until the next analysis stores the tags as pairs.
				e.Value.Text = redact.HiddenTagValue
			}
			label, err := changeLabel(e.QueryRef, keys)
			if err != nil {
				return err
			}
			if label != "" {
				e.Label = label
			}
			refs = append(refs, e.QueryRef)
		}
		for _, ref := range refs {
			if err := hideRefTags(ref, hide); err != nil {
				return err
			}
		}
	}
	var values []string
	for v := range hidden {
		if len(v) >= minHiddenInText {
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		return nil
	}
	// The longest value first, so that a value inside a longer one does not cut it.
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = regexp.QuoteMeta(v)
	}
	re := regexp.MustCompile(`(^|[^\pL\pN_])(` + strings.Join(quoted, "|") + `)([^\pL\pN_]|$)`)
	return walkText(snap, func(s string) string {
		// Two values next to each other share one boundary character, so the replacement runs until nothing changes.
		for {
			next := re.ReplaceAllString(s, "${1}"+redact.HiddenTagValue+"${3}")
			if next == s {
				return s
			}
			s = next
		}
	})
}

// changeLabel is the label of the largest change of a finding when the change can name the value of a tag that is not
// shared, the same rule as for the AI provider (section 5.8.2): a change by such a tag key, or a change of an older
// version with no dimension, which covers all dimensions. The label then has no value, for example
// "Largest change: tag owner hidden". It is empty for other evidence, which keeps its label.
func changeLabel(q *domain.QueryRef, keys []string) (string, error) {
	if q == nil || q.Function != domain.QueryContributors {
		return "", nil
	}
	var params struct {
		Dimension domain.Dimension `json:"dimension"`
	}
	if err := json.Unmarshal(q.Params, &params); err != nil {
		return "", fmt.Errorf("read query reference: %w", err)
	}
	if params.Dimension == "" {
		return "Largest change: " + redact.HiddenTagValue, nil
	}
	if key, ok := params.Dimension.TagKey(); ok && !redact.TagShared(keys, key) {
		return "Largest change: tag " + key + " " + redact.HiddenTagValue, nil
	}
	return "", nil
}

// hideRefTags hides the values of the tag filters of a query reference, for example {"dimension": "tag:owner", "values": [...]}.
func hideRefTags(q *domain.QueryRef, hide func(domain.Dimension, []string) []string) error {
	if q == nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(q.Params))
	dec.UseNumber()
	var params any
	if err := dec.Decode(&params); err != nil {
		return fmt.Errorf("read query reference: %w", err)
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			if d, ok := x["dimension"].(string); ok {
				if list, ok := x["values"].([]any); ok {
					values := make([]string, 0, len(list))
					for _, item := range list {
						s, _ := item.(string)
						values = append(values, s)
					}
					for i, s := range hide(domain.Dimension(d), values) {
						list[i] = s
					}
				}
			}
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(params)
	b, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("write query reference: %w", err)
	}
	q.Params = b
	return nil
}

// walkText changes each text of the snapshot that can hold an identifier with fn.
func walkText(snap *Snapshot, fn func(string) string) error {
	for i := range snap.Coverage.Accounts {
		snap.Coverage.Accounts[i].BillingAccountID = fn(snap.Coverage.Accounts[i].BillingAccountID)
	}
	for _, g := range snap.Changes {
		for i := range g.Contributors {
			k := &g.Contributors[i].Key
			k.Value, k.Label = fn(k.Value), fn(k.Label)
		}
	}
	for i := range snap.ChangesTotals {
		a := &snap.ChangesTotals[i]
		a.BillingAccountID, a.Connection = fn(a.BillingAccountID), fn(a.Connection)
	}
	for i := range snap.Findings {
		if err := walkFinding(&snap.Findings[i], fn); err != nil {
			return err
		}
	}
	for i := range snap.AI {
		snap.AI[i].Text = fn(snap.AI[i].Text)
	}
	for i := range snap.RulesNotRun {
		n := &snap.RulesNotRun[i]
		n.Reason = fn(n.Reason)
		walkList(n.Notes, fn)
	}
	return nil
}

func walkFinding(f *Finding, fn func(string) string) error {
	f.Title, f.WhyItMatters = fn(f.Title), fn(f.WhyItMatters)
	walkScope(&f.Scope, fn)
	o := &f.Observation
	o.Summary, o.Method = fn(o.Summary), fn(o.Method)
	for _, v := range []*domain.ObservedValue{&o.Observed, o.Baseline, o.Difference} {
		if v != nil {
			walkValue(v, fn)
		}
	}
	if err := walkQueryRef(o.Chart, fn); err != nil {
		return err
	}
	for i := range f.Evidence {
		e := &f.Evidence[i]
		e.Label = fn(e.Label)
		walkValue(&e.Value, fn)
		if e.Previous != nil {
			walkValue(e.Previous, fn)
		}
		if err := walkQueryRef(e.QueryRef, fn); err != nil {
			return err
		}
	}
	if f.Review != nil {
		f.Review.Note = fn(f.Review.Note)
	}
	walkSavings(f.Savings, fn)
	for _, list := range [][]string{f.ConfidenceReasons, f.RiskReasons, f.MissingData, f.NextSteps.Investigate, f.NextSteps.Change} {
		walkList(list, fn)
	}
	return nil
}

func walkList(list []string, fn func(string) string) {
	for i := range list {
		list[i] = fn(list[i])
	}
}

func walkScope(s *domain.Scope, fn func(string) string) {
	for i := range s.Filters {
		walkList(s.Filters[i].Values, fn)
	}
}

func walkValue(v *domain.ObservedValue, fn func(string) string) {
	v.Text, v.Unit = fn(v.Text), fn(v.Unit)
	for i := range v.Tags {
		v.Tags[i].Key, v.Tags[i].Value = fn(v.Tags[i].Key), fn(v.Tags[i].Value)
	}
}

// walkQueryRef changes each string in the parameters of a query reference.
func walkQueryRef(q *domain.QueryRef, fn func(string) string) error {
	if q == nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(q.Params))
	dec.UseNumber()
	var params any
	if err := dec.Decode(&params); err != nil {
		return fmt.Errorf("read query reference: %w", err)
	}
	b, err := json.Marshal(walkJSON(params, fn))
	if err != nil {
		return fmt.Errorf("write query reference: %w", err)
	}
	q.Params = b
	return nil
}

func walkJSON(v any, fn func(string) string) any {
	switch x := v.(type) {
	case string:
		return fn(x)
	case []any:
		for i := range x {
			x[i] = walkJSON(x[i], fn)
		}
	case map[string]any:
		for k := range x {
			x[k] = walkJSON(x[k], fn)
		}
	}
	return v
}
