package main

import (
	"io"
	"text/tabwriter"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// money shows an amount rounded to the minor units of its currency (section 10.3),
// with a comma between groups of thousands, as the UI does: "4,326.04 USD".
func money(m domain.Money) string {
	return domain.Grouped(m.Rounded().String(), "-") + " " + string(m.Currency)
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
