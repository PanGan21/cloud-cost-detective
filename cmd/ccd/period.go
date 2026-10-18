package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const periodHelp = `"last-N-days" such as "last-30-days", "this-month", "last-month", ` +
	`a month such as "2026-09", a day such as "2026-09-15", or "2026-09-01..2026-09-30". ` +
	`Relative periods end at the reference date of the workspace`

// parsePeriod reads a period. Relative periods end at the reference date
// (section 5.3.4, rule 1), so the same data gives the same result on any day.
func parsePeriod(s string, ref domain.Date) (domain.Period, error) {
	t := ref.Time()
	monthStart := domain.NewDate(t.Year(), t.Month(), 1)
	if from, to, ok := strings.Cut(s, ".."); ok {
		a, errA := domain.ParseDate(from)
		b, errB := domain.ParseDate(to)
		if errA != nil || errB != nil {
			return domain.Period{}, periodError(s)
		}
		return domain.NewPeriod(a, b)
	}
	if rest, ok := strings.CutPrefix(s, "last-"); ok {
		if days, ok := strings.CutSuffix(rest, "-days"); ok {
			n, err := strconv.Atoi(days)
			if err != nil || n < 1 {
				return domain.Period{}, periodError(s)
			}
			return domain.NewPeriod(ref.AddDays(1-n), ref)
		}
	}
	switch s {
	case "this-month":
		return domain.NewPeriod(monthStart, ref)
	case "last-month":
		// The last full month: the month of the reference date when the data reaches its last day.
		last := monthStart.AddDays(-1)
		if ref.AddDays(1).Time().Day() == 1 {
			last = ref
		}
		lt := last.Time()
		return domain.NewPeriod(domain.NewDate(lt.Year(), lt.Month(), 1), last)
	}
	if d, err := domain.ParseDate(s); err == nil {
		return domain.NewPeriod(d, d)
	}
	if m, err := time.Parse("2006-01", s); err == nil {
		first := domain.NewDate(m.Year(), m.Month(), 1)
		return domain.NewPeriod(first, domain.NewDate(m.Year(), m.Month()+1, 0))
	}
	return domain.Period{}, periodError(s)
}

func periodError(s string) error {
	return fmt.Errorf("%q is not a period: use %s", s, periodHelp)
}
