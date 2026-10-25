package analytics_test

import (
	"context"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// A monthly charge spreads over its days, so the sum of the records of one day is equal to the trend of that day.
func TestRecordsOfOneDayAddUpToTheTrend(t *testing.T) {
	data := []byte("ChargePeriodStart,ChargePeriodEnd,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ChargeCategory,ChargeFrequency\n" +
		"2026-09-01T00:00:00Z,2026-10-01T00:00:00Z,15.00,USD,DNS,aws,acct-1,usage,recurring\n" +
		"2026-09-10T00:00:00Z,2026-09-11T00:00:00Z,2.25,USD,Compute,aws,acct-1,usage,usage-based\n")
	e := engineWith(t, data)
	ctx := context.Background()
	day := domain.Period{From: domain.MustDate("2026-09-10"), To: domain.MustDate("2026-09-10")}
	trend, err := e.Trend(ctx, analytics.TrendRequest{Period: day})
	if err != nil {
		t.Fatal(err)
	}
	want := trend.Groups[0].Series[0].Points[0].Amount.Amount
	if want.String() != "2.7500000000" {
		t.Fatalf("trend of the day: got %s, want 2.75", want)
	}
	res, err := e.Records(ctx, analytics.RecordsRequest{Period: day})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 2 {
		t.Fatalf("got %d records, want 2", len(res.Records))
	}
	var effective, billed []domain.Decimal
	for _, r := range res.Records {
		effective = append(effective, r.PeriodCost.EffectiveCost.Amount)
		billed = append(billed, r.PeriodCost.BilledCost.Amount)
		if r.ServiceName == "DNS" && (r.EffectiveCost.Amount.String() != "15.0000000000" || r.PeriodCost.EffectiveCost.Amount.String() != "0.5000000000") {
			t.Errorf("DNS record: full %s, in the day %s", r.EffectiveCost.Amount, r.PeriodCost.EffectiveCost.Amount)
		}
	}
	if got := sumOf(effective); got.Cmp(&want.Decimal) != 0 {
		t.Errorf("effective cost of the records: got %s, want %s", got, want)
	}
	if got := sumOf(billed); got.Cmp(&want.Decimal) != 0 {
		t.Errorf("billed cost of the records: got %s, want %s", got, want)
	}
}

func sumOf(values []domain.Decimal) domain.Decimal {
	var total domain.Decimal
	for _, v := range values {
		total = total.Add(v)
	}
	return total
}

// The "other" row of a result opens its records with an exclude filter: all values except the rows and the missing row.
func TestExcludeFilterSelectsTheOtherValues(t *testing.T) {
	e := golden(t)
	scope := usdActual.Scope
	scope.Filters = append(scope.Filters, domain.Filter{Dimension: domain.DimensionResource, Values: []string{"i-1"}, Missing: true, Exclude: true})
	res, err := e.Summary(context.Background(), analytics.SummaryRequest{QueryOptions: analytics.QueryOptions{Scope: scope}, Period: september})
	if err != nil {
		t.Fatal(err)
	}
	// September without i-1 and without the records with no resource ID: Storage b-1 75 and Vector v-1 30.
	if len(res.Groups) != 1 || res.Groups[0].Net.Amount.String() != "105.0000000000" {
		t.Fatalf("got %+v", res.Groups)
	}
	scope.Filters[len(scope.Filters)-1].Missing = false
	res, err = e.Summary(context.Background(), analytics.SummaryRequest{QueryOptions: analytics.QueryOptions{Scope: scope}, Period: september})
	if err != nil {
		t.Fatal(err)
	}
	// Now with the records with no resource ID: credit −10, refund −2, and tax 4.
	if res.Groups[0].Net.Amount.String() != "97.0000000000" {
		t.Fatalf("got %+v", res.Groups)
	}
}

// For any period, the sum of the in-period costs of the records is equal to the summary of each currency and measure.
func TestRecordsInPeriodAddUpToTheSummary(t *testing.T) {
	data := []byte("ChargePeriodStart,ChargePeriodEnd,BilledCost,EffectiveCost,ListCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ChargeCategory,ChargeFrequency\n" +
		"2026-09-01T00:00:00Z,2026-10-01T00:00:00Z,15.00,15.00,18.00,USD,DNS,aws,acct-1,usage,recurring\n" +
		"2026-09-15T00:00:00Z,2026-10-15T00:00:00Z,30.00,30.00,,USD,Support,aws,acct-1,usage,recurring\n" +
		"2026-09-05T00:00:00Z,2026-09-25T00:00:00Z,-4.00,-4.00,,USD,Compute,aws,acct-1,credit,one-time\n" +
		"2026-09-12T00:00:00Z,2026-09-13T00:00:00Z,2.25,2.25,2.50,USD,Compute,aws,acct-1,usage,usage-based\n" +
		"2026-09-01T00:00:00Z,2026-10-01T00:00:00Z,9.00,9.00,,EUR,DNS,aws,acct-eu,usage,recurring\n" +
		"2026-10-10T00:00:00Z,2026-10-11T00:00:00Z,1.00,1.00,1.00,USD,Compute,aws,acct-1,usage,usage-based\n")
	e := engineWith(t, data)
	ctx := context.Background()
	periods := map[string]domain.Period{
		"cuts a monthly charge at both edges": {From: domain.MustDate("2026-09-10"), To: domain.MustDate("2026-09-20")},
		"crosses a month boundary":            {From: domain.MustDate("2026-09-25"), To: domain.MustDate("2026-10-05")},
		"one day":                             {From: domain.MustDate("2026-09-12"), To: domain.MustDate("2026-09-12")},
	}
	measures := map[domain.Measure]func(analytics.RecordPeriodCost) *domain.Money{
		domain.MeasureBilled:    func(c analytics.RecordPeriodCost) *domain.Money { return &c.BilledCost },
		domain.MeasureEffective: func(c analytics.RecordPeriodCost) *domain.Money { return &c.EffectiveCost },
		domain.MeasureList:      func(c analytics.RecordPeriodCost) *domain.Money { return c.ListCost },
	}
	for name, p := range periods {
		res, err := e.Records(ctx, analytics.RecordsRequest{Period: p, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for m, cost := range measures {
			got := map[domain.Currency]domain.Decimal{}
			for _, r := range res.Records {
				if c := cost(*r.PeriodCost); c != nil {
					got[c.Currency] = got[c.Currency].Add(c.Amount)
				}
			}
			sum, err := e.Summary(ctx, analytics.SummaryRequest{QueryOptions: analytics.QueryOptions{Measure: m}, Period: p})
			if err != nil {
				t.Fatal(err)
			}
			if len(sum.Groups) != 2 {
				t.Fatalf("%s: got %d groups, want USD and EUR", name, len(sum.Groups))
			}
			for _, g := range sum.Groups {
				want, have := g.Net.Amount, got[g.Currency]
				if have.Cmp(&want.Decimal) != 0 {
					t.Errorf("%s, %s, %s: records add up to %s, summary is %s", name, m, g.Currency, have, want)
				}
			}
		}
	}
}
