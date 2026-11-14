package detection

import (
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Account names the data of one billing account in one currency. Each rule
// reads the data of an account up to the reference date of that account. Thus
// new data of one account does not change the findings of another account
// (section 5.3.4).
type Account struct {
	Provider string
	ID       string
	Currency domain.Currency
}

// AccountCoverage is the data of one account in one currency.
type AccountCoverage struct {
	Account
	FirstDate     domain.Date
	DataEndDate   domain.Date
	ReferenceDate domain.Date
	// MissingDays are the days from the first date to the data end date with no data of the account in the currency.
	MissingDays []domain.Date
	// TotalsDays are the days whose records come from a quick start (section 5.4.2, "Origin kind").
	TotalsDays []domain.Date
}

// Lookback returns the days that event rules examine in the account: the
// lookback window that ends at the reference date of the account.
func (a AccountCoverage) Lookback(days int) domain.Period {
	return domain.Period{From: a.ReferenceDate.AddDays(1 - days), To: a.ReferenceDate}
}

// Covers reports whether the days of p are settled days of the account.
func (a AccountCoverage) Covers(p domain.Period) bool {
	return a.FirstDate.Compare(p.From) <= 0 && p.To.Compare(a.ReferenceDate) <= 0
}

// Accounts returns the coverage of each account and currency with at least
// one settled day. dates come from analytics (section 5.3.4), with the days
// with data of each account and currency.
func Accounts(dates []analytics.AccountDates) []AccountCoverage {
	var out []AccountCoverage
	for _, d := range dates {
		a := Account{Provider: d.Provider, ID: d.BillingAccountID, Currency: d.Currency}
		c := AccountCoverage{
			Account: a, FirstDate: d.FirstDate, DataEndDate: d.DataEndDate, ReferenceDate: d.ReferenceDate, MissingDays: []domain.Date{},
			TotalsDays: d.TotalsDays,
		}
		if c.ReferenceDate.Compare(c.FirstDate) < 0 {
			continue
		}
		have := d.Days
		for day, i := c.FirstDate, 0; day.Compare(c.DataEndDate) <= 0; day = day.AddDays(1) {
			for i < len(have) && have[i].Compare(day) < 0 {
				i++
			}
			if i == len(have) || have[i].Compare(day) != 0 {
				c.MissingDays = append(c.MissingDays, day)
			}
		}
		out = append(out, c)
	}
	return out
}

// AccountOf returns the account and currency of a finding scope, and false
// when the scope has no single account or currency.
func AccountOf(s domain.Scope) (Account, bool) {
	var a Account
	for _, f := range s.Filters {
		if len(f.Values) != 1 {
			continue
		}
		switch f.Dimension {
		case domain.DimensionProvider:
			a.Provider = f.Values[0]
		case domain.DimensionBillingAccount:
			a.ID = f.Values[0]
		}
	}
	if len(s.Currencies) != 1 || a.Provider == "" || a.ID == "" {
		return Account{}, false
	}
	a.Currency = s.Currencies[0]
	return a, true
}
