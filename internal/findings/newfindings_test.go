package findings

import (
	"context"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestNewFindingsLeaveOutTheOnesThatASuppressionHid(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"))
	source := ts.only(t, domain.TabOpen)
	if _, err := ts.Review(ctx, source.Key, ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected, Suppress: domain.Suppress30Days}); err != nil {
		t.Fatal(err)
	}
	// The run finds two new events: the suppression hides the Compute one, and the Storage one stays open.
	ts.run(t, "1.0", eventFinding("Compute", "2026-09-01", "100"), eventFinding("Compute", "2026-09-15", "90"),
		eventFinding("Storage", "2026-09-15", "90"))
	runs, err := ts.Runs(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if runs[0].NewFindings != 1 || runs[1].NewFindings != 1 {
		t.Fatalf("got %d and %d new findings, want 1 and 1", runs[0].NewFindings, runs[1].NewFindings)
	}
}
