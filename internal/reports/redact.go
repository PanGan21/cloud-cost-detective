package reports

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// identifier is one text that redaction replaces: an account ID, a resource
// ID, or a resource name. A resource name gets the pseudonym of its resource ID.
type identifier struct {
	text string
	kind storage.PseudonymKind
	real string
}

// prefixLen is the length of the index keys of the identifiers.
const prefixLen = 4

// redactor finds identifiers in text and replaces them with pseudonyms. A
// match must start and end at a word boundary, so that the ID "db" does not
// match inside "mongodb". Letters, digits, and "_" are word characters.
type redactor struct {
	// index holds the identifiers by their first prefixLen bytes, or by all bytes when shorter, longest first.
	index map[string][]identifier
	// found holds the real values of each kind in the order that they first appear.
	found      map[storage.PseudonymKind][]string
	seen       map[identifier]bool
	pseudonyms map[storage.PseudonymKind]map[string]string
}

func newRedactor(ids storage.Identifiers) *redactor {
	r := &redactor{index: map[string][]identifier{}, found: map[storage.PseudonymKind][]string{}, seen: map[identifier]bool{}}
	added := map[string]bool{}
	add := func(id identifier) {
		if id.text == "" || added[id.text] {
			return
		}
		added[id.text] = true
		k := id.text[:min(len(id.text), prefixLen)]
		r.index[k] = append(r.index[k], id)
	}
	for _, a := range ids.Accounts {
		add(identifier{text: a, kind: storage.PseudonymAccount, real: a})
	}
	for _, res := range ids.Resources {
		add(identifier{text: res, kind: storage.PseudonymResource, real: res})
	}
	names := make([]string, 0, len(ids.ResourceNames))
	for name := range ids.ResourceNames {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		add(identifier{text: name, kind: storage.PseudonymResource, real: ids.ResourceNames[name]})
	}
	for _, list := range r.index {
		slices.SortStableFunc(list, func(a, b identifier) int { return len(b.text) - len(a.text) })
	}
	return r
}

func wordByte(c byte) bool {
	return c >= 0x80 || c == '_' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// match returns the longest identifier that starts at s[i], or false.
func (r *redactor) match(s string, i int) (identifier, bool) {
	if i > 0 && wordByte(s[i-1]) && wordByte(s[i]) {
		return identifier{}, false
	}
	for n := min(prefixLen, len(s)-i); n > 0; n-- {
		for _, id := range r.index[s[i:i+n]] {
			j := i + len(id.text)
			if !strings.HasPrefix(s[i:], id.text) {
				continue
			}
			if j == len(s) || !wordByte(s[j]) || !wordByte(s[j-1]) {
				return id, true
			}
		}
	}
	return identifier{}, false
}

// scan records the identifiers in s, in the order that they first appear.
func (r *redactor) scan(s string) string {
	for i := 0; i < len(s); i++ {
		id, ok := r.match(s, i)
		if !ok {
			continue
		}
		if key := (identifier{kind: id.kind, real: id.real}); !r.seen[key] {
			r.seen[key] = true
			r.found[id.kind] = append(r.found[id.kind], id.real)
		}
		i += len(id.text) - 1
	}
	return s
}

// replace returns s with each identifier replaced by its pseudonym.
func (r *redactor) replace(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		id, ok := r.match(s, i)
		if !ok {
			continue
		}
		b.WriteString(s[last:i])
		b.WriteString(r.pseudonyms[id.kind][id.real])
		last = i + len(id.text)
		i = last - 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// redact replaces the account IDs, resource IDs, and resource names of all
// cost records in each text of the snapshot (section 5.8.3). With save false,
// new pseudonyms are not stored.
func (s *Service) redact(ctx context.Context, snap *Snapshot, save bool) error {
	ids, err := s.store.Identifiers(ctx)
	if err != nil {
		return err
	}
	r := newRedactor(ids)
	if err := walkText(snap, r.scan); err != nil {
		return err
	}
	r.pseudonyms = map[storage.PseudonymKind]map[string]string{}
	for _, kind := range []storage.PseudonymKind{storage.PseudonymAccount, storage.PseudonymResource} {
		if r.pseudonyms[kind], err = s.store.Pseudonyms(ctx, kind, r.found[kind], save); err != nil {
			return err
		}
	}
	for i := range snap.Findings {
		// The key is a hash of the real scope, so a guess of the IDs could be checked against it.
		snap.Findings[i].Key = ""
	}
	return walkText(snap, r.replace)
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
	for i := range snap.Findings {
		if err := walkFinding(&snap.Findings[i], fn); err != nil {
			return err
		}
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
	for _, v := range []*domain.ObservedValue{&o.Observed, &o.Baseline, &o.Difference} {
		walkValue(v, fn)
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
