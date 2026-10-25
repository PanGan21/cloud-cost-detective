package ai

import (
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The tool result names the part without usage quantity and its reason. Thus
// the sum of the parts that the model reads is equal to the change.
func TestSplitOutHasThePartWithoutUsageQuantity(t *testing.T) {
	usd := func(s string) *domain.Money { return &domain.Money{Amount: domain.MustDecimal(s), Currency: "USD"} }
	out := splitOut(analytics.PriceVolumeSplit{
		Available: true, Volume: usd("10"), Price: usd("5"), NewOrRemoved: usd("0"),
		WithoutQuantity: usd("25"), WithoutQuantityReason: analytics.SplitCredits,
	})
	if out["without_quantity"] != "25.00 USD" || out["without_quantity_reason"] != "credits" || out["volume"] != "10.00 USD" {
		t.Fatalf("got %v", out)
	}
}
