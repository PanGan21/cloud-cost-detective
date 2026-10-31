// Package identity links the aliases of metrics and inventory to billing
// resource IDs with the match methods of section 5.1.10.
package identity

import (
	"fmt"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Resource is a billing resource ID with a name that the active cost records give it.
type Resource struct {
	ID   string
	Name string
}

// Alias is the name of a resource in one source.
type Alias struct {
	Source domain.AliasSource
	Name   string
}

// Link is the result of the match of one alias. BillingResourceID is empty when the method gives no link.
type Link struct {
	Alias
	BillingResourceID string
	Method            domain.MatchMethod
	Reason            string
	Candidates        []string
}

// Index holds the candidates of the match: the resource IDs and resource names of the active cost records.
type Index struct {
	ids    map[string]bool
	suffix map[string][]string
	names  map[string][]string
}

// NewIndex indexes the billing resources.
func NewIndex(resources []Resource) *Index {
	x := &Index{ids: map[string]bool{}, suffix: map[string][]string{}, names: map[string][]string{}}
	for _, r := range resources {
		if !x.ids[r.ID] {
			x.ids[r.ID] = true
			for i := 0; i < len(r.ID); i++ {
				if r.ID[i] == '/' || r.ID[i] == ':' {
					x.suffix[r.ID[i+1:]] = append(x.suffix[r.ID[i+1:]], r.ID)
				}
			}
		}
		if r.Name != "" && !slices.Contains(x.names[r.Name], r.ID) {
			x.names[r.Name] = append(x.names[r.Name], r.ID)
		}
	}
	return x
}

// bySuffix returns the distinct billing resource IDs that end with the
// alias after a "/" or a ":". The same ID can end with the alias after two
// separators, for example "a:b/c" and the alias "c".
func (x *Index) bySuffix(alias string) []string {
	out := slices.Clone(x.suffix[alias])
	slices.Sort(out)
	return slices.Compact(out)
}

// result is the outcome of one match method.
type result struct {
	method domain.MatchMethod
	ids    []string
}

// direct runs the methods exact and suffix on a text.
func (x *Index) direct(text string) []result {
	var out []result
	if x.ids[text] {
		out = append(out, result{domain.MatchExact, []string{text}})
	}
	return append(out, result{domain.MatchSuffix, x.bySuffix(text)})
}

// Match links one alias with the automatic methods, in order: exact, suffix,
// name, and pattern. The first method that gives exactly one billing resource
// wins. A method that gives 2 or more gives no link, and the next method runs.
func (x *Index) Match(a Alias, patterns []domain.IdentityPattern) Link {
	results := x.direct(a.Name)
	names := slices.Clone(x.names[a.Name])
	slices.Sort(names)
	results = append(results, result{domain.MatchName, names})
	for _, p := range patterns {
		if p.Source != a.Source {
			continue
		}
		text, ok := p.Apply(a.Name)
		if !ok {
			continue
		}
		for _, r := range x.direct(text) {
			results = append(results, result{domain.MatchPattern, r.ids})
		}
	}
	var ambiguous []string
	for _, r := range results {
		switch {
		case len(r.ids) == 1:
			return Link{Alias: a, BillingResourceID: r.ids[0], Method: r.method, Candidates: []string{}}
		case len(r.ids) > 1 && ambiguous == nil:
			ambiguous = r.ids
		}
	}
	if ambiguous != nil {
		return Link{Alias: a, Method: domain.MatchNone, Reason: fmt.Sprintf("Matches %d billing resources", len(ambiguous)), Candidates: ambiguous}
	}
	return Link{Alias: a, Method: domain.MatchNone, Reason: ReasonNoMatch, Candidates: []string{}}
}

// Reasons of the links with no billing resource.
const (
	ReasonNoMatch    = "No match"
	ReasonNoneManual = "Not linked by you"
)

// Decision is a manual decision of the user for one alias: a link (manual) or "no link" (none_manual).
type Decision struct {
	Alias
	Method            domain.MatchMethod
	BillingResourceID string
}

// MatchAll links all aliases. A manual decision wins over the automatic methods.
// The result is in the order of the aliases.
func MatchAll(x *Index, aliases []Alias, patterns []domain.IdentityPattern, decisions []Decision) []Link {
	manual := make(map[Alias]Decision, len(decisions))
	for _, d := range decisions {
		manual[d.Alias] = d
	}
	out := make([]Link, len(aliases))
	for i, a := range aliases {
		d, ok := manual[a]
		switch {
		case ok && d.Method == domain.MatchManual:
			out[i] = Link{Alias: a, BillingResourceID: d.BillingResourceID, Method: domain.MatchManual, Candidates: []string{}}
		case ok:
			out[i] = Link{Alias: a, Method: domain.MatchNoneManual, Reason: ReasonNoneManual, Candidates: []string{}}
		default:
			out[i] = x.Match(a, patterns)
		}
	}
	return out
}

// ValidatePatterns checks a list of patterns.
func ValidatePatterns(patterns []domain.IdentityPattern) error {
	for i, p := range patterns {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("Pattern %d %w", i+1, err)
		}
	}
	return nil
}
