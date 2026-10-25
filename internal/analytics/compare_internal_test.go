package analytics

import (
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func dec(t *testing.T, s string) domain.Decimal {
	t.Helper()
	d, err := parseDecimal(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDataDayAverages(t *testing.T) {
	g := groupKey{currency: "USD", kind: domain.CostKindActual}
	if v := dataDayAverages(g, dec(t, "10"), dec(t, "20"), 0, 5); v != nil {
		t.Errorf("no days with data in period A: got %+v, want nil", v)
	}
	if v := dataDayAverages(g, dec(t, "10"), dec(t, "20"), 5, 0); v != nil {
		t.Errorf("no days with data in period B: got %+v, want nil", v)
	}
	v := dataDayAverages(g, dec(t, "0"), dec(t, "20"), 4, 5)
	if v == nil || v.RelativeChange != nil || v.Change.Amount.String() != "4.0000000000" {
		t.Errorf("zero average in period A: got %+v, want a change of 4 and no relative change", v)
	}
}

// Equal sizes keep the values in name order, so the same data always gives the same rows.
func TestRankByChangeBreaksTiesByValue(t *testing.T) {
	p := func(v, a, b string) pair { return pair{key: dimKey{value: v}, a: dec(t, a), b: dec(t, b)} }
	items := []pair{p("c", "10", "12"), p("b", "12", "10"), p("a", "10", "12"), p("d", "1", "1")}
	top, rest, _ := rankByChange(items, 2)
	if len(top) != 2 || top[0].key.value != "a" || top[1].key.value != "b" || len(rest) != 2 || rest[0].key.value != "c" {
		t.Fatalf("got top %+v and rest %+v", top, rest)
	}
}

func TestSameDaysOfAMonthThatIsNotComplete(t *testing.T) {
	sep := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	oct := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	a, b, same := SameDays(sep, oct, domain.MustDate("2026-10-08"))
	if !same || a.To.String() != "2026-09-08" || b.To.String() != "2026-10-08" {
		t.Fatalf("got %v %v %v", a, b, same)
	}
	feb := domain.Period{From: domain.MustDate("2026-02-01"), To: domain.MustDate("2026-02-28")}
	mar := domain.Period{From: domain.MustDate("2026-03-01"), To: domain.MustDate("2026-03-31")}
	if a, _, _ := SameDays(feb, mar, domain.MustDate("2026-03-30")); a.To.String() != "2026-02-28" {
		t.Fatalf("got %v", a)
	}
	if _, _, same := SameDays(sep, oct, domain.MustDate("2026-10-31")); same {
		t.Fatal("a complete month compares the whole months")
	}
}
