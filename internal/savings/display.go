package savings

import (
	"slices"
	"strings"
	"unicode"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// UnitWords makes each plain word of a unit lowercase, and with singular also
// singular, for the unit after "per": "Hours" gives "hour". Words such as "GB"
// or "GB-Mo" stay as they are.
func UnitWords(unit string, singular bool) string {
	words := strings.Fields(unit)
	for i, w := range words {
		if !plainWord(w) {
			continue
		}
		w = strings.ToLower(w)
		if singular && len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-1]
		}
		words[i] = w
	}
	return strings.Join(words, " ")
}

// plainWord reports whether w has only letters, and no capital after the first letter, or only capitals.
func plainWord(w string) bool {
	if w == "" {
		return false
	}
	upper := strings.ToUpper(w) == w && len(w) > 3
	for i, r := range w {
		if !unicode.IsLetter(r) || (i > 0 && unicode.IsUpper(r) && !upper) {
			return false
		}
	}
	return true
}

// RateDetail is the price detail of a type and its rate, for example "vm-standard-2 at 0.1150 USD per hour".
// The rate has 2 more decimal places than the currency, because a price for each unit is often below one cent.
func RateDetail(name string, rate domain.Decimal, currency domain.Currency, unit string) string {
	return name + " at " + rate.Round(currency.MinorUnits()+2).String() + " " + string(currency) + " per " + UnitWords(unit, true)
}

// Plain is a decimal with no zeros at the end of its fraction, for example "18" or "0.23".
// It changes only the text, so a value of any size keeps all its digits.
func Plain(d domain.Decimal) string {
	text := d.String()
	if strings.Contains(text, ".") {
		text = strings.TrimSuffix(strings.TrimRight(text, "0"), ".")
	}
	return text
}

// Shown returns the assumptions that the UI, the CLI, the reports, and the AI assistant show. The price detail of the bill stays only in storage.
func Shown(list []Assumption) []Assumption {
	return slices.DeleteFunc(slices.Clone(list), func(a Assumption) bool { return a.ID == BasePriceID })
}

// ValueText shows the value of an assumption with its unit, with the number rules of section 10.3:
// a percent with at most 4 decimal places as in the UI, a size in GB or TB, money with its currency, and a number with 1 decimal place.
func ValueText(a Assumption) string {
	if a.Unit == UnitText {
		if a.Value == "" {
			return "Not set"
		}
		return a.Value
	}
	v, err := domain.ParseDecimal(a.Value)
	if err != nil {
		return a.Value
	}
	switch a.Unit {
	case UnitPercent:
		// The same rule as the UI: at most 4 decimal places and no zeros at the end, so 18 shows as "18 %".
		return Plain(v.Round(4)) + " %"
	case UnitDays:
		return Plain(v) + " days"
	case UnitBytes:
		return BytesText(v)
	case UnitMoney:
		// A price for each unit is often below one cent, so it has 2 more decimal places than the currency.
		return domain.Grouped(v.Round(a.Currency.MinorUnits()+2).String(), "-") + " " + string(a.Currency)
	case UnitAmount:
		return domain.Grouped(v.Round(a.Currency.MinorUnits()).String(), "-") + " " + string(a.Currency)
	}
	return domain.Grouped(v.Round(1).String(), "-")
}
