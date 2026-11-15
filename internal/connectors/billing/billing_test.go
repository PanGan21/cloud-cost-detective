package billing

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func month(y int, m time.Month) time.Time { return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC) }

func TestWatchedMonths(t *testing.T) {
	cases := []struct {
		name    string
		now     time.Time
		history int
		want    []time.Time
	}{
		{"default in November", time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC), 3,
			[]time.Time{month(2026, 8), month(2026, 9), month(2026, 10), month(2026, 11)}},
		{"no history after day 15", time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC), 0, []time.Time{month(2026, 11)}},
		{"no history until day 15", time.Date(2026, 11, 15, 23, 0, 0, 0, time.UTC), 0, []time.Time{month(2026, 10), month(2026, 11)}},
		{"across a year", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), 1, []time.Time{month(2026, 12), month(2027, 1)}},
		{"month of the fetch start in UTC", time.Date(2026, 12, 1, 1, 0, 0, 0, time.FixedZone("x", 3*3600)), 0,
			[]time.Time{month(2026, 11)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := WatchedMonths(c.now, c.history)
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			for i := range got {
				if !got[i].Equal(c.want[i]) {
					t.Fatalf("got %v, want %v", got, c.want)
				}
			}
		})
	}
	from, to := Period(WatchedMonths(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), 3))
	if !from.Equal(month(2026, 8)) || !to.Equal(month(2026, 12)) {
		t.Fatalf("period %v to %v", from, to)
	}
}

func TestStateRoundTripAndChangeCheck(t *testing.T) {
	var s State
	sep, oct := month(2026, 9), month(2026, 10)
	check := map[string]string{"key": "a/manifest.json", "etag": "e1"}
	if !s.Changed(sep, check) {
		t.Fatal("a month with no item must count as changed")
	}
	s.SetCheck(oct, map[string]string{"key": "b", "etag": "e2"})
	s.SetCheck(sep, check)
	s.SetImport(sep, "imp-1", "fp-1")
	check["etag"] = "changed after the store"
	raw, err := s.Encode()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"months":[{"month":"2026-09","check":{"etag":"e1","key":"a/manifest.json"},"import_id":"imp-1","fingerprint":"fp-1"},` +
		`{"month":"2026-10","check":{"etag":"e2","key":"b"}}]}`
	if string(raw) != want {
		t.Fatalf("got %s\nwant %s", raw, want)
	}
	back, err := DecodeState(raw)
	if err != nil {
		t.Fatal(err)
	}
	if back.Changed(sep, map[string]string{"key": "a/manifest.json", "etag": "e1"}) {
		t.Fatal("the same check must not count as changed")
	}
	if !back.Changed(sep, map[string]string{"key": "a/manifest.json", "etag": "e9"}) {
		t.Fatal("another ETag must count as changed")
	}
	back.SetCheck(sep, map[string]string{"key": "c", "etag": "e3"})
	if it, _ := back.Get(sep); it.ImportID != "imp-1" || it.Fingerprint != "fp-1" {
		t.Fatalf("a new check must keep the import: %+v", it)
	}
	if empty, err := DecodeState(nil); err != nil || len(empty.Months) != 0 {
		t.Fatalf("empty state: %+v %v", empty, err)
	}
	if raw, _ := (State{}).Encode(); string(raw) != `{"months":[]}` {
		t.Fatalf("empty encode: %s", raw)
	}
	if _, err := DecodeState([]byte(`{"cpu":1`)); err == nil {
		t.Fatal("a broken state must fail")
	}
}

func TestLimit(t *testing.T) {
	l := Limit{Max: 10}
	if err := l.Take(11); !errors.Is(err, ErrFirstMonth) {
		t.Fatalf("first month: %v", err)
	}
	if err := l.Take(6); err != nil {
		t.Fatal(err)
	}
	if err := l.Take(4); err != nil {
		t.Fatal(err)
	}
	if err := l.Take(1); !errors.Is(err, ErrStop) {
		t.Fatalf("next month: %v", err)
	}
}

func TestGigabytes(t *testing.T) {
	for n, want := range map[int64]string{4_200_000_000: "4.2 GB", 4_150_000_001: "4.2 GB", 1: "0.1 GB", 20_000_000_000: "20.0 GB"} {
		if got := gigabytes(n); got != want {
			t.Errorf("gigabytes(%d) = %s, want %s", n, got, want)
		}
	}
	if err := CheckFreeSpace(t.TempDir(), 1, month(2026, 9)); err != nil {
		t.Fatal(err)
	}
	err := CheckFreeSpace(t.TempDir(), 1<<50, month(2026, 9))
	if err == nil || err.Error() != "The disk does not have 2251799.9 GB of free space for September 2026." {
		t.Fatalf("got %v", err)
	}
}

func TestReadingMessages(t *testing.T) {
	if got := ReadingFile("AWS billing export", month(2026, 9), 3, 12); got != "Reading AWS billing export: September 2026, file 3 of 12" {
		t.Errorf("got %q", got)
	}
	if got := ReadingMonth("Google Cloud billing export", month(2026, 9)); got != "Reading Google Cloud billing export: September 2026" {
		t.Errorf("got %q", got)
	}
	Progress(nil)("a nil function shows nothing")
}

func TestMonthsText(t *testing.T) {
	m := func(y int, mo time.Month) time.Time { return time.Date(y, mo, 1, 0, 0, 0, 0, time.UTC) }
	cases := []struct {
		months []time.Time
		want   string
	}{
		{nil, ""},
		{[]time.Time{m(2026, 9)}, "September 2026"},
		{[]time.Time{m(2026, 8), m(2026, 9)}, "August and September 2026"},
		{[]time.Time{m(2026, 7), m(2026, 8), m(2026, 9)}, "July, August, and September 2026"},
		{[]time.Time{m(2025, 12), m(2026, 1)}, "December 2025 and January 2026"},
	}
	for _, c := range cases {
		if got := MonthsText(c.months); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestOwnMonthsNeedAnImport(t *testing.T) {
	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	aug, sep, oct, nov := month(2026, 8), month(2026, 9), month(2026, 10), month(2026, 11)
	var s State
	for _, m := range []time.Time{aug, sep, oct, nov} {
		s.SetCheck(m, map[string]string{})
	}
	// August had no data, so it has no import. September has an import that another import also holds.
	s.SetImport(sep, "imp-sep", "fp")
	s.SetImport(oct, "imp-oct", "fp")
	held := func(_ context.Context, m time.Time) (bool, error) { return m.Equal(sep), nil }
	own, err := OwnMonths(context.Background(), now, 3, s, []time.Time{nov}, held)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(own, []time.Time{oct}) {
		t.Fatalf("own %v", own)
	}
	if got := EndNote(nil); got != AllHeldNote {
		t.Fatalf("note %q", got)
	}
}
