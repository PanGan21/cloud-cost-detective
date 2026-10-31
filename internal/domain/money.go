package domain

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/cockroachdb/apd/v3"
)

// CurrencyPattern is the form of an ISO 4217 alphabetic code.
const CurrencyPattern = `^[A-Z]{3}$`

var currencyText = regexp.MustCompile(CurrencyPattern)

// Currency is an ISO 4217 alphabetic code, for example "USD".
type Currency string

// ParseCurrency checks the form of an ISO 4217 code.
func ParseCurrency(s string) (Currency, error) {
	if !currencyText.MatchString(s) {
		// The text does not repeat the value, because an API error never repeats a request value (section 10.1).
		return "", errors.New("the currency is not an ISO 4217 code: use three capital letters, for example \"USD\"")
	}
	return Currency(s), nil
}

// UnmarshalText reads a currency code and rejects other text.
func (c *Currency) UnmarshalText(b []byte) error {
	parsed, err := ParseCurrency(string(b))
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// ErrCurrencyMismatch is the error for arithmetic on two different currencies.
var ErrCurrencyMismatch = errors.New("amounts have different currencies")

// moneyContext matches DECIMAL(38, 10). The Inexact trap makes a sum that
// does not fit fail instead of rounding.
var moneyContext = func() *apd.Context {
	c := apd.BaseContext.WithPrecision(38)
	c.Traps |= apd.Inexact
	return c
}()

// Money is an exact amount in one currency. Its JSON form is
// {"amount": "412.2000000000", "currency": "USD"}.
// Treat a Money value as immutable: Add and Sub return new values.
type Money struct {
	Amount   Decimal  `json:"amount"`
	Currency Currency `json:"currency"`
}

// ParseMoney reads an amount in plain decimal notation and a currency code.
func ParseMoney(amount, currency string) (Money, error) {
	a, err := ParseDecimal(amount)
	if err != nil {
		return Money{}, err
	}
	c, err := ParseCurrency(currency)
	if err != nil {
		return Money{}, err
	}
	return Money{Amount: a, Currency: c}, nil
}

// MustMoney is ParseMoney for constants in code and tests. It panics on bad input.
func MustMoney(amount, currency string) Money {
	m, err := ParseMoney(amount, currency)
	if err != nil {
		panic(err)
	}
	return m
}

// Add returns m + o. It fails if the currencies differ.
func (m Money) Add(o Money) (Money, error) {
	return m.apply(o, "add", moneyContext.Add)
}

// Sub returns m - o. It fails if the currencies differ.
func (m Money) Sub(o Money) (Money, error) {
	return m.apply(o, "subtract", moneyContext.Sub)
}

func (m Money) apply(o Money, verb string, op func(d, x, y *apd.Decimal) (apd.Condition, error)) (Money, error) {
	if m.Currency != o.Currency {
		return Money{}, fmt.Errorf("%s %s and %s: %w", verb, m, o, ErrCurrencyMismatch)
	}
	r := Money{Currency: m.Currency}
	if _, err := op(&r.Amount.Decimal, &m.Amount.Decimal, &o.Amount.Decimal); err != nil {
		return Money{}, fmt.Errorf("%s %s and %s: %w", verb, m, o, err)
	}
	return r, nil
}

// Rounded returns the amount rounded half-even to the minor units of the
// currency. Use it only to show a value, never in a calculation.
func (m Money) Rounded() Decimal {
	return m.Amount.Round(m.Currency.MinorUnits())
}

// String returns the amount and the currency, for example "12.50 USD".
func (m Money) String() string {
	return m.Amount.String() + " " + string(m.Currency)
}
