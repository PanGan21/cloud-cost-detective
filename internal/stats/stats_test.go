package stats

import (
	"errors"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func decimals(values ...string) []domain.Decimal {
	out := make([]domain.Decimal, len(values))
	for i, v := range values {
		out[i] = domain.MustDecimal(v)
	}
	return out
}

func equal(t *testing.T, name string, got domain.Decimal, want string) {
	t.Helper()
	if got.CmpTo(domain.MustDecimal(want)) != 0 {
		t.Errorf("%s: got %s, want %s", name, got, want)
	}
}

func TestMedian(t *testing.T) {
	equal(t, "odd count", Median(decimals("3", "1", "2")), "2")
	equal(t, "even count", Median(decimals("4", "1", "3", "2")), "2.5")
	equal(t, "one value", Median(decimals("-7.25")), "-7.25")
	equal(t, "money", Median(decimals("10.80", "11.20", "10.40", "86.40")), "11.00")
}

func TestMedianDoesNotChangeItsInput(t *testing.T) {
	in := decimals("3", "1", "2")
	Median(in)
	if in[0].String() != "3" || in[1].String() != "1" {
		t.Fatalf("Median sorted its input: %v", in)
	}
}

func TestMAD(t *testing.T) {
	// The example of the Wikipedia article "Median absolute deviation".
	equal(t, "wikipedia", MAD(decimals("1", "1", "2", "2", "4", "6", "9")), "1")
	equal(t, "no spread", MAD(decimals("5", "5", "5")), "0")
}

func TestModifiedZScore(t *testing.T) {
	base := decimals("1", "1", "2", "2", "4", "6", "9")
	s := ModifiedZScore(domain.MustDecimal("9"), base)
	if s.Unbounded {
		t.Fatal("got an unbounded score")
	}
	equal(t, "0.6745 × 7 ÷ 1", s.Value, "4.7215")
	equal(t, "below the median", ModifiedZScore(domain.MustDecimal("1"), base).Value, "-0.6745")

	// MAD is 0, so the score uses the mean absolute deviation 0.2: 2 ÷ (1.253314 × 0.2).
	s = ModifiedZScore(domain.MustDecimal("7"), decimals("5", "5", "5", "5", "6"))
	equal(t, "mean absolute deviation", s.Value.Round(6), "7.978846")
	if !s.AtLeast(domain.MustDecimal("3.5")) || s.AtLeast(domain.MustDecimal("8")) {
		t.Errorf("AtLeast is wrong for %s", s.Value)
	}
}

func TestModifiedZScoreWithNoSpread(t *testing.T) {
	flat := decimals("5", "5", "5")
	up := ModifiedZScore(domain.MustDecimal("6"), flat)
	if !up.Unbounded || !up.AtLeast(domain.MustDecimal("1000")) {
		t.Fatalf("an increase over a flat baseline: got %+v", up)
	}
	down := ModifiedZScore(domain.MustDecimal("4"), flat)
	if !down.Unbounded || down.AtLeast(domain.MustDecimal("-1000")) {
		t.Fatalf("a decrease under a flat baseline: got %+v", down)
	}
	same := ModifiedZScore(domain.MustDecimal("5"), flat)
	if same.Unbounded || !same.Value.IsZero() {
		t.Fatalf("the baseline value: got %+v", same)
	}
}

func points(xy ...string) []Point {
	var out []Point
	for i := 0; i < len(xy); i += 2 {
		out = append(out, Point{X: domain.MustDecimal(xy[i]), Y: domain.MustDecimal(xy[i+1])})
	}
	return out
}

func TestTheilSen(t *testing.T) {
	// y = 2x + 1, with one outlier at x = 4. The 10 slopes are 2 (6 times),
	// 24.75, 32.33..., 47.5, and 93, so the median is 2.
	slope, intercept, err := TheilSen(points("0", "1", "1", "3", "2", "5", "3", "7", "4", "100"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "slope", slope, "2")
	equal(t, "intercept", intercept, "1")

	slope, intercept, err = TheilSen(points("1", "10", "2", "9", "3", "8"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "falling slope", slope, "-1")
	equal(t, "falling intercept", intercept, "11")
}

func TestTheilSenNeedsTwoXValues(t *testing.T) {
	for _, p := range [][]Point{nil, points("1", "5"), points("1", "5", "1", "6")} {
		if _, _, err := TheilSen(p); !errors.Is(err, ErrTooFewPoints) {
			t.Errorf("%v: got %v, want ErrTooFewPoints", p, err)
		}
	}
}
