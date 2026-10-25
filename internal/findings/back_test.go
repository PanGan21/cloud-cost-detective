package findings

import (
	"context"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestAnalysisRunCountsTheFindingsThatAreBack(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	compute := eventFinding("Compute", "2026-09-01", "100")
	disk := eventFinding("Storage", "2026-09-02", "50")
	ts.run(t, "1.0", compute, disk)
	ts.run(t, "1.0")
	ts.run(t, "1.0", compute, disk)

	runs, err := ts.store.AnalysisRuns(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if runs[0].NewFindings != 0 || runs[0].FindingsBack != 2 {
		t.Fatalf("got %d new and %d back, want 0 new and 2 back", runs[0].NewFindings, runs[0].FindingsBack)
	}

	// A finding that the user resolved is not back for the user, also when the tool detects it again.
	ts.run(t, "1.0")
	resolved := ts.list(t, domain.TabEnded).Findings[0]
	if _, err := ts.Review(ctx, resolved.Key, ReviewRequest{Action: domain.ActionResolve}); err != nil {
		t.Fatal(err)
	}
	ts.run(t, "1.0", compute, disk)
	if runs, err = ts.store.AnalysisRuns(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if runs[0].FindingsBack != 1 {
		t.Fatalf("got %d back, want 1", runs[0].FindingsBack)
	}
}
