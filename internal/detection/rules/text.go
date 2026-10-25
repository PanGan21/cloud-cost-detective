package rules

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// moneyText shows an amount rounded to the minor units of its currency, with
// thousands separators, for example "1,958.10 USD".
func moneyText(m domain.Money) string {
	return domain.Grouped(m.Rounded().String(), "-") + " " + string(m.Currency)
}

// percentText shows a ratio as a percent with 1 decimal place, for example "15.0 %".
func percentText(r domain.Decimal) string {
	return r.Mul(hundred).Round(1).String() + " %"
}

// dayText is a short date for titles, for example "Aug 26".
func dayText(d domain.Date) string { return d.Time().Format("Jan 2") }

// fullDayText is a date with its year, for example "Aug 26, 2026".
func fullDayText(d domain.Date) string { return d.Time().Format("Jan 2, 2006") }

// spanText is "on Aug 26" for one day and "from Aug 26 to Aug 28" for more days.
func spanText(p domain.Period) string {
	if p.Days() == 1 {
		return "on " + dayText(p.From)
	}
	return "from " + dayText(p.From) + " to " + dayText(p.To)
}

func fullSpanText(p domain.Period) string {
	if p.Days() == 1 {
		return "on " + fullDayText(p.From)
	}
	return "from " + fullDayText(p.From) + " to " + fullDayText(p.To)
}

// rateText shows a cost for each unit, for example "0.2300 USD per hour".
func rateText(rate domain.Decimal, currency domain.Currency, unit string) string {
	return roundRate(rate, currency).String() + " " + rateUnit(currency, unit)
}

// roundRate rounds a cost for each unit to 2 more decimal places than the
// currency has, because a price for each unit is often smaller than one cent.
func roundRate(rate domain.Decimal, currency domain.Currency) domain.Decimal {
	return rate.Round(currency.MinorUnits() + 2)
}

func rateUnit(currency domain.Currency, unit string) string {
	return string(currency) + " per " + singularUnit(unit)
}

// singularUnit makes each plain word of a unit lowercase and singular, for
// the unit after "per": "Hours" gives "hour". Words such as "GB" or "GB-Mo" stay as they are.
func singularUnit(unit string) string { return unitWords(unit, true) }

// lowerUnit makes each plain word of a unit lowercase, for the unit after a
// quantity: "Hours" gives "hours".
func lowerUnit(unit string) string { return unitWords(unit, false) }

func unitWords(unit string, singular bool) string {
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

// plainWord reports whether w has only letters and no capital after the first letter.
func plainWord(w string) bool {
	for i, r := range w {
		if !unicode.IsLetter(r) || (i > 0 && unicode.IsUpper(r)) {
			return false
		}
	}
	return w != ""
}

// timesText shows a score in times of the usual variation: whole times from 10 up, else with 1 decimal place.
func timesText(v domain.Decimal) string { return roundTimes(v).String() }

// roundTimes rounds a multiple to whole numbers from 10 up, so a large score does not look exact.
func roundTimes(v domain.Decimal) domain.Decimal {
	if v.CmpTo(domain.DecimalOf(10)) >= 0 {
		return v.Round(0)
	}
	return v.Round(1)
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// sentence makes the first letter uppercase.
func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
