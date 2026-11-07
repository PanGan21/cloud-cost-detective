package analytics_test

import (
	"context"
	"slices"
	"testing"
)

// Allocated cost is a share of actual cost. The cost of a billing resource for the manual link does not include it.
func TestBillingResourceCostHasNoAllocatedCost(t *testing.T) {
	w := newOriginWorkspace(t)
	bill := "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,ChargeCategory,x_CostKind\n" +
		"2026-09-02,7,7,USD,Compute,aws,acct-1,i-web-2,usage,allocated\n"
	w.commit(t, nil, "allocated.csv", bill)
	list, _, err := w.store.BillingResources(context.Background(), "", 10)
	if err != nil {
		t.Fatal(err)
	}
	costs := map[string]string{}
	for _, r := range list {
		for _, m := range r.Cost30Days {
			costs[r.ID] += m.Rounded().String() + " " + string(m.Currency)
		}
	}
	if costs["i-web-2"] != "20.00 USD" || costs["checkout"] != "" {
		t.Fatalf("got %v, want 20.00 USD for i-web-2 and no cost for checkout", costs)
	}
}

// The SKUs of allocated cost are no instance types of the bill, so "Smaller type" does not suggest them.
func TestSKUsLikeOmitsAllocatedCost(t *testing.T) {
	w := newOriginWorkspace(t)
	head := "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,SkuId,ConsumedQuantity,ConsumedUnit,ChargeCategory,x_CostKind\n"
	w.commit(t, nil, "skus.csv", head+
		"2026-09-03,10,10,USD,Compute,aws,acct-1,i-web-2,m5.xlarge,24,Hours,usage,actual\n"+
		"2026-09-03,5,5,USD,Compute,aws,acct-1,i-web-3,m5.large,24,Hours,usage,actual\n"+
		"2026-09-03,2,2,USD,Compute,aws,acct-1,i-web-4,t3.small,24,Hours,usage,estimated\n"+
		"2026-09-03,3,3,USD,Compute,aws,acct-1,i-web-5,cpu,24,Hours,usage,allocated\n")
	got, err := w.e.SKUsLike(context.Background(), "aws", "i-web-2", "Hours")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"m5.large", "t3.small"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
