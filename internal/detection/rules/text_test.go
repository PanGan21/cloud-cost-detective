package rules

import (
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// A score of 160.94 is not exact, so it shows as 161. A small score keeps one decimal place.
func TestRoundTimes(t *testing.T) {
	for in, want := range map[string]string{"160.94": "161", "9.94": "9.9", "3.46": "3.5"} {
		if got := roundTimes(domain.MustDecimal(in)).String(); got != want {
			t.Errorf("roundTimes(%s) = %s, want %s", in, got, want)
		}
	}
}
