package domain

import (
	"fmt"
	"regexp"

	"github.com/cockroachdb/apd/v3"
)

// DecimalPattern is the only text form of a Decimal: plain notation, no
// exponent, no plus sign, and at least one digit before the point.
const DecimalPattern = `^-?[0-9]+(\.[0-9]+)?$`

var decimalText = regexp.MustCompile(DecimalPattern)

// Decimal is an exact decimal number. Its JSON form is a string, so that no
// JSON reader changes it into a floating-point number.
type Decimal struct {
	apd.Decimal
}

// ParseDecimal reads a decimal in the form of DecimalPattern.
func ParseDecimal(s string) (Decimal, error) {
	var d Decimal
	if err := d.UnmarshalText([]byte(s)); err != nil {
		return Decimal{}, err
	}
	return d, nil
}

// MustDecimal is ParseDecimal for constants in code and tests. It panics on bad input.
func MustDecimal(s string) Decimal {
	d, err := ParseDecimal(s)
	if err != nil {
		panic(err)
	}
	return d
}

// String returns the plain notation, for example "-12.50".
func (d Decimal) String() string {
	if d.IsZero() {
		// apd keeps the sign of zero, but "-0" is not a useful amount.
		var z apd.Decimal
		z.Abs(&d.Decimal)
		return z.Text('f')
	}
	return d.Text('f')
}

// MarshalText writes the plain notation.
func (d Decimal) MarshalText() ([]byte, error) {
	if d.Form != apd.Finite {
		return nil, fmt.Errorf("decimal %s is not a finite number", d.Decimal.String())
	}
	return []byte(d.String()), nil
}

// UnmarshalText reads the plain notation and rejects all other forms.
func (d *Decimal) UnmarshalText(b []byte) error {
	if !decimalText.Match(b) {
		return fmt.Errorf("%q is not a decimal number: use digits with an optional minus sign and decimal point, for example \"-12.50\"", b)
	}
	if _, _, err := d.SetString(string(b)); err != nil {
		return fmt.Errorf("read decimal %q: %w", b, err)
	}
	return nil
}

// Round returns d rounded half-even to the number of decimal places. Use it
// only to show a value, never in a calculation.
func (d Decimal) Round(places int) Decimal {
	var r Decimal
	c := apd.BaseContext.WithPrecision(100)
	c.Rounding = apd.RoundHalfEven
	// Quantize fails only when the result needs more than 100 digits, which DECIMAL(38, 10) cannot hold.
	if _, err := c.Quantize(&r.Decimal, &d.Decimal, int32(-places)); err != nil {
		return d
	}
	return r
}
