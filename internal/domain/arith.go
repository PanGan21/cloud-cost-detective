package domain

import "github.com/cockroachdb/apd/v3"

// arith has enough digits that sums, differences, and products of
// DECIMAL(38, 10) values are exact. A quotient rounds half-even to 34 digits.
var arith = func() *apd.Context {
	c := apd.BaseContext.WithPrecision(80)
	c.Rounding = apd.RoundHalfEven
	return c
}()

var quoContext = func() *apd.Context {
	c := apd.BaseContext.WithPrecision(34)
	c.Rounding = apd.RoundHalfEven
	return c
}()

// DecimalOf returns n as a Decimal.
func DecimalOf(n int64) Decimal {
	var d Decimal
	d.SetInt64(n)
	return d
}

// Add returns d + o.
func (d Decimal) Add(o Decimal) Decimal {
	var r Decimal
	// Finite operands with 80 digits of precision cannot fail.
	_, _ = arith.Add(&r.Decimal, &d.Decimal, &o.Decimal)
	return r
}

// Sub returns d − o.
func (d Decimal) Sub(o Decimal) Decimal {
	var r Decimal
	_, _ = arith.Sub(&r.Decimal, &d.Decimal, &o.Decimal)
	return r
}

// Mul returns d × o.
func (d Decimal) Mul(o Decimal) Decimal {
	var r Decimal
	_, _ = arith.Mul(&r.Decimal, &d.Decimal, &o.Decimal)
	return r
}

// Quo returns d ÷ o rounded half-even to 34 significant digits. o must not be zero.
func (d Decimal) Quo(o Decimal) Decimal {
	if o.IsZero() {
		panic("domain: Decimal.Quo by zero")
	}
	var r Decimal
	_, _ = quoContext.Quo(&r.Decimal, &d.Decimal, &o.Decimal)
	return r
}

// AbsValue returns |d|.
func (d Decimal) AbsValue() Decimal {
	var r Decimal
	r.Decimal.Abs(&d.Decimal)
	return r
}

// CmpTo returns -1, 0, or +1 when d is less than, equal to, or greater than o.
func (d Decimal) CmpTo(o Decimal) int { return d.Decimal.Cmp(&o.Decimal) }
