package main

import (
	"context"
	"strings"
	"testing"
)

// July and August of the sample have two Compute credits, September has one.
// The credits have no quantity, so the line names their part and its reason.
func TestCompareNamesThePartWithoutUsageQuantity(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "sample", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "compare", "--workspace", ws, "--from", "2026-07-01..2026-08-31", "--to", "2026-09", "--by", "service")
	if err != nil || !strings.Contains(out, "without usage quantity 25.00 USD (credits have no usage quantity)") {
		t.Fatalf("got %v: %s", err, out)
	}
}
