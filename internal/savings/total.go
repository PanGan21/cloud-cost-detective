package savings

import (
	"cmp"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Item is one open, active optimization finding for the potential savings total.
type Item struct {
	RuleID string
	// Resource names the resource of the finding: its account and its resource ID.
	Resource string
	Currency domain.Currency
	// Estimate is nil for a finding with no savings estimate.
	Estimate *Estimate
}

// Total is the potential savings total of one currency (section 5.5).
type Total struct {
	Currency domain.Currency
	Low      domain.Decimal
	High     domain.Decimal
	// Counted is the number of findings in the total.
	Counted int
	// NotEstimated is the number of findings with no estimate.
	NotEstimated int
}

// Totals adds the low and the high values of the items in each currency.
// Each resource counts one time: the finding with the larger expected value,
// and on a tie the rule ID that sorts first. The totals sort by currency code.
func Totals(items []Item) []Total {
	best := map[string]Item{}
	totals := map[domain.Currency]*Total{}
	total := func(c domain.Currency) *Total {
		if totals[c] == nil {
			totals[c] = &Total{Currency: c, Low: zero, High: zero}
		}
		return totals[c]
	}
	for _, it := range items {
		if it.Estimate == nil || !it.Estimate.Estimated() {
			total(it.Currency).NotEstimated++
			continue
		}
		key := string(it.Currency) + "\x00" + it.Resource
		if old, ok := best[key]; !ok || better(it, old) {
			best[key] = it
		}
	}
	for _, it := range best {
		t := total(it.Currency)
		t.Low, t.High = t.Low.Add(*it.Estimate.Low), t.High.Add(*it.Estimate.High)
		t.Counted++
	}
	out := make([]Total, 0, len(totals))
	for _, t := range totals {
		out = append(out, *t)
	}
	slices.SortFunc(out, func(a, b Total) int { return cmp.Compare(a.Currency, b.Currency) })
	return out
}

func better(a, b Item) bool {
	if c := a.Estimate.Expected.CmpTo(*b.Estimate.Expected); c != 0 {
		return c > 0
	}
	return strings.Compare(a.RuleID, b.RuleID) < 0
}

// AnyAccountKey is the key of a resource in all accounts. It matches each finding of the resource.
func AnyAccountKey(resource string) string { return "\x00\x00" + resource }

// ResourceKey names the resource of a finding scope in its account, so that the total counts it one time.
func ResourceKey(s domain.Scope) string {
	value := func(d domain.Dimension) string {
		for _, f := range s.Filters {
			if f.Dimension == d {
				return strings.Join(f.Values, ",")
			}
		}
		return ""
	}
	return strings.Join([]string{value(domain.DimensionProvider), value(domain.DimensionBillingAccount), value(domain.DimensionResource)}, "\x00")
}
