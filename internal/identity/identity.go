// Package identity links the aliases of metrics and inventory to billing
// resource IDs with the match methods of section 5.1.10.
package identity

import (
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Resource is a billing resource ID with a name that the active cost records give it.
type Resource struct {
	ID   string
	Name string
	// Allocated is true for the records with the cost kind allocated. Their IDs are candidates for the exact method only.
	Allocated bool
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
	suffixed := map[string]bool{}
	for _, r := range resources {
		x.ids[r.ID] = true
		// Thus a workload ID never gets a link by suffix or by name (section 5.1.10).
		if r.Allocated {
			continue
		}
		if !suffixed[r.ID] {
			suffixed[r.ID] = true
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

// patternFixes tell the user how to fix each reason of domain.IdentityPattern.Validate.
var patternFixes = map[error]string{
	domain.ErrPatternSource: "Use the source metrics or inventory.",
	domain.ErrPatternStar:   "Use exactly one * in each text.",
	domain.ErrPatternSame:   "Use a billing ID pattern that is different from the name pattern.",
}

// CheckPattern checks one pattern. The error text starts with name, for example "Pattern 2".
func CheckPattern(p domain.IdentityPattern, name string) error {
	if err := p.Validate(); err != nil {
		return domain.Errorf(domain.KindInvalid, patternFixes[err], "%s %v.", name, err)
	}
	return nil
}

// ValidatePatterns checks a new list of patterns against the stored list. The error texts name a pattern by its number.
// Only a new or changed pattern must change a name and differ from the other patterns. A stored pattern that stays
// unchanged has no effect, so it can stay. Thus a delete always works.
func ValidatePatterns(patterns, stored []domain.IdentityPattern) error {
	kept := map[domain.IdentityPattern]int{}
	for _, p := range stored {
		kept[p]++
	}
	for i, p := range patterns {
		if kept[p] > 0 {
			kept[p]--
			continue
		}
		if err := CheckPattern(p, fmt.Sprintf("Pattern %d", i+1)); err != nil {
			return err
		}
		if j := slices.Index(patterns[:i], p); j >= 0 {
			return domain.Errorf(domain.KindInvalid, fmt.Sprintf("Use other texts in pattern %d.", i+1), "Pattern %d is the same as pattern %d.", i+1, j+1)
		}
	}
	return nil
}

// CompareNames compares two aliases in natural order: a run of digits
// compares as a number, so "10.1.0.5" comes before "10.1.0.10".
func CompareNames(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if isDigit(a[i]) && isDigit(b[j]) {
			x, y := digitRun(a[i:]), digitRun(b[j:])
			if c := compareNumbers(x, y); c != 0 {
				return c
			}
			i, j = i+len(x), j+len(y)
			continue
		}
		if a[i] != b[j] {
			return int(a[i]) - int(b[j])
		}
		i, j = i+1, j+1
	}
	switch {
	case i < len(a):
		return 1
	case j < len(b):
		return -1
	}
	return strings.Compare(a, b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func digitRun(s string) string {
	n := 0
	for n < len(s) && isDigit(s[n]) {
		n++
	}
	return s[:n]
}

// compareNumbers compares two runs of digits by their value. Leading zeros do not change the value.
func compareNumbers(x, y string) int {
	x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
	if len(x) != len(y) {
		return len(x) - len(y)
	}
	return strings.Compare(x, y)
}
