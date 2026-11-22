package analytics_test

import (
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestCheckPeriodsNamesThePeriodThatEndsBeforeItStarts(t *testing.T) {
	for body, want := range map[string]string{
		`{"period": {"from": "2026-10-31", "to": "2026-10-01"}}`:                                                                    "period.to must not be before period.from.",
		`{"period": {"from": "2026-10-01", "to": "2026-10-31"}, "compare": {"period": {"from": "2026-09-30", "to": "2026-09-01"}}}`: "compare.period.to must not be before compare.period.from.",
		`{"period": {"from": "2026-10-01", "to": "2026-10-01"}}`:                                                                    "",
		`{"period": {"from": "2026-10-31", "to": "not a date"}}`:                                                                    "",
		`not json`: "",
	} {
		err := analytics.CheckPeriods([]byte(body))
		got := ""
		if e, ok := domain.AsError(err); ok {
			got = e.Detail
			if e.Kind != domain.KindInvalid {
				t.Errorf("%s: kind %v", body, e.Kind)
			}
		} else if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", body, got, want)
		}
	}
}
