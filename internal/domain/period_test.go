package domain

import (
	"encoding/json"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestPeriodDaysAcrossDaylightSavingChange(t *testing.T) {
	p, err := NewPeriod(MustDate("2026-10-20"), MustDate("2026-11-10"))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Days(); got != 22 {
		t.Fatalf("got %d days, want 22", got)
	}
}

func TestPeriodOneDay(t *testing.T) {
	d := MustDate("2026-02-28")
	p, err := NewPeriod(d, d)
	if err != nil {
		t.Fatal(err)
	}
	if p.Days() != 1 || !p.Contains(d) || p.Contains(d.AddDays(1)) || p.Contains(d.AddDays(-1)) {
		t.Fatalf("one-day period %v is wrong", p)
	}
}

func TestPeriodJSON(t *testing.T) {
	var p Period
	if err := json.Unmarshal([]byte(`{"from":"2026-09-01","to":"2026-09-30"}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.Days() != 30 {
		t.Fatalf("got %d days, want 30", p.Days())
	}
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"from":"2026-09-01","to":"2026-09-30"}` {
		t.Fatalf("got %s", out)
	}
	for _, in := range []string{
		`{"from":"2026-09-30","to":"2026-09-01"}`,
		`{"from":"2026-09-01"}`,
		`{"from":"2026-9-1","to":"2026-09-30"}`,
		`{"from":"2026-02-30","to":"2026-03-01"}`,
	} {
		if err := json.Unmarshal([]byte(in), &p); err == nil {
			t.Errorf("%s: got no error", in)
		}
	}
}

func TestDateDaysUntilMatchesAddDays(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		start := NewDate(rapid.IntRange(1970, 2100).Draw(t, "year"), time.Month(rapid.IntRange(1, 12).Draw(t, "month")), rapid.IntRange(1, 28).Draw(t, "day"))
		n := rapid.IntRange(-5000, 5000).Draw(t, "n")
		if got := start.DaysUntil(start.AddDays(n)); got != n {
			t.Fatalf("%s + %d days: DaysUntil gives %d", start, n, got)
		}
	})
}
