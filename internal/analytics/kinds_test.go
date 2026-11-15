package analytics_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

var october = domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}

// kindsWorkspace adds to the origin workspace account acct-q with the totals of a quick start in September and line items in October, with
// other service names. Account acct-l has line items in both months.
func kindsWorkspace(t *testing.T) *originWorkspace {
	t.Helper()
	w := newOriginWorkspace(t)
	header := "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,SkuId,ChargeCategory,x_CostKind\n"
	totals, items := header, header
	for day := 1; day <= 30; day++ {
		totals += fmt.Sprintf("2026-09-%02d,10,10,USD,Amazon Elastic Compute Cloud - Compute,AWS,acct-q,,usage,actual\n", day)
		items += fmt.Sprintf("2026-09-%02d,2,2,USD,Storage,AWS,acct-l,s1,usage,actual\n", day)
	}
	for day := 1; day <= 31; day++ {
		items += fmt.Sprintf("2026-10-%02d,11,11,USD,Amazon Elastic Compute Cloud,AWS,acct-q,SKU1,usage,actual\n", day)
		items += fmt.Sprintf("2026-10-%02d,3,3,USD,Storage,AWS,acct-l,s1,usage,actual\n", day)
	}
	w.commit(t, &storage.ImportOrigin{ConnectionID: "qs", Connector: "aws_cost_api"}, "totals.csv", totals)
	w.commit(t, nil, "items.csv", items)
	return w
}

func wantTotalsAccount(t *testing.T, got []analytics.TotalsAccount) {
	t.Helper()
	if len(got) != 1 || got[0].BillingAccountID != "acct-q" || !got[0].TotalsA || got[0].TotalsB {
		t.Fatalf("got totals accounts %+v, want acct-q with totals in period A", got)
	}
}

// A comparison by service keeps the services of an account with one origin kind, and shows only the total of the
// account whose periods differ in origin kind (section 5.4.2, "Origin kind", rule 3).
func TestCompareShowsTheTotalOfAnAccountWithTwoKinds(t *testing.T) {
	w := kindsWorkspace(t)
	got, err := w.e.Compare(context.Background(), analytics.CompareRequest{
		QueryOptions: analytics.QueryOptions{Measure: domain.MeasureEffective},
		PeriodA:      september, PeriodB: october, Dimension: domain.DimensionService,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantTotalsAccount(t, got.TotalsAccounts)
	rows := map[string]string{}
	for _, r := range got.Groups[0].Rows {
		rows[string(r.Key.Kind)+":"+r.Key.Value] = r.Values.Change.Rounded().String()
	}
	want := map[string]string{"account:acct-q": "41.00", "value:Compute": "-20.00", "value:Storage": "33.00"}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Fatalf("got rows %v, want %v", rows, want)
	}
	// The totals of the accounts are the same in both kinds, so a comparison by account does not change.
	byAccount, err := w.e.Compare(context.Background(), analytics.CompareRequest{
		QueryOptions: analytics.QueryOptions{Measure: domain.MeasureEffective},
		PeriodA:      september, PeriodB: october, Dimension: domain.DimensionBillingAccount,
	})
	if err != nil {
		t.Fatal(err)
	}
	if byAccount.TotalsAccounts != nil || byAccount.Groups[0].Rows[0].Key.Kind != analytics.KeyValue {
		t.Fatalf("got %+v", byAccount)
	}
}

func TestContributorsShowTheTotalOfAnAccountWithTwoKinds(t *testing.T) {
	w := kindsWorkspace(t)
	got, err := w.e.Contributors(context.Background(), analytics.ContributorsRequest{
		QueryOptions: analytics.QueryOptions{Measure: domain.MeasureEffective},
		PeriodA:      september, PeriodB: october, Dimension: domain.DimensionService,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantTotalsAccount(t, got.TotalsAccounts)
	cs := got.Groups[0].Contributors
	if len(cs) != 3 {
		t.Fatalf("got %+v", cs)
	}
	acct, storage := cs[0], cs[1]
	if acct.Key != (analytics.DimensionKey{Kind: analytics.KeyAccount, Value: "acct-q"}) || acct.Status != analytics.ContributorChanged ||
		acct.Change.Rounded().String() != "41.00" || acct.Split.Available || acct.Split.Reason != analytics.SplitTotals {
		t.Fatalf("got account change %+v", acct)
	}
	// Storage of acct-l keeps its own split.
	if storage.Key.Value != "Storage" || storage.Split.Reason != analytics.SplitNoQuantity {
		t.Fatalf("got storage change %+v", storage)
	}

	// With no dimension, no service, SKU, or region of acct-q is a change. The billing account names it.
	all, err := w.e.Contributors(context.Background(), analytics.ContributorsRequest{
		QueryOptions: analytics.QueryOptions{Measure: domain.MeasureEffective}, PeriodA: september, PeriodB: october,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantTotalsAccount(t, all.TotalsAccounts)
	for _, c := range all.Groups[0].Contributors {
		if c.Key.Kind == analytics.KeyAccount || c.Status != analytics.ContributorChanged {
			t.Fatalf("got change %+v of %s", c, c.Dimension)
		}
		if c.Dimension == domain.DimensionBillingAccount && c.Key.Value == "acct-q" && c.Split.Reason != analytics.SplitTotals {
			t.Fatalf("the change of acct-q must have no split: %+v", c.Split)
		}
	}
}

// Two periods of one origin kind compare as before.
func TestSameKindsCompareEachValue(t *testing.T) {
	w := kindsWorkspace(t)
	got, err := w.e.Contributors(context.Background(), analytics.ContributorsRequest{
		QueryOptions: analytics.QueryOptions{Measure: domain.MeasureEffective},
		PeriodA:      domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-15")},
		PeriodB:      domain.Period{From: domain.MustDate("2026-10-16"), To: domain.MustDate("2026-10-31")},
		Dimension:    domain.DimensionService,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalsAccounts != nil {
		t.Fatalf("got %+v", got.TotalsAccounts)
	}
	for _, c := range got.Groups[0].Contributors {
		if c.Key.Kind != analytics.KeyValue {
			t.Fatalf("got %+v", c)
		}
	}
}
