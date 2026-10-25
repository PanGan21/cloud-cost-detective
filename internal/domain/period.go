package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

const dateLayout = "2006-01-02"

// Date is a calendar date with no time zone, for example a charge date.
// Its text form is "2006-01-02".
type Date struct {
	t time.Time
}

// NewDate returns the date for a year, a month, and a day. It normalizes
// values out of range the same way as time.Date.
func NewDate(year int, month time.Month, day int) Date {
	return Date{t: time.Date(year, month, day, 0, 0, 0, 0, time.UTC)}
}

// ParseDate reads a date in the form "2006-01-02".
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Date{}, fmt.Errorf("%q is not a date: use the form YYYY-MM-DD, for example \"2026-09-30\"", s)
	}
	return Date{t: t}, nil
}

// MustDate is ParseDate for constants in code and tests. It panics on bad input.
func MustDate(s string) Date {
	d, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

// DateOf returns the calendar date of t in the location of t.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return NewDate(y, m, d)
}

// Time returns the date as midnight UTC.
func (d Date) Time() time.Time { return d.t }

// Midnight returns the start of the date in loc.
func (d Date) Midnight(loc *time.Location) time.Time {
	y, m, day := d.t.Date()
	return time.Date(y, m, day, 0, 0, 0, 0, loc)
}

// IsZero reports whether d is the zero Date.
func (d Date) IsZero() bool { return d.t.IsZero() }

// String returns the form "2006-01-02".
func (d Date) String() string { return d.t.Format(dateLayout) }

// MarshalText writes the form "2006-01-02".
func (d Date) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText reads the form "2006-01-02".
func (d *Date) UnmarshalText(b []byte) error {
	parsed, err := ParseDate(string(b))
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// AddDays returns the date n days later, or earlier if n is negative.
func (d Date) AddDays(n int) Date { return Date{t: d.t.AddDate(0, 0, n)} }

// Compare returns -1, 0, or +1 when d is before, equal to, or after o.
func (d Date) Compare(o Date) int { return d.t.Compare(o.t) }

// DaysUntil returns the number of days from d to o. It is negative if o is before d.
func (d Date) DaysUntil(o Date) int {
	// Both values are midnight UTC, so the difference is a whole number of days.
	return int((o.t.Unix() - d.t.Unix()) / 86400)
}

// Period is a range of calendar dates. Both From and To are part of it.
type Period struct {
	From Date `json:"from"`
	To   Date `json:"to"`
}

// NewPeriod returns the period from one date to another. From must not be after To.
func NewPeriod(from, to Date) (Period, error) {
	if from.Compare(to) > 0 {
		return Period{}, fmt.Errorf("period starts on %s, after its end on %s: give the earlier date first", from, to)
	}
	return Period{From: from, To: to}, nil
}

// Days returns the number of calendar days in the period.
func (p Period) Days() int { return p.From.DaysUntil(p.To) + 1 }

// Equal reports whether both periods have the same first and last day.
func (p Period) Equal(q Period) bool {
	return p.From.Compare(q.From) == 0 && p.To.Compare(q.To) == 0
}

// Contains reports whether the date is in the period.
func (p Period) Contains(d Date) bool {
	return p.From.Compare(d) <= 0 && d.Compare(p.To) <= 0
}

// UnmarshalJSON reads a period and rejects one that ends before it starts.
func (p *Period) UnmarshalJSON(b []byte) error {
	var raw struct {
		From *Date `json:"from"`
		To   *Date `json:"to"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if raw.From == nil || raw.To == nil {
		return fmt.Errorf("period needs both \"from\" and \"to\" dates")
	}
	parsed, err := NewPeriod(*raw.From, *raw.To)
	if err != nil {
		return err
	}
	*p = parsed
	return nil
}
