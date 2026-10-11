package analytics

import (
	"fmt"
	"math/big"

	"github.com/cockroachdb/apd/v3"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// scale is the number of decimal places of DECIMAL(38, 10) and of each result.
const scale = 10

// exact has enough digits for each sum, difference, and product of two
// DECIMAL(38, 10) values, so these operations never round. The Inexact trap
// makes a rounding an error.
var exact = func() *apd.Context {
	c := apd.BaseContext.WithPrecision(100)
	c.Traps |= apd.Inexact
	return c
}()

// must stops on an arithmetic error. Such an error means that a value is
// outside DECIMAL(38, 10), which the database and the ingestion do not allow.
func must(_ apd.Condition, err error) {
	if err != nil {
		panic(fmt.Sprintf("decimal arithmetic: %v", err))
	}
}

func add(a, b domain.Decimal) domain.Decimal {
	var r domain.Decimal
	must(exact.Add(&r.Decimal, &a.Decimal, &b.Decimal))
	return r
}

func sub(a, b domain.Decimal) domain.Decimal {
	var r domain.Decimal
	must(exact.Sub(&r.Decimal, &a.Decimal, &b.Decimal))
	return r
}

func mul(a, b domain.Decimal) domain.Decimal {
	var r domain.Decimal
	must(exact.Mul(&r.Decimal, &a.Decimal, &b.Decimal))
	return r
}

func absolute(a domain.Decimal) domain.Decimal {
	var r domain.Decimal
	r.Abs(&a.Decimal)
	return r
}

func isZero(d domain.Decimal) bool { return d.IsZero() }

func zero() domain.Decimal {
	var d domain.Decimal
	d.Decimal.SetFinite(0, -scale)
	return d
}

// quotient returns a / b rounded half-even to 10 decimal places. The
// division is exact before the one rounding. b must not be zero.
func quotient(a, b domain.Decimal) domain.Decimal {
	r := new(big.Rat).Quo(ratOf(&a.Decimal), ratOf(&b.Decimal))
	r.Mul(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(scale), nil)))
	q, m := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	twice := new(big.Int).Abs(m)
	twice.Lsh(twice, 1)
	if c := twice.Cmp(r.Denom()); c > 0 || (c == 0 && q.Bit(0) == 1) {
		if r.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	var d domain.Decimal
	d.Decimal.Coeff.SetMathBigInt(new(big.Int).Abs(q))
	d.Decimal.Exponent = -scale
	d.Decimal.Negative = q.Sign() < 0
	return d
}

func ratOf(d *apd.Decimal) *big.Rat {
	n := new(big.Int).Set(d.Coeff.MathBigInt())
	if d.Negative {
		n.Neg(n)
	}
	r := new(big.Rat).SetInt(n)
	p := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(abs(d.Exponent))), nil))
	if d.Exponent >= 0 {
		return r.Mul(r, p)
	}
	return r.Quo(r, p)
}

func abs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func parseDecimal(s string) (domain.Decimal, error) {
	d, err := domain.ParseDecimal(s)
	if err != nil {
		return domain.Decimal{}, fmt.Errorf("read a sum from the database: %w", err)
	}
	return d, nil
}
