package reports

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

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
	r := redact.New(ids)
	if err := walkText(snap, r.Scan); err != nil {
		return err
	}
	if err := r.Assign(ctx, s.store, save); err != nil {
		return err
	}
	for i := range snap.Findings {
		// The key is a hash of the real scope, so a person could check a guess of the IDs against it.
		snap.Findings[i].Key = ""
	}
	return walkText(snap, r.Replace)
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
