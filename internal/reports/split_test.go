package reports

import (
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The report names the part without usage quantity and its reason, in the words of the UI.
func TestSplitTextNamesThePartWithoutUsageQuantity(t *testing.T) {
	usd := func(s string) *domain.Money { return &domain.Money{Amount: domain.MustDecimal(s), Currency: "USD"} }
	s := analytics.PriceVolumeSplit{
		Available: true, Volume: usd("10"), Price: usd("5"), NewOrRemoved: usd("0"),
		WithoutQuantity: usd("25"), WithoutQuantityReason: analytics.SplitCredits,
	}
	if got, want := splitText(s), "Usage +10.00 USD, price +5.00 USD, without usage quantity +25.00 USD (credits have no usage quantity)"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := splitText(analytics.PriceVolumeSplit{Reason: analytics.SplitCredits}); got != "Not available: credits have no usage quantity." {
		t.Fatalf("got %q", got)
	}
	if got := splitText(analytics.PriceVolumeSplit{Reason: analytics.SplitNoQuantity}); got != "Not available: no usage quantity in the file." {
		t.Fatalf("got %q", got)
	}
}
