package domain

import "testing"

func TestDecimalArithmetic(t *testing.T) {
	a, b := MustDecimal("412.2000000000"), MustDecimal("-0.0000000001")
	for name, c := range map[string]struct{ got, want Decimal }{
		"add":      {a.Add(b), MustDecimal("412.1999999999")},
		"sub":      {a.Sub(b), MustDecimal("412.2000000001")},
		"mul":      {MustDecimal("0.03").Mul(MustDecimal("1440")), MustDecimal("43.2")},
		"quo":      {MustDecimal("1").Quo(MustDecimal("4")), MustDecimal("0.25")},
		"abs":      {b.AbsValue(), MustDecimal("0.0000000001")},
		"of int":   {DecimalOf(-7), MustDecimal("-7")},
		"big sums": {MustDecimal("9999999999999999999999999999.9999999999").Add(MustDecimal("0.0000000001")), MustDecimal("10000000000000000000000000000")},
	} {
		if c.got.CmpTo(c.want) != 0 {
			t.Errorf("%s: got %s, want %s", name, c.got, c.want)
		}
	}
	// One third rounds half-even to 34 significant digits.
	if got := MustDecimal("1").Quo(MustDecimal("3")).String(); got != "0.3333333333333333333333333333333333" {
		t.Errorf("1 ÷ 3: got %s", got)
	}
}

func TestDecimalQuoByZeroPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	MustDecimal("1").Quo(MustDecimal("0"))
}
