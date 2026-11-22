package main

import (
	"io"
	"text/tabwriter"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// money shows an amount rounded to the minor units of its currency (section 10.3).
// As in the UI, a comma separates the groups of thousands: "4,326.04 USD".
func money(m domain.Money) string {
	return domain.Grouped(m.Rounded().String(), "-") + " " + string(m.Currency)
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

// table is a tabwriter that removes the characters of safeWriter before it measures the cells. Thus a removed
// character does not make a column narrow.
type table struct{ *tabwriter.Writer }

func (t table) Write(p []byte) (int, error) { return safeWriter{t.Writer}.Write(p) }

func newTable(w io.Writer) table {
	return table{tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)}
}
