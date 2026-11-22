// Package redact replaces account IDs, resource IDs, and resource names with
// pseudonyms, for example account-1. It also changes pseudonyms to the real
// values again (sections 5.7 and 5.8.3). Reports and the AI assistant use it
// with the same pseudonym table, so one ID has the same pseudonym everywhere.
package redact

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// identifier is one text that redaction replaces: an account ID, a resource
// ID, or a resource name. Each text has its own pseudonym, so that Reverse gives the exact text back (section 5.8.3).
type identifier struct {
	text string
	kind storage.PseudonymKind
	real string
	// inWord is true for a text that also matches inside a word, for example a billing account ID in a table name.
	inWord bool
}

// prefixLen is the length of the index keys of the identifiers.
const prefixLen = 4

// Redactor finds identifiers in text and replaces them with pseudonyms. A
// match must start and end at a word boundary, so that the ID "db" does not
// match inside "mongodb". Letters, digits, and "_" are word characters.
type Redactor struct {
	// index holds the identifiers by their first prefixLen bytes, or by all bytes when shorter, longest first.
	index map[string][]identifier
	// foldIndex is index with the keys and texts in their fold form, for matches that ignore case and the difference
	// between "-" and "_".
	foldIndex map[string][]identifier
	// found holds the real values of each kind in the order that they first appear.
	found      map[storage.PseudonymKind][]string
	seen       map[identifier]bool
	pseudonyms map[storage.PseudonymKind]map[string]string
	// reals maps each pseudonym of the pseudonym table to its real value.
	reals map[string]string
	// tableRead is true after Assign read the whole pseudonym table one time.
	tableRead bool
	// owners maps each resource name and each linked alias to its resource ID.
	owners map[string]string
}

// New returns a redactor for the identifiers.
func New(ids storage.Identifiers) *Redactor {
	r := &Redactor{
		index: map[string][]identifier{}, foldIndex: map[string][]identifier{},
		found: map[storage.PseudonymKind][]string{}, seen: map[identifier]bool{},
		pseudonyms: map[storage.PseudonymKind]map[string]string{}, reals: map[string]string{}, owners: ids.ResourceNames,
	}
	added := map[string]bool{}
	addText := func(id identifier) {
		if id.text == "" || added[id.text] {
			return
		}
		added[id.text] = true
		r.index[key(id.text)] = append(r.index[key(id.text)], id)
		folded := identifier{text: fold(id.text), kind: id.kind, real: id.real, inWord: id.inWord}
		r.foldIndex[key(folded.text)] = append(r.foldIndex[key(folded.text)], folded)
	}
	// A caller can clean a text before the match, so an ID also matches in its clean form.
	add := func(id identifier) {
		addText(id)
		addText(identifier{text: Clean(id.text), kind: id.kind, real: id.real, inWord: id.inWord})
	}
	for _, a := range ids.Accounts {
		add(identifier{text: a, kind: storage.PseudonymAccount, real: a})
		// The name of a BigQuery billing export table has the billing account ID with "_" in place of "-", for example
		// gcp_billing_export_v1_01A2B3_C4D5E6_F7A8B9.
		if googleBillingAccount.MatchString(a) {
			u := strings.ReplaceAll(a, "-", "_")
			add(identifier{text: u, kind: storage.PseudonymAccount, real: u, inWord: true})
		}
	}
	for _, res := range ids.Resources {
		add(identifier{text: res, kind: storage.PseudonymResource, real: res})
	}
	for _, c := range ids.Connections {
		add(identifier{text: c, kind: storage.PseudonymConnection, real: c})
	}
	names := make([]string, 0, len(ids.ResourceNames))
	for name := range ids.ResourceNames {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		add(identifier{text: name, kind: storage.PseudonymResource, real: name})
	}
	for _, index := range []map[string][]identifier{r.index, r.foldIndex} {
		for _, list := range index {
			slices.SortStableFunc(list, func(a, b identifier) int { return len(b.text) - len(a.text) })
		}
	}
	return r
}

func key(text string) string { return text[:min(len(text), prefixLen)] }

// fold changes the ASCII capital letters to lower case and each "_" to "-". A text of a rule or of the user can
// change an ID in these ways, for example PROD-MAIN or i_web_2 for prod-main and i-web-2. Each byte keeps its
// position.
func fold(s string) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case 'A' <= c && c <= 'Z':
			b[i] = c + 'a' - 'A'
		case c == '_':
			b[i] = '-'
		}
	}
	return string(b)
}

func wordByte(c byte) bool {
	return c >= 0x80 || c == '_' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// match returns the longest identifier of index that starts at text[i], or false. text is s or its fold form. The
// word boundaries come from s.
func match(index map[string][]identifier, text, s string, i int) (identifier, bool) {
	start := i == 0 || !wordByte(s[i-1]) || !wordByte(s[i])
	for n := min(prefixLen, len(text)-i); n > 0; n-- {
		var found identifier
		ok := false
		for _, id := range index[text[i:i+n]] {
			j := i + len(id.text)
			if (!start && !id.inWord) || !strings.HasPrefix(text[i:], id.text) || (ok && len(id.text) < len(found.text)) {
				continue
			}
			if !id.inWord && j < len(s) && wordByte(s[j]) && wordByte(s[j-1]) {
				continue
			}
			// Of two texts with the same fold form, the one that is exactly in s wins, so that Reverse gives it back.
			if !ok || s[i:j] == id.real {
				found, ok = id, true
			}
		}
		if ok {
			return found, true
		}
	}
	return identifier{}, false
}

// each calls fn for each identifier in s, from left to right, with its start and end. With folded, the match
// ignores the case of ASCII letters and the difference between "-" and "_".
func (r *Redactor) each(s string, folded bool, fn func(id identifier, start, end int)) {
	index, text := r.index, s
	if folded {
		index, text = r.foldIndex, fold(s)
	}
	for i := 0; i < len(text); i++ {
		id, ok := match(index, text, s, i)
		if !ok {
			continue
		}
		fn(id, i, i+len(id.text))
		i += len(id.text) - 1
	}
}

// Scan records the identifiers in s, in the order that they first appear. It returns s.
func (r *Redactor) Scan(s string) string { return r.scan(s, false) }

// ScanFold is Scan with matches that ignore case and the difference between "-" and "_", for the text of the user
// and the texts of plugin rules.
func (r *Redactor) ScanFold(s string) string { return r.scan(s, true) }

func (r *Redactor) scan(s string, folded bool) string {
	r.each(s, folded, func(id identifier, _, _ int) {
		if k := (identifier{kind: id.kind, real: id.real}); !r.seen[k] {
			r.seen[k] = true
			r.found[id.kind] = append(r.found[id.kind], id.real)
		}
	})
	return s
}

// Assign gives each identifier that Scan found its pseudonym from the
// pseudonym table. An identifier with no pseudonym gets the next free
// number. With save false, it does not store new pseudonyms. The first call also
// reads the whole table for Reverse. Later calls add only their new pseudonyms.
func (r *Redactor) Assign(ctx context.Context, store *storage.Store, save bool) error {
	for _, kind := range []storage.PseudonymKind{storage.PseudonymAccount, storage.PseudonymResource, storage.PseudonymConnection} {
		var missing []string
		for _, v := range r.found[kind] {
			if _, ok := r.pseudonyms[kind][v]; !ok {
				missing = append(missing, v)
			}
		}
		if len(missing) == 0 {
			continue
		}
		// Unsaved pseudonyms are not in the table, so a call with save false numbers all values again, in the same order.
		values := missing
		if !save {
			values = r.found[kind]
		}
		m, err := store.Pseudonyms(ctx, kind, values, save)
		if err != nil {
			return err
		}
		if r.pseudonyms[kind] == nil {
			r.pseudonyms[kind] = map[string]string{}
		}
		for real, p := range m {
			r.pseudonyms[kind][real], r.reals[p] = p, real
		}
	}
	if r.tableRead {
		return nil
	}
	table, err := store.PseudonymTable(ctx)
	if err != nil {
		return err
	}
	for p, real := range table {
		r.reals[p] = real
	}
	r.tableRead = true
	return nil
}

// Replace returns s with each identifier replaced by its pseudonym. Call Scan and Assign first.
func (r *Redactor) Replace(s string) string { return r.replace(s, false) }

// ReplaceFold is Replace with matches that ignore case and the difference between "-" and "_", for the text of the
// user and the texts of plugin rules.
func (r *Redactor) ReplaceFold(s string) string { return r.replace(s, true) }

func (r *Redactor) replace(s string, folded bool) string {
	var b strings.Builder
	last := 0
	r.each(s, folded, func(id identifier, start, end int) {
		p, ok := r.pseudonyms[id.kind][id.real]
		if !ok {
			return
		}
		b.WriteString(s[last:start])
		b.WriteString(p)
		last = end
	})
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// googleBillingAccount is the form of a Google Cloud billing account ID, for example 01A2B3-C4D5E6-F7A8B9.
var googleBillingAccount = regexp.MustCompile(`^[0-9A-Fa-f]{6}-[0-9A-Fa-f]{6}-[0-9A-Fa-f]{6}$`)

// pseudonymText matches a text in the form of a pseudonym, at word boundaries.
var pseudonymText = regexp.MustCompile(`\b(?:account|resource|connection)-[0-9]+\b`)

// Pseudonyms returns the start and end of each text in s that has the form of a pseudonym.
func Pseudonyms(s string) [][]int {
	var out [][]int
	for _, loc := range pseudonymText.FindAllStringIndex(s, -1) {
		// \b counts "_" and bytes of other scripts differently from wordByte, so check the edges again.
		if (loc[0] > 0 && wordByte(s[loc[0]-1])) || (loc[1] < len(s) && wordByte(s[loc[1]])) {
			continue
		}
		out = append(out, loc)
	}
	return out
}

// Real returns the real value of a pseudonym, and false for an unknown pseudonym.
func (r *Redactor) Real(pseudonym string) (string, bool) {
	v, ok := r.reals[pseudonym]
	return v, ok
}

// ResourceID returns the resource ID of a resource name or a linked alias. Other values stay.
func (r *Redactor) ResourceID(real string) string {
	if id, ok := r.owners[real]; ok {
		return id
	}
	return real
}

// Reverse returns s with each known pseudonym at word boundaries changed to
// its real value. Call Assign first. Unknown pseudonyms stay.
func (r *Redactor) Reverse(s string) string {
	var b strings.Builder
	last := 0
	for _, loc := range Pseudonyms(s) {
		real, ok := r.reals[s[loc[0]:loc[1]]]
		if !ok {
			continue
		}
		b.WriteString(s[last:loc[0]])
		// A real value from the billing data can hold control characters, for example ESC. They must not reach a terminal.
		b.WriteString(Clean(real))
		last = loc[1]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// Clean deletes the control characters (Unicode Cc) and the format characters
// (Unicode Cf) of a text. Examples are ESC, a zero-width space, and a soft
// hyphen. A format character can hide an ID from the match, and a control
// character can change the output of a terminal.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// Printable is Clean, but it keeps the tabs and the line feeds of a text that can have more than one line.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\t' && r != '\n' && (unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, s)
}
