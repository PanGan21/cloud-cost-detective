package analytics_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const timelineHeader = "ChargePeriodStart,ChargePeriodEnd,BilledCost,EffectiveCost,ListCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ChargeCategory,ChargeFrequency\n"

// dailyRows makes one usage row of 10 USD for each day from the first to the last day of October 2026.
func dailyRows(first, last int) string {
	var b strings.Builder
	for d := first; d <= last; d++ {
		fmt.Fprintf(&b, "2026-10-%02dT00:00:00Z,2026-10-%02dT00:00:00Z,10.00,10.00,12.00,USD,Compute,aws,acct-1,usage,usage-based\n", d, d+1)
	}
	return b.String()
}

func TestReferenceDateOfOpenAndClosedMonths(t *testing.T) {
	cases := []struct {
		name, rows, reference string
		provisional           int
	}{
		{"data in the middle of a month", dailyRows(1, 15), "2026-10-13", 2},
		{"data to the last day of a month is a closed bill", dailyRows(1, 30) +
			"2026-10-31T00:00:00Z,2026-11-01T00:00:00Z,10.00,10.00,12.00,USD,Compute,aws,acct-1,usage,usage-based\n", "2026-10-31", 0},
	}
	for _, c := range cases {
		e := engineWith(t, []byte(timelineHeader+c.rows))
		cov, err := e.Coverage(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if cov.ReferenceDate.String() != c.reference || cov.ProvisionalDays != c.provisional {
			t.Errorf("%s: got reference %s and %d provisional days, want %s and %d", c.name, cov.ReferenceDate, cov.ProvisionalDays, c.reference, c.provisional)
		}
	}
}

// A monthly charge for October with data only to October 15: the data end
// date stays on October 15, and only the days up to it hold parts of the charge.
func TestMonthlyChargeEndsAtTheDataEndDate(t *testing.T) {
	support := "2026-10-01T00:00:00Z,2026-11-01T00:00:00Z,155.00,155.00,,USD,Support,aws,acct-1,usage,recurring\n"
	e := engineWith(t, []byte(timelineHeader+dailyRows(1, 15)+support))
	ctx := context.Background()
	cov, err := e.Coverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cov.DataEndDate.String() != "2026-10-15" || len(cov.MissingDays) != 0 {
		t.Fatalf("got data end %s and missing days %v", cov.DataEndDate, cov.MissingDays)
	}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	sum, err := e.Summary(ctx, analytics.SummaryRequest{Period: october})
	if err != nil {
		t.Fatal(err)
	}
	// 15 days of 10 USD and 15 of the 31 days of the 155 USD charge.
	if len(sum.Groups) != 1 || sum.Groups[0].Net.Amount.String() != "225.0000000000" || sum.Period.DaysWithData != 15 {
		t.Fatalf("got %+v and %+v", sum.Groups, sum.Period)
	}
	trend, err := e.Trend(ctx, analytics.TrendRequest{Period: october})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range trend.Groups[0].Series[0].Points[15:] {
		if !p.Amount.Amount.IsZero() {
			t.Fatalf("day %s after the data end date has cost %s", p.Start, p.Amount.Amount)
		}
	}
	records, err := e.Records(ctx, analytics.RecordsRequest{Period: october, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var total domain.Decimal
	for _, r := range records.Records {
		total = total.Add(r.PeriodCost.EffectiveCost.Amount)
	}
	if total.Cmp(&sum.Groups[0].Net.Amount.Decimal) != 0 {
		t.Fatalf("the records add up to %s, the summary is %s", total, sum.Groups[0].Net.Amount)
	}
}

func TestListCostTellsWhatHasNoListCost(t *testing.T) {
	support := "2026-10-05T00:00:00Z,2026-10-06T00:00:00Z,150.00,150.00,,USD,Support,aws,acct-1,usage,one-time\n"
	e := engineWith(t, []byte(timelineHeader+dailyRows(1, 15)+support))
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	list := analytics.QueryOptions{Measure: domain.MeasureList}
	sum, err := e.Summary(context.Background(), analytics.SummaryRequest{QueryOptions: list, Period: october})
	if err != nil {
		t.Fatal(err)
	}
	m := sum.Groups[0].MissingListCost
	if m == nil || m.EffectiveCost.Amount.String() != "150.0000000000" || m.RecordCount != 1 {
		t.Fatalf("got %+v", m)
	}
	effective, err := e.Summary(context.Background(), analytics.SummaryRequest{Period: october})
	if err != nil {
		t.Fatal(err)
	}
	if effective.Groups[0].MissingListCost != nil {
		t.Fatalf("the effective cost has no note about list costs: %+v", effective.Groups[0].MissingListCost)
	}
	cmp, err := e.Compare(context.Background(), analytics.CompareRequest{QueryOptions: list, PeriodA: october, PeriodB: october})
	if err != nil {
		t.Fatal(err)
	}
	if cmp.Groups[0].MissingListCostA == nil || cmp.Groups[0].MissingListCostB == nil {
		t.Fatalf("got %+v", cmp.Groups[0])
	}
}

// The daily averages over the days with data leave out the provisional days,
// which have only part of their cost.
func TestDataDayAveragesLeaveOutProvisionalDays(t *testing.T) {
	low := "2026-10-14T00:00:00Z,2026-10-15T00:00:00Z,1.00,1.00,1.00,USD,Compute,aws,acct-1,usage,usage-based\n" +
		"2026-10-15T00:00:00Z,2026-10-16T00:00:00Z,1.00,1.00,1.00,USD,Compute,aws,acct-1,usage,usage-based\n"
	e := engineWith(t, []byte(timelineHeader+dailyRows(1, 13)+low))
	a := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-05")}
	b := domain.Period{From: domain.MustDate("2026-10-06"), To: domain.MustDate("2026-10-31")}
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: a, PeriodB: b, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	avg := res.Groups[0].DataDayAverages
	if avg == nil || avg.DaysA != 5 || avg.DaysB != 8 || avg.B.Amount.String() != "10.0000000000" || !avg.Change.Amount.IsZero() {
		t.Fatalf("got %+v", avg)
	}
	row := res.Groups[0].Rows[0].DataDayAverages
	if row == nil || row.B.Amount.String() != "10.0000000000" {
		t.Fatalf("got row averages %+v", row)
	}
}

// With values, the series are those values in their order, and "other" holds the rest.
func TestTrendShowsTheChosenValues(t *testing.T) {
	support := "2026-10-05T00:00:00Z,2026-10-06T00:00:00Z,1.00,1.00,,USD,Support,aws,acct-1,usage,one-time\n" +
		"2026-10-05T00:00:00Z,2026-10-06T00:00:00Z,2.00,2.00,,USD,DNS,aws,acct-1,usage,one-time\n"
	e := engineWith(t, []byte(timelineHeader+dailyRows(1, 15)+support))
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	res, err := e.Trend(context.Background(), analytics.TrendRequest{Period: october, Grain: domain.GrainMonth, Dimension: domain.DimensionService, Values: []string{"Support"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range res.Groups[0].Series {
		got = append(got, s.Key.Text()+"="+s.Points[0].Amount.Amount.String())
	}
	if strings.Join(got, " ") != "Support=1.0000000000 Other (2 values)=152.0000000000" {
		t.Fatalf("got %v", got)
	}
}

// A tiny amount has a daily average that rounds to zero. The comparison must not divide by it.
func TestCompareOfATinyAmount(t *testing.T) {
	tiny := "2026-09-05T00:00:00Z,2026-09-06T00:00:00Z,0.0000000001,0.0000000001,,USD,DNS,aws,acct-1,usage,usage-based\n"
	e := engineWith(t, []byte(timelineHeader+tiny+dailyRows(1, 15)))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: september, PeriodB: october, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	if res.Groups[0].Total.DailyAverageRelativeChange != nil {
		t.Fatalf("got a relative change of a zero daily average: %v", res.Groups[0].Total.DailyAverageRelativeChange)
	}
}

// The parts of a monthly charge do not hide the days with no usage, in the
// workspace and in the account.
func TestMonthlyChargeDoesNotHideMissingDays(t *testing.T) {
	support := "2026-10-01T00:00:00Z,2026-11-01T00:00:00Z,155.00,155.00,,USD,Support,aws,acct-1,usage,recurring\n"
	e := engineWith(t, []byte(timelineHeader+dailyRows(1, 5)+dailyRows(8, 15)+support))
	cov, err := e.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := "[2026-10-06 2026-10-07]"
	if got := fmt.Sprint(cov.MissingDays); got != want || fmt.Sprint(cov.Accounts[0].MissingDays) != want || cov.Accounts[0].LastDate.String() != "2026-10-15" {
		t.Fatalf("got missing days %v and account %+v", cov.MissingDays, cov.Accounts[0])
	}
	dates, err := e.AccountDates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(dates) != 1 || len(dates[0].Days) != 13 || dates[0].ReferenceDate.String() != "2026-10-13" {
		t.Fatalf("got %+v", dates)
	}
}

// The split reads the same days as the change, up to the data end date, so a
// monthly charge of a month that is not over gives parts that add up.
func TestSplitAddsUpWithAMonthlyChargeOfAnOpenMonth(t *testing.T) {
	var b strings.Builder
	b.WriteString("ChargePeriodStart,ChargePeriodEnd,BilledCost,EffectiveCost,ListCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,SkuId,ConsumedQuantity,ConsumedUnit,ChargeCategory,ChargeFrequency\n")
	for d := domain.MustDate("2026-09-01"); d.Compare(domain.MustDate("2026-10-15")) <= 0; d = d.AddDays(1) {
		fmt.Fprintf(&b, "%sT00:00:00Z,%sT00:00:00Z,10.00,10.00,,USD,Compute,aws,acct-1,vm,10,Hours,usage,usage-based\n", d, d.AddDays(1))
	}
	b.WriteString("2026-09-01T00:00:00Z,2026-10-01T00:00:00Z,300.00,300.00,,USD,Compute,aws,acct-1,disk,300,GB-Mo,usage,recurring\n")
	b.WriteString("2026-10-01T00:00:00Z,2026-11-01T00:00:00Z,310.00,310.00,,USD,Compute,aws,acct-1,disk,310,GB-Mo,usage,recurring\n")
	e := engineWith(t, []byte(b.String()))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	res, err := e.Contributors(context.Background(), analytics.ContributorsRequest{PeriodA: september, PeriodB: october, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Groups[0].Contributors[0]
	s := c.Split
	if !s.Available {
		t.Fatalf("got split %+v", s)
	}
	sum := s.Volume.Amount.Add(s.Price.Amount).Add(s.NewOrRemoved.Amount)
	if s.WithoutQuantity != nil {
		sum = sum.Add(s.WithoutQuantity.Amount)
	}
	if sum.CmpTo(c.Change.Amount) != 0 {
		t.Fatalf("parts add up to %s, want %s (%+v)", sum, c.Change.Amount, s)
	}
}
