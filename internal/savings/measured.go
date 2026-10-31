package savings

import (
	"fmt"
	"slices"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// MeasuredStatus is the state of the measured savings of a resolved finding.
type MeasuredStatus string

const (
	MeasuredWaiting       MeasuredStatus = "waiting"
	MeasuredDone          MeasuredStatus = "measured"
	MeasuredNotMeasurable MeasuredStatus = "not_measurable"
)

func (MeasuredStatus) Values() []MeasuredStatus {
	return []MeasuredStatus{MeasuredWaiting, MeasuredDone, MeasuredNotMeasurable}
}
func (s MeasuredStatus) Valid() bool { return slices.Contains(s.Values(), s) }

// Measurement is the measured savings of a resolved finding (section 5.5).
type Measurement struct {
	// ResolvedOn is the resolve date R: the date of "Mark resolved" in the reporting time zone.
	ResolvedOn domain.Date
	Before     domain.Period
	After      domain.Period
	Status     MeasuredStatus
	// Reason says why the status is not_measurable.
	Reason string
	// Value is the monthly saving: (cost before ÷ 30 − cost after ÷ 30) × 30.44.
	Value *domain.Decimal
	// ValuePerUnit is the saving from the change of the rate for each unit. Unit is that unit.
	ValuePerUnit *domain.Decimal
	Unit         string
	Confidence   domain.Confidence
	Caveats      []string
	MeasuredAt   *time.Time
}

// NeedsDataTo returns the last day of the after window: R + 36.
func (m Measurement) NeedsDataTo() domain.Date { return m.After.To }

const windowDays = 30

// Waiting returns the measurement of a finding that the user resolved on r,
// before the data covers its after window.
func Waiting(r domain.Date) Measurement {
	return Measurement{
		ResolvedOn: r, Status: MeasuredWaiting,
		Before: domain.Period{From: r.AddDays(-windowDays), To: r.AddDays(-1)},
		After:  domain.Period{From: r.AddDays(7), To: r.AddDays(36)},
	}
}

// Window is the cost and the usage of the resource in one window.
type Window struct {
	Cost domain.Decimal
	// Quantity is nil when the window has no usage quantity in one unit.
	Quantity *domain.Decimal
	Unit     string
	// MissingDays are the days of the window with no data of the account, also the days before its first date.
	MissingDays int
}

// MeasureInput is what the measurement of one finding reads.
type MeasureInput struct {
	ResolvedOn domain.Date
	// ReferenceDate is the reference date of the account of the finding.
	ReferenceDate domain.Date
	// Account names the account in the reason, for example "prod-main".
	Account string
	Before  Window
	After   Window
	// Caveats are the caveats that the caller found: other resolves and price changes.
	Caveats []string
}

// usageChange is the change of usage between the windows that adds a caveat.
var usageChange = domain.MustDecimal("0.10")

// Measure calculates the measured savings. It waits until the after window
// ends on or before the reference date.
func Measure(in MeasureInput, at time.Time) Measurement {
	m := Waiting(in.ResolvedOn)
	if m.After.To.Compare(in.ReferenceDate) > 0 {
		return m
	}
	m.MeasuredAt = &at
	for _, w := range []struct {
		name string
		win  Window
	}{{"before", in.Before}, {"after", in.After}} {
		if w.win.MissingDays > 0 {
			m.Status = MeasuredNotMeasurable
			m.Reason = fmt.Sprintf("%s has no data on %s of the %s window.", in.Account, days(w.win.MissingDays), w.name)
			return m
		}
	}
	m.Status = MeasuredDone
	month := analytics.MonthDays
	n := domain.DecimalOf(windowDays)
	v := in.Before.Cost.Quo(n).Sub(in.After.Cost.Quo(n)).Mul(month)
	m.Value = &v
	m.Caveats = slices.Clone(in.Caveats)
	b, a := in.Before, in.After
	if b.Quantity != nil && a.Quantity != nil && b.Unit == a.Unit && b.Quantity.Sign() > 0 && a.Quantity.Sign() > 0 {
		rateBefore, rateAfter := b.Cost.Quo(*b.Quantity), a.Cost.Quo(*a.Quantity)
		per := rateBefore.Sub(rateAfter).Mul(*a.Quantity).Quo(n).Mul(month)
		m.ValuePerUnit, m.Unit = &per, a.Unit
		change := a.Quantity.Sub(*b.Quantity).Quo(*b.Quantity)
		if change.AbsValue().CmpTo(usageChange) >= 0 {
			verb := "grew"
			if change.Sign() < 0 {
				verb = "fell"
			}
			m.Caveats = append(m.Caveats, fmt.Sprintf("Usage %s %s %% in the same period.", verb, change.AbsValue().Mul(hundred).Round(0)))
		}
	}
	levels := domain.Confidence("").Values()
	m.Confidence = levels[min(len(m.Caveats), len(levels)-1)]
	return m
}

func days(n int) string {
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}
