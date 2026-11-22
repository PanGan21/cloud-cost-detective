package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestMoneyGroupsThousands(t *testing.T) {
	for _, tc := range []struct{ amount, currency, want string }{
		{"4326.0411", "USD", "4,326.04 USD"},
		{"-1234567.5", "EUR", "-1,234,567.50 EUR"},
		{"999.999", "USD", "1,000.00 USD"},
		{"12", "USD", "12.00 USD"},
		{"123456", "JPY", "123,456 JPY"},
		{"-0.001", "USD", "0.00 USD"},
	} {
		if got := money(domain.MustMoney(tc.amount, tc.currency)); got != tc.want {
			t.Errorf("money(%s %s) = %q, want %q", tc.amount, tc.currency, got, tc.want)
		}
	}
}

func TestChangeRatioSaysNewWithoutAnEarlierAmount(t *testing.T) {
	ratio := domain.MustDecimal("0.2743")
	for _, tc := range []struct {
		a     string
		ratio *domain.Decimal
		want  string
	}{
		{"100", &ratio, " (27.4 %)"},
		{"0", nil, " (new)"},
		{"12.5", nil, ""},
		{"-100", &ratio, ""},
	} {
		if got := changeRatio(domain.MustMoney(tc.a, "EUR"), tc.ratio); got != tc.want {
			t.Errorf("changeRatio(%s) = %q, want %q", tc.a, got, tc.want)
		}
	}
}

func TestTableMeasuresTheCleanedCells(t *testing.T) {
	var b strings.Builder
	tw := newTable(&b)
	fmt.Fprintln(tw, "NAME\tSTATE")
	fmt.Fprintln(tw, "a\x1bb\u200b\tOn")
	if err := tw.Flush(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(b.String(), "\n")
	if strings.Index(lines[0], "STATE") != strings.Index(lines[1], "On") || strings.ContainsAny(lines[1], "\x1b\u200b") {
		t.Fatalf("got:\n%q", b.String())
	}
}
