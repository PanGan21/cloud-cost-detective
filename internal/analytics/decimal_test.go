package analytics

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestQuotientRoundsHalfEvenOnce(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"1", "3", "0.3333333333"},
		{"2", "3", "0.6666666667"},
		{"-2", "3", "-0.6666666667"},
		{"0.00000000005", "1", "0.0000000000"},
		{"0.00000000015", "1", "0.0000000002"},
		{"-0.00000000025", "1", "-0.0000000002"},
		{"255", "31", "8.2258064516"},
		{"82", "255", "0.3215686275"},
	} {
		got := quotient(domain.MustDecimal(c.a), domain.MustDecimal(c.b))
		if got.String() != c.want {
			t.Errorf("%s / %s: got %s, want %s", c.a, c.b, got, c.want)
		}
	}
}

func genDecimal(t *rapid.T, label string, minUnits, maxUnits int64) domain.Decimal {
	v := rapid.Int64Range(minUnits, maxUnits).Draw(t, label)
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	return domain.MustDecimal(fmt.Sprintf("%s%d.%04d", sign, v/10000, v%10000))
}

// The sum of the volume effect, the price effect, and the new or removed
// items equals the total change exactly (section 10.4).
func TestPropertySplitAddsUpToTheChange(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "skus")
		skus := make([]skuStat, n)
		change := zero()
		for i := range skus {
			s := skuStat{costA: zero(), costB: zero(), qtyA: zero(), qtyB: zero(), unitA: "h", unitB: "h", unitCountA: 1, unitCountB: 1}
			switch rapid.IntRange(0, 2).Draw(t, fmt.Sprintf("kind %d", i)) {
			case 0:
				s.costA, s.qtyA, s.rowsA, s.qtyRowsA = genDecimal(t, "costA", -1e9, 1e12), genDecimal(t, "qtyA", 1, 1e10), 1, 1
				s.costB, s.qtyB, s.rowsB, s.qtyRowsB = genDecimal(t, "costB", -1e9, 1e12), genDecimal(t, "qtyB", 0, 1e10), 1, 1
			case 1:
				s.costA, s.rowsA = genDecimal(t, "only A", -1e9, 1e12), 1
			default:
				s.costB, s.rowsB = genDecimal(t, "only B", -1e9, 1e12), 1
			}
			change = add(change, sub(s.costB, s.costA))
			skus[i] = s
		}
		got := split(groupKey{currency: "USD", kind: domain.CostKindActual}, skus)
		if !got.Available {
			t.Fatalf("split not available: %+v", got)
		}
		sum := add(add(got.Volume.Amount, got.Price.Amount), got.NewOrRemoved.Amount)
		if sum.Cmp(&change.Decimal) != 0 {
			t.Fatalf("volume %s + price %s + new %s = %s, want %s", got.Volume.Amount, got.Price.Amount, got.NewOrRemoved.Amount, sum, change)
		}
	})
}

func TestSplitIsNotAvailableWithoutQuantityOrWithOtherUnits(t *testing.T) {
	both := skuStat{costA: domain.MustDecimal("10"), costB: domain.MustDecimal("12"), qtyA: domain.MustDecimal("5"), qtyB: domain.MustDecimal("5"),
		rowsA: 1, rowsB: 1, qtyRowsA: 1, qtyRowsB: 1, unitCountA: 1, unitCountB: 1, unitA: "h", unitB: "h"}
	g := groupKey{currency: "USD", kind: domain.CostKindActual}
	noQty := both
	noQty.qtyRowsB = 0
	if s := split(g, []skuStat{noQty}); s.Available || s.Reason != SplitNoQuantity {
		t.Errorf("got %+v", s)
	}
	units := both
	units.unitB = "GB"
	if s := split(g, []skuStat{units}); s.Available || s.Reason != SplitUnitMismatch {
		t.Errorf("got %+v", s)
	}
	s := split(g, []skuStat{both})
	if !s.Available || s.Price.Amount.String() != "2.0000000000" || !s.Volume.Amount.IsZero() {
		t.Errorf("got %+v", s)
	}
}

func TestBuckets(t *testing.T) {
	p := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-10-03")}
	for grain, want := range map[domain.Grain][]string{
		domain.GrainWeek:  {"2026-09-01..2026-09-06", "2026-09-07..2026-09-13", "2026-09-14..2026-09-20", "2026-09-21..2026-09-27", "2026-09-28..2026-10-03"},
		domain.GrainMonth: {"2026-09-01..2026-09-30", "2026-10-01..2026-10-03"},
	} {
		var got []string
		for _, b := range buckets(p, grain, false) {
			got = append(got, b.start.String()+".."+b.end.String())
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", grain, got, want)
		}
	}
	if n := len(buckets(p, domain.GrainDay, false)); n != 33 {
		t.Errorf("got %d day buckets, want 33", n)
	}
	var rolling []string
	for _, b := range buckets(p, domain.GrainWeek, true) {
		rolling = append(rolling, b.start.String()+".."+b.end.String())
	}
	want := []string{"2026-09-01..2026-09-07", "2026-09-08..2026-09-14", "2026-09-15..2026-09-21", "2026-09-22..2026-09-28", "2026-09-29..2026-10-03"}
	if fmt.Sprint(rolling) != fmt.Sprint(want) {
		t.Errorf("rolling weeks: got %v, want %v", rolling, want)
	}
}

// chargeDays returns the amounts by date, sorted by date.
func chargeDays(amounts map[string]string) []ChargeDay {
	dates := slices.Sorted(maps.Keys(amounts))
	out := make([]ChargeDay, len(dates))
	for i, d := range dates {
		out[i] = ChargeDay{Date: domain.MustDate(d), Amount: domain.MustDecimal(amounts[d])}
	}
	return out
}

func TestIsRecurring(t *testing.T) {
	for name, c := range map[string]struct {
		days map[string]string
		want bool
	}{
		"monthly fee":         {map[string]string{"2026-07-01": "150", "2026-08-01": "150", "2026-09-01": "150"}, true},
		"one day late":        {map[string]string{"2026-07-01": "150", "2026-08-02": "160", "2026-09-01": "150"}, true},
		"two months only":     {map[string]string{"2026-08-01": "150", "2026-09-01": "150"}, false},
		"amount changes much": {map[string]string{"2026-07-01": "150", "2026-08-01": "200", "2026-09-01": "150"}, false},
		"three days a month":  {map[string]string{"2026-07-01": "1", "2026-07-02": "1", "2026-07-03": "1", "2026-08-01": "1", "2026-09-01": "1"}, false},
		"other day of month":  {map[string]string{"2026-06-30": "150", "2026-07-02": "150", "2026-08-01": "150", "2026-09-01": "150"}, false},
	} {
		if got := IsRecurring(chargeDays(c.days)); got != c.want {
			t.Errorf("%s: got %t, want %t", name, got, c.want)
		}
	}
}

func TestMissingDays(t *testing.T) {
	days := []domain.Date{domain.MustDate("2026-09-01"), domain.MustDate("2026-09-03")}
	got := missingDays(days, domain.MustDate("2026-09-01"), domain.MustDate("2026-09-04"))
	if fmt.Sprint(got) != "[2026-09-02 2026-09-04]" {
		t.Fatalf("got %v", got)
	}
}
