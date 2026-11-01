package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

func TestMoneyJSONRoundTrip(t *testing.T) {
	in := `{"amount":"412.2000000000","currency":"USD"}`
	var m Money
	if err := json.Unmarshal([]byte(in), &m); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("got %s, want %s", out, in)
	}
}

func TestMoneyJSONRejectsBadInput(t *testing.T) {
	for _, in := range []string{
		`{"amount":412.2,"currency":"USD"}`,
		`{"amount":"1e3","currency":"USD"}`,
		`{"amount":"NaN","currency":"USD"}`,
		`{"amount":"Infinity","currency":"USD"}`,
		`{"amount":".5","currency":"USD"}`,
		`{"amount":"+5","currency":"USD"}`,
		`{"amount":"","currency":"USD"}`,
		`{"amount":"1.00","currency":"usd"}`,
		`{"amount":"1.00","currency":"US"}`,
	} {
		var m Money
		if err := json.Unmarshal([]byte(in), &m); err == nil {
			t.Errorf("%s: got %v, want an error", in, m)
		}
	}
}

func TestMoneyNegativeZeroIsZero(t *testing.T) {
	m, err := MustMoney("1.50", "EUR").Sub(MustMoney("1.50", "EUR"))
	if err != nil {
		t.Fatal(err)
	}
	m.Amount.Negative = true
	if got := m.String(); got != "0.00 EUR" {
		t.Fatalf("got %q, want %q", got, "0.00 EUR")
	}
}

func TestMoneyArithmeticRejectsMixedCurrencies(t *testing.T) {
	usd, eur := MustMoney("1", "USD"), MustMoney("1", "EUR")
	if _, err := usd.Add(eur); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Add: got %v, want ErrCurrencyMismatch", err)
	}
	if _, err := usd.Sub(eur); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Sub: got %v, want ErrCurrencyMismatch", err)
	}
}

func TestMoneyAddIsExact(t *testing.T) {
	sum, err := MustMoney("0.1", "USD").Add(MustMoney("0.2", "USD"))
	if err != nil {
		t.Fatal(err)
	}
	if got := sum.Amount.String(); got != "0.3" {
		t.Fatalf("got %s, want 0.3", got)
	}
}

func TestMoneyAddFailsInsteadOfRounding(t *testing.T) {
	big := MustMoney("9999999999999999999999999999.0000000000", "USD")
	tiny := MustMoney("0.00000000001", "USD")
	if _, err := big.Add(tiny); err == nil {
		t.Fatal("got no error for a sum with more than 38 digits")
	}
}

// amountText makes amounts that fit DECIMAL(38, 10).
func amountText(t *rapid.T, label string) string {
	whole := rapid.Int64Range(-1e15, 1e15).Draw(t, label+"_whole")
	frac := rapid.Int64Range(0, 9_999_999_999).Draw(t, label+"_frac")
	sign := ""
	if whole == 0 && frac != 0 && rapid.Bool().Draw(t, label+"_neg") {
		sign = "-"
	}
	return fmt.Sprintf("%s%d.%010d", sign, whole, frac)
}

func TestMoneyAddThenSubGivesOriginal(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := MustMoney(amountText(t, "a"), "USD")
		b := MustMoney(amountText(t, "b"), "USD")
		sum, err := a.Add(b)
		if err != nil {
			t.Fatal(err)
		}
		back, err := sum.Sub(b)
		if err != nil {
			t.Fatal(err)
		}
		if back.Amount.Cmp(&a.Amount.Decimal) != 0 {
			t.Fatalf("(%s + %s) - %s = %s", a, b, b, back)
		}
	})
}

func TestMoneyTextRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := MustMoney(amountText(t, "m"), "JPY")
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var back Money
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		if back.Amount.Cmp(&m.Amount.Decimal) != 0 || back.Currency != m.Currency {
			t.Fatalf("got %s, want %s", back, m)
		}
	})
}

func TestRoundedUsesTheMinorUnitsHalfEven(t *testing.T) {
	for _, c := range []struct{ amount, currency, want string }{
		{"412.2050000000", "USD", "412.20"},
		{"412.2150000000", "USD", "412.22"},
		{"-0.0050000000", "USD", "0.00"},
		{"1234.5000000000", "JPY", "1234"},
		{"1.2345000000", "BHD", "1.234"},
	} {
		if got := MustMoney(c.amount, c.currency).Rounded().String(); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.amount, c.currency, got, c.want)
		}
	}
}

func TestKnownCurrencies(t *testing.T) {
	if !Currency("EUR").Known() || Currency("XYZ").Known() || Currency("JPY").MinorUnits() != 0 {
		t.Fatal("the ISO 4217 table is wrong")
	}
}

func TestSafeCSVText(t *testing.T) {
	for in, want := range map[string]string{"=1+1": "'=1+1", "+x": "'+x", "-x": "'-x", "-5": "-5", "-5.25": "-5.25", "-2+3": "'-2+3", "@x": "'@x", "\tx": "'\tx", "plain": "plain", "": ""} {
		if got := SafeCSVText(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
