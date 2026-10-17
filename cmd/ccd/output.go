package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// money shows an amount rounded to the minor units of its currency (section 10.3),
// with a comma between groups of thousands, as the UI does: "4,326.04 USD".
func money(m domain.Money) string {
	return grouped(m.Rounded().String()) + " " + string(m.Currency)
}

// grouped puts a comma between groups of three digits in the integer part of a plain decimal.
func grouped(plain string) string {
	sign, digits := "", plain
	if rest, ok := strings.CutPrefix(plain, "-"); ok {
		sign, digits = "-", rest
	}
	whole, fraction, hasFraction := strings.Cut(digits, ".")
	var b strings.Builder
	b.WriteString(sign)
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if hasFraction {
		b.WriteString("." + fraction)
	}
	return b.String()
}

// shownChange is the change between two amounts as the user reads them: the
// difference of the rounded amounts, so that the printed values add up.
func shownChange(a, b domain.Money) domain.Money {
	return domain.Money{Amount: b.Rounded().Sub(a.Rounded()), Currency: b.Currency}
}

// percent shows a ratio as a percent with 1 decimal place, for example "27.0 %".
func percent(d *domain.Decimal) string {
	if d == nil {
		return "-"
	}
	var p domain.Decimal
	p.Set(&d.Decimal)
	p.Exponent += 2
	return p.Round(1).String() + " %"
}

func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
}

func keyText(k analytics.DimensionKey) string {
	switch k.Kind {
	case analytics.KeyMissing:
		return "(no value)"
	case analytics.KeyOther:
		return fmt.Sprintf("Other (%d values)", k.OtherCount)
	}
	if k.Label != "" && k.Label != k.Value {
		return k.Value + " (" + k.Label + ")"
	}
	return k.Value
}
