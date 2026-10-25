package analytics_test

import (
	"context"
	"slices"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestGoldenSeries(t *testing.T) {
	e := golden(t)
	ctx := context.Background()
	list, err := e.Series(ctx, analytics.SeriesRequest{
		Period: september, Dimensions: []domain.Dimension{domain.DimensionService},
		Scope: domain.Scope{Filters: []domain.Filter{{Dimension: domain.DimensionChargeCategory, Values: []string{"usage"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, s := range list {
		key := s.Values[0] + "/" + string(s.Currency) + "/" + string(s.CostKind)
		for _, d := range s.Days {
			got[key] = append(got[key], d.Date.String()+"="+d.Cost.String())
		}
	}
	want := map[string][]string{
		"Compute/EUR/actual":   {"2026-09-05=20.0000000000"},
		"Compute/USD/actual":   {"2026-09-01=120.0000000000", "2026-09-15=120.0000000000"},
		"Shared/USD/allocated": {"2026-09-05=7.0000000000"},
		"Storage/USD/actual":   {"2026-09-10=75.0000000000"},
		"Vector/USD/actual":    {"2026-09-20=30.0000000000"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if !slices.Equal(got[k], v) {
			t.Errorf("%s: got %v, want %v", k, got[k], v)
		}
	}
}

func TestGoldenSeriesWithQuantity(t *testing.T) {
	e := golden(t)
	list, err := e.Series(context.Background(), analytics.SeriesRequest{
		Period: domain.Period{From: august.From, To: september.To}, Quantity: true,
		Dimensions: []domain.Dimension{domain.DimensionBillingAccount, domain.DimensionSKU},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The series omit the records with no SKU or no quantity: DNS, Vector, credits, tax, and the shared cost.
	if len(list) != 3 {
		t.Fatalf("got %d series: %+v", len(list), list)
	}
	gb := list[0]
	if gb.Values[1] != "gb" || gb.Unit != "GB" || len(gb.Days) != 2 || gb.Days[1].Quantity.String() != "1500.0000000000" {
		t.Fatalf("got %+v", gb)
	}
}

func TestGoldenDataChecks(t *testing.T) {
	e := golden(t)
	ctx := context.Background()
	has, err := e.HasData(ctx)
	if err != nil || !has {
		t.Fatalf("got %t, %v", has, err)
	}
	quantity, err := e.HasQuantity(ctx)
	if err != nil || !quantity {
		t.Fatalf("got %t, %v", quantity, err)
	}
	values, err := e.TagValuesIn(ctx, domain.Scope{Filters: []domain.Filter{{Dimension: domain.DimensionService, Values: []string{"Compute"}}}},
		domain.Period{From: august.From, To: september.To}, []string{"env", "team"})
	if err != nil || !slices.Equal(values, []string{"prod", "staging"}) {
		t.Fatalf("got %v, %v", values, err)
	}
}
