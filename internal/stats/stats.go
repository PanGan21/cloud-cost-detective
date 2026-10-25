// Package stats has the explainable statistics that the rules use: median,
// median absolute deviation (MAD), modified z-score, and Theil-Sen slope. All
// values are exact decimals, so money never becomes a floating-point number.
package stats

import (
	"errors"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var (
	two = domain.DecimalOf(2)
	// zFactor is 0.6745, the 75th percentile of the standard normal
	// distribution, so that the score of normal data compares with a z-score.
	zFactor = domain.MustDecimal("0.6745")
	// meanADFactor is 1.253314 (√(π/2)), the factor for the mean absolute
	// deviation when the MAD is zero (Iglewicz and Hoaglin).
	meanADFactor = domain.MustDecimal("1.253314")
)

// Median returns the middle value, or the mean of the two middle values. values must not be empty.
func Median(values []domain.Decimal) domain.Decimal {
	if len(values) == 0 {
		panic("stats: median of no values")
	}
	sorted := slices.SortedFunc(slices.Values(values), domain.Decimal.CmpTo)
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return sorted[n/2-1].Add(sorted[n/2]).Quo(two)
}

// MAD returns the median absolute deviation from the median. values must not be empty.
func MAD(values []domain.Decimal) domain.Decimal {
	return Median(deviations(values, Median(values)))
}

func deviations(values []domain.Decimal, center domain.Decimal) []domain.Decimal {
	out := make([]domain.Decimal, len(values))
	for i, v := range values {
		out[i] = v.Sub(center).AbsValue()
	}
	return out
}

// Score is a modified z-score. When all baseline values are equal, the
// score of a different value has no bound. Then Unbounded is true and Value
// is +1 or -1 for its direction.
type Score struct {
	Value     domain.Decimal
	Unbounded bool
}

// AtLeast reports whether the score is at or above the limit.
func (s Score) AtLeast(limit domain.Decimal) bool {
	if s.Unbounded {
		return s.Value.Sign() > 0
	}
	return s.Value.CmpTo(limit) >= 0
}

// ModifiedZScore returns 0.6745 × (x − median) ÷ MAD of the baseline. When
// the MAD is zero, it uses (x − median) ÷ (1.253314 × mean absolute deviation).
// baseline must not be empty.
func ModifiedZScore(x domain.Decimal, baseline []domain.Decimal) Score {
	median := Median(baseline)
	diff := x.Sub(median)
	if mad := MAD(baseline); !mad.IsZero() {
		return Score{Value: zFactor.Mul(diff).Quo(mad)}
	}
	if meanAD := mean(deviations(baseline, median)); !meanAD.IsZero() {
		return Score{Value: diff.Quo(meanADFactor.Mul(meanAD))}
	}
	if diff.IsZero() {
		return Score{Value: diff}
	}
	return Score{Value: domain.DecimalOf(int64(diff.Sign())), Unbounded: true}
}

func mean(values []domain.Decimal) domain.Decimal {
	sum := domain.DecimalOf(0)
	for _, v := range values {
		sum = sum.Add(v)
	}
	return sum.Quo(domain.DecimalOf(int64(len(values))))
}

// Point is one value Y at position X, for example the cost of week X.
type Point struct {
	X, Y domain.Decimal
}

// ErrTooFewPoints is the error of a slope with less than two distinct X values.
var ErrTooFewPoints = errors.New("stats: a slope needs at least two points with different X values")

// TheilSen returns the median of the slopes between all pairs of points with
// different X values, and the intercept: the median of Y − slope × X. One
// outlier changes neither of them much.
func TheilSen(points []Point) (slope, intercept domain.Decimal, err error) {
	var slopes []domain.Decimal
	for i := range points {
		for j := i + 1; j < len(points); j++ {
			dx := points[j].X.Sub(points[i].X)
			if dx.IsZero() {
				continue
			}
			slopes = append(slopes, points[j].Y.Sub(points[i].Y).Quo(dx))
		}
	}
	if len(slopes) == 0 {
		return domain.Decimal{}, domain.Decimal{}, ErrTooFewPoints
	}
	slope = Median(slopes)
	rest := make([]domain.Decimal, len(points))
	for i, p := range points {
		rest[i] = p.Y.Sub(slope.Mul(p.X))
	}
	return slope, Median(rest), nil
}
