package analytics

import (
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ChargeDay is the cost of one charge series on one charge date.
type ChargeDay struct {
	Date   domain.Date
	Amount domain.Decimal
}

const (
	recurringMinMonths    = 3
	recurringMaxDays      = 2
	recurringDayTolerance = 1
)

var (
	recurringTolerance = domain.MustDecimal("0.1")
	half               = domain.MustDecimal("0.5")
)

// IsRecurring reports whether a series of one account, service, and SKU is a
// recurring charge (section 5.3.4, rule 5). A recurring charge has:
//   - cost on 2 or fewer days in each calendar month
//   - the same day of the month plus or minus one day for 3 or more months
//   - amounts inside plus or minus 10 % of their median
//
// The days must be in date order.
func IsRecurring(days []ChargeDay) bool {
	perMonth := map[[2]int]int{}
	dayOfMonth := make([]int, len(days))
	for i, d := range days {
		t := d.Date.Time()
		perMonth[[2]int{t.Year(), int(t.Month())}]++
		dayOfMonth[i] = t.Day()
	}
	if len(perMonth) < recurringMinMonths {
		return false
	}
	for _, n := range perMonth {
		if n > recurringMaxDays {
			return false
		}
	}
	slices.Sort(dayOfMonth)
	mid := dayOfMonth[(len(dayOfMonth)-1)/2]
	for _, d := range dayOfMonth {
		if d < mid-recurringDayTolerance || d > mid+recurringDayTolerance {
			return false
		}
	}
	return amountsNearMedian(days)
}

func amountsNearMedian(days []ChargeDay) bool {
	amounts := make([]domain.Decimal, len(days))
	for i := range days {
		amounts[i] = days[i].Amount
	}
	slices.SortFunc(amounts, func(a, b domain.Decimal) int { return a.Cmp(&b.Decimal) })
	n := len(amounts)
	median := amounts[n/2]
	if n%2 == 0 {
		median = mul(add(amounts[n/2-1], amounts[n/2]), half)
	}
	limit := absolute(mul(median, recurringTolerance))
	for _, a := range amounts {
		diff := absolute(sub(a, median))
		if diff.Cmp(&limit.Decimal) > 0 {
			return false
		}
	}
	return true
}
