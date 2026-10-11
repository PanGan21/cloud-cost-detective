package main

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// money shows an amount rounded to the minor units of its currency (section 10.3).
func money(m domain.Money) string {
	return m.Rounded().String() + " " + string(m.Currency)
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
