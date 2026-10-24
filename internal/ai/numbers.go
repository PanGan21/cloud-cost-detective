package ai

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
)

// numberKind tells how answer validation matches a number (section 5.8.6).
type numberKind int

const (
	plainNumber numberKind = iota
	amountNumber
	percentNumber
)

// number is one number in a text. places are the decimal places that the
// text used. signed is true when the text has an explicit + or − sign.
type number struct {
	start, end int
	value      domain.Decimal
	signed     bool
	// unitEnd is the end of the number with its unit after it, for example "%" or "USD", for the mark.
	unitEnd  int
	places   int
	kind     numberKind
	currency domain.Currency
}

var (
	numberText = regexp.MustCompile(`[-−+]?(?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?`)
	// idText matches evidence IDs such as E2 and F1.
	idText = regexp.MustCompile(`\b[EF][0-9]+\b`)
	// dateText matches ISO dates, numeric dates, and month names with their day and year.
	dateText = regexp.MustCompile(`(?i)\b[0-9]{4}-[0-9]{2}-[0-9]{2}\b|\b[0-9]{1,2}/[0-9]{1,2}/[0-9]{2,4}\b|` +
		`\b(?:[0-9]{1,2}(?:st|nd|rd|th)?\s+)?(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\.?` +
		`(?:\s+[0-9]{1,2}(?:st|nd|rd|th)?\b)?(?:,?\s+[0-9]{4}\b)?`)
	// timeUnitText matches whole numbers up to 31 next to a time unit, such as "3 weeks".
	timeUnitText   = regexp.MustCompile(`(?i)\b(?:[0-9]|[12][0-9]|3[01])\s*(?:-\s*)?(?:days?|weeks?|months?|years?|hours?|minutes?)\b`)
	currencyAfter  = regexp.MustCompile(`^\s?([A-Z]{3})\b`)
	currencyBefore = regexp.MustCompile(`\b([A-Z]{3})\s?$`)
	percentAfter   = regexp.MustCompile(`^\s?(?:%|percent\b|per cent\b)`)
)

var currencySymbols = map[string]domain.Currency{"$": "USD", "€": "EUR", "£": "GBP", "¥": "JPY"}

// numberCleaner changes the text of a number into the form of a decimal.
var numberCleaner = strings.NewReplacer(",", "", "−", "-", "+", "")

// mask returns s with each match of the patterns changed into spaces, so that each byte keeps its position.
func mask(s string, locs [][]int) string {
	if len(locs) == 0 {
		return s
	}
	b := []byte(s)
	for _, loc := range locs {
		for i := loc[0]; i < loc[1]; i++ {
			b[i] = ' '
		}
	}
	return string(b)
}

// maskCommon masks the tokens that are never numbers: evidence IDs, stand-in names, dates, and short time spans.
func maskCommon(s string) string {
	s = mask(s, idText.FindAllStringIndex(s, -1))
	s = mask(s, redact.Pseudonyms(s))
	s = mask(s, dateText.FindAllStringIndex(s, -1))
	return mask(s, timeUnitText.FindAllStringIndex(s, -1))
}

func isWordByte(c byte) bool {
	return c == '_' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// findNumbers returns the numbers of a masked text: amounts, percentages, and
// numbers with a decimal part or with 3 or more digits.
func findNumbers(s string) []number {
	var out []number
	for _, loc := range numberText.FindAllStringIndex(s, -1) {
		start, end := loc[0], loc[1]
		// A number inside a name, for example "m5" or "0abc", is not a number. Nor is the rest of a number that a mask cut.
		if (start > 0 && (isWordByte(s[start-1]) || s[start-1] == '.' || s[start-1] == ',')) || (end < len(s) && isWordByte(s[end])) {
			continue
		}
		text := numberCleaner.Replace(s[start:end])
		value, err := domain.ParseDecimal(text)
		if err != nil {
			continue
		}
		n := number{start: start, end: end, value: value, signed: strings.ContainsAny(s[start:start+1], "+-") || strings.HasPrefix(s[start:], "−")}
		if i := strings.IndexByte(text, '.'); i >= 0 {
			n.places = len(text) - i - 1
		}
		n.unitEnd = end
		after, before := currencyAfter.FindStringSubmatch(s[end:]), currencyBefore.FindStringSubmatch(s[:start])
		switch {
		case percentAfter.MatchString(s[end:]):
			n.kind, n.unitEnd = percentNumber, end+len(percentAfter.FindString(s[end:]))
		case after != nil && domain.Currency(after[1]).Known():
			n.kind, n.currency, n.unitEnd = amountNumber, domain.Currency(after[1]), end+len(after[0])
		case before != nil && domain.Currency(before[1]).Known():
			n.kind, n.currency = amountNumber, domain.Currency(before[1])
		default:
			for sym, cur := range currencySymbols {
				if strings.HasSuffix(strings.TrimRight(s[:start], " "), sym) {
					n.kind, n.currency = amountNumber, cur
				}
			}
		}
		digits := len(strings.Trim(strings.ReplaceAll(text, ".", ""), "-"))
		if n.kind == plainNumber && n.places == 0 && digits < 3 {
			continue
		}
		out = append(out, n)
	}
	return out
}

// numberSet holds the values of the evidence bundle.
type numberSet struct {
	amounts  map[domain.Currency][]domain.Decimal
	percents []domain.Decimal
	all      []domain.Decimal
}

func newNumberSet() *numberSet { return &numberSet{amounts: map[domain.Currency][]domain.Decimal{}} }

// addText adds the numbers of an evidence text.
func (n *numberSet) addText(s string) {
	for _, x := range findNumbers(maskCommon(s)) {
		n.add(x)
	}
}

func (n *numberSet) add(x number) {
	switch x.kind {
	case amountNumber:
		n.amounts[x.currency] = append(n.amounts[x.currency], x.value)
	case percentNumber:
		n.percents = append(n.percents, x.value)
	}
	n.all = append(n.all, x.value)
}

// nameFields hold names from the billing data or texts with names, not
// values. A number in a name, for example in a service name, is not an
// evidence value. The answer can quote these names (see validator).
var nameFields = map[string]bool{"key": true, "account": true, "provider": true, "values": true, "dimension": true, "rule": true, "label": true}

// addJSON adds the numbers of each string and number in a JSON evidence
// value. It skips the name fields, the question of the user, and the error
// texts of the tools, which can repeat the input of the model.
func (n *numberSet) addJSON(v any, field string) {
	if nameFields[field] || field == "question" || field == "error" {
		return
	}
	switch x := v.(type) {
	case string:
		n.addText(x)
	case json.Number:
		if d, err := domain.ParseDecimal(x.String()); err == nil {
			n.all = append(n.all, d)
		}
	case []any:
		for _, e := range x {
			n.addJSON(e, field)
		}
	case map[string]any:
		for k, e := range x {
			n.addJSON(e, k)
		}
	}
}

// matches reports whether a number of the answer equals a value of the
// evidence after rounding to the decimal places that the answer used.
func (n *numberSet) matches(x number) bool {
	list := n.all
	switch x.kind {
	case amountNumber:
		list = n.amounts[x.currency]
	case percentNumber:
		list = n.percents
	}
	// A number with an explicit sign compares signed values. Other numbers compare absolute values.
	return slices.ContainsFunc(list, func(v domain.Decimal) bool {
		if !x.signed {
			v = v.AbsValue()
		}
		return v.Round(x.places).CmpTo(x.value) == 0
	})
}
