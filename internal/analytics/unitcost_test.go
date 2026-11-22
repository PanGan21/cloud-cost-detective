package analytics_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// A resource with 2 cost kinds has 2 series. The requests of a day count one time.
func TestUnitCostCountsTheDriverOnce(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	csv := "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,ChargeCategory,x_CostKind\n"
	for day := 1; day <= 3; day++ {
		csv += fmt.Sprintf("2026-09-%02d,10,10,USD,AI,aws,acct-1,ep,usage,actual\n2026-09-%02d,2,2,USD,AI,aws,acct-1,ep,usage,allocated\n", day, day)
	}
	in := ingest.New(store)
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "bill.csv", map[string][]byte{"bill.csv": []byte(csv)})
	if err != nil {
		t.Fatal(err)
	}
	none := func(int, string) {}
	if _, err := in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, none); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, got.Import.ID, "", none); err != nil {
		t.Fatal(err)
	}
	db := store.DB()
	if _, err := db.Exec(`INSERT INTO resource_identity VALUES ('metrics', 'ep', 'ep', 'exact', NULL, '[]', now())`); err != nil {
		t.Fatal(err)
	}
	for day := 1; day <= 3; day++ {
		ts := time.Date(2026, 9, day, 12, 0, 0, 0, time.UTC)
		if _, err := db.Exec(`INSERT INTO metric_sample VALUES ('m', 'm.csv', 1, 'ep', ?, ?, 1000, 'requests', MAP {}, '')`, ts, domain.MetricInferenceReqs); err != nil {
			t.Fatal(err)
		}
	}
	res, err := analytics.New(db).UnitCost(ctx, analytics.UnitCostRequest{
		Period: domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-03")}, Driver: domain.MetricInferenceReqs,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 36.00 USD for 3,000 requests is 12.00 USD for each 1,000 requests.
	if len(res.Groups) != 1 || res.Groups[0].DriverTotal.CmpTo(domain.DecimalOf(3000)) != 0 || res.Groups[0].UnitCost.Rounded().String() != "12.00" ||
		res.Groups[0].DaysUsed != 3 || !strings.HasPrefix(res.Groups[0].Scale, "per 1,000") {
		t.Fatalf("got %+v", res.Groups)
	}
}

// A driver quantity:<unit> divides the usage cost by the consumed quantity of the unit.
func TestUnitCostOfAQuantity(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	csv := "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ChargeCategory,ConsumedQuantity,ConsumedUnit\n"
	for day := 1; day <= 2; day++ {
		csv += fmt.Sprintf("2026-09-%02d,12,12,USD,EC2,aws,acct-1,usage,24,Hours\n", day)
	}
	in := ingest.New(store)
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "bill.csv", map[string][]byte{"bill.csv": []byte(csv)})
	if err != nil {
		t.Fatal(err)
	}
	none := func(int, string) {}
	if _, err := in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, none); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, got.Import.ID, "", none); err != nil {
		t.Fatal(err)
	}
	res, err := analytics.New(store.DB()).UnitCost(ctx, analytics.UnitCostRequest{
		Period: domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-02")}, Driver: "quantity:Hours",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 24.00 USD for 48 hours is 0.50 USD for each hour.
	if len(res.Groups) != 1 || res.Groups[0].UnitCost.Rounded().String() != "0.50" || res.Groups[0].DaysUsed != 2 {
		t.Fatalf("got %+v", res)
	}
}

// A sum of samples that is not a finite number is an error, never a panic or a silent 0.
func TestMetricHoursRejectsASumThatIsNotFinite(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	db := store.DB()
	if _, err := db.Exec(`INSERT INTO resource_identity VALUES ('metrics', 'ep', 'ep', 'exact', NULL, '[]', now())`); err != nil {
		t.Fatal(err)
	}
	for _, minute := range []int{0, 30} {
		ts := time.Date(2026, 9, 1, 12, minute, 0, 0, time.UTC)
		if _, err := db.Exec(`INSERT INTO metric_sample VALUES ('m', 'm.csv', 1, 'ep', ?, 'log_ingested_bytes', 1.5e308, 'bytes', MAP {}, '')`, ts); err != nil {
			t.Fatal(err)
		}
	}
	_, err = analytics.New(db).MetricHours(ctx, "ep", domain.MetricLogIngested, domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-01")})
	if err == nil || !strings.Contains(err.Error(), "not a finite number") {
		t.Fatalf("got %v", err)
	}
}
