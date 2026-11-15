package main

import (
	"context"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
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

func TestCompareNamesTheAccountsWithTotalsOnly(t *testing.T) {
	accounts := []analytics.TotalsAccount{{Provider: "AWS", BillingAccountID: "111122223333", TotalsA: true, Connection: "AWS cost totals"}}
	got := totalsNotes(accounts, domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")},
		domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")})
	want := "September 2026 has totals only, from AWS cost totals. The changes show only the total of account 111122223333."
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %q", got)
	}
}
