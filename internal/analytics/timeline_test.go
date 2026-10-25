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

// A monthly charge for October with data only to October 15. The data end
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

// The daily averages over the days with data do not include the provisional days,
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

// A monthly fee of one day counts its daily share on each day with data. With
// 8 settled days in October, it counts 8/31 of its cost, not all of it. Thus
// the daily averages of September and October stay the same.
func TestDataDayAveragesGiveAMonthlyFeeItsDailyShare(t *testing.T) {
	var rows strings.Builder
	for d := domain.MustDate("2026-09-01"); d.Compare(domain.MustDate("2026-09-30")) <= 0; d = d.AddDays(1) {
		fmt.Fprintf(&rows, "%sT00:00:00Z,%sT00:00:00Z,10.00,10.00,,USD,Compute,aws,acct-1,usage,usage-based\n", d, d.AddDays(1))
	}
	rows.WriteString(dailyRows(1, 10))
	rows.WriteString("2026-09-01T00:00:00Z,2026-09-02T00:00:00Z,155.00,155.00,,USD,Support,aws,acct-1,usage,recurring\n")
	rows.WriteString("2026-10-01T00:00:00Z,2026-10-02T00:00:00Z,155.00,155.00,,USD,Support,aws,acct-1,usage,recurring\n")
	e := engineWith(t, []byte(timelineHeader+rows.String()))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: september, PeriodB: october, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	g := res.Groups[0]
	avg := g.DataDayAverages
	// September: 10 + 155/30. October: 10 + 155/31.
	if avg == nil || avg.DaysB != 8 || avg.A.Amount.String() != "15.1666666667" || avg.B.Amount.String() != "15.0000000000" {
		t.Fatalf("got %+v", avg)
	}
	if g.Total.B.Amount.String() != "255.0000000000" {
		t.Fatalf("the total changed: got %s", g.Total.B.Amount)
	}
	for _, row := range g.Rows {
		if row.Key.Value == "Support" && (row.DataDayAverages == nil || row.DataDayAverages.B.Amount.String() != "5.0000000000") {
			t.Fatalf("got Support row %+v", row.DataDayAverages)
		}
	}
	// A period that starts after the fee still holds its share of the days after the start.
	late := domain.Period{From: domain.MustDate("2026-09-16"), To: domain.MustDate("2026-09-30")}
	res, err = e.Compare(context.Background(), analytics.CompareRequest{PeriodA: late, PeriodB: october})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Groups[0].DataDayAverages.A.Amount.String(); got != "15.1666666667" {
		t.Fatalf("got %s", got)
	}
}

// A recurring charge of each day, such as the fee of a commitment, already
// has a share of each day. The rule of the monthly fee does not change it.
func TestDataDayAveragesKeepAChargeOfEachDay(t *testing.T) {
	var rows strings.Builder
	for d := domain.MustDate("2026-09-01"); d.Compare(domain.MustDate("2026-10-10")) <= 0; d = d.AddDays(1) {
		fmt.Fprintf(&rows, "%sT00:00:00Z,%sT00:00:00Z,24.00,24.00,,USD,SavingsPlan,aws,acct-1,usage,recurring\n", d, d.AddDays(1))
	}
	e := engineWith(t, []byte(timelineHeader+rows.String()))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: september, PeriodB: october})
	if err != nil {
		t.Fatal(err)
	}
	if avg := res.Groups[0].DataDayAverages; avg.A.Amount.String() != "24.0000000000" || avg.B.Amount.String() != "24.0000000000" {
		t.Fatalf("got %+v", avg)
	}
}

// A monthly fee before the start of the period has no cost in the period,
// but its share has a row. Thus the sum of the averages of the rows is equal
// to the average of the group.
func TestRowsCarryTheShareOfAFeeBeforeThePeriod(t *testing.T) {
	var rows strings.Builder
	for d := domain.MustDate("2026-09-01"); d.Compare(domain.MustDate("2026-10-10")) <= 0; d = d.AddDays(1) {
		fmt.Fprintf(&rows, "%sT00:00:00Z,%sT00:00:00Z,10.00,10.00,,USD,Compute,aws,acct-1,usage,usage-based\n", d, d.AddDays(1))
	}
	rows.WriteString("2026-09-01T00:00:00Z,2026-09-02T00:00:00Z,150.00,150.00,,USD,Support,aws,acct-1,usage,recurring\n")
	rows.WriteString("2026-10-01T00:00:00Z,2026-10-02T00:00:00Z,150.00,150.00,,USD,Support,aws,acct-1,usage,recurring\n")
	e := engineWith(t, []byte(timelineHeader+rows.String()))
	late := domain.Period{From: domain.MustDate("2026-09-16"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: late, PeriodB: october, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	g := res.Groups[0]
	sumA, sumB := domain.DecimalOf(0), domain.DecimalOf(0)
	var support *analytics.DataDayAverages
	for _, row := range g.Rows {
		sumA, sumB = sumA.Add(row.DataDayAverages.A.Amount), sumB.Add(row.DataDayAverages.B.Amount)
		if row.Key.Value == "Support" {
			support = row.DataDayAverages
		}
	}
	// 150 / 30 for each day of September.
	if support == nil || support.A.Amount.String() != "5.0000000000" {
		t.Fatalf("got Support row %+v in %+v", support, g.Rows)
	}
	if sumA.CmpTo(g.DataDayAverages.A.Amount) != 0 || sumB.CmpTo(g.DataDayAverages.B.Amount) != 0 {
		t.Fatalf("rows add up to %s and %s, want %s and %s", sumA, sumB, g.DataDayAverages.A.Amount, g.DataDayAverages.B.Amount)
	}
}

// rowsOf makes one charge of the amount for each day from the first to the last day.
func rowsOf(from, to, amount, service, frequency string) string {
	var b strings.Builder
	for d := domain.MustDate(from); d.Compare(domain.MustDate(to)) <= 0; d = d.AddDays(1) {
		fmt.Fprintf(&b, "%sT00:00:00Z,%sT00:00:00Z,%s,%s,,USD,%s,aws,acct-1,usage,%s\n", d, d.AddDays(1), amount, amount, service, frequency)
	}
	return b.String()
}

func rowOf(rows []analytics.CompareRow, service string) *analytics.CompareRow {
	for i := range rows {
		if rows[i].Key.Value == service {
			return &rows[i]
		}
	}
	return nil
}

// The series decides, not the month. A charge of each day that ends on the
// second day of a month still has its cost on its days in that month.
func TestDataDayAveragesKeepAChargeOfEachDayThatEnds(t *testing.T) {
	data := timelineHeader + rowsOf("2026-09-01", "2026-10-02", "24.00", "SavingsPlan", "recurring") +
		rowsOf("2026-09-01", "2026-10-12", "10.00", "Compute", "usage-based")
	e := engineWith(t, []byte(data))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: september, PeriodB: october, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	// 2 days of 24 USD in 10 settled days of October.
	if r := rowOf(res.Groups[0].Rows, "SavingsPlan"); r == nil || r.DataDayAverages.B.Amount.String() != "4.8000000000" {
		t.Fatalf("got %+v", r)
	}
}

// A fee and its refund, a series with 3 days in a month, a leap February, and
// a fee on a provisional day.
func TestDataDayAveragesShareCases(t *testing.T) {
	one := func(day, amount, service string) string { return rowsOf(day, day, amount, service, "recurring") }
	data := timelineHeader + rowsOf("2028-01-01", "2028-03-12", "10.00", "Compute", "usage-based") +
		one("2028-02-01", "290.00", "Support") + one("2028-02-03", "-290.00", "Support") +
		one("2028-02-01", "29.00", "Three") + one("2028-02-02", "29.00", "Three") + one("2028-02-03", "29.00", "Three") +
		one("2028-02-01", "58.00", "Leap") +
		one("2028-03-11", "310.00", "Late")
	e := engineWith(t, []byte(data))
	february := domain.Period{From: domain.MustDate("2028-02-01"), To: domain.MustDate("2028-02-29")}
	march := domain.Period{From: domain.MustDate("2028-03-01"), To: domain.MustDate("2028-03-31")}
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: february, PeriodB: march, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	rows := res.Groups[0].Rows
	for service, want := range map[string]string{"Support": "0.0000000000", "Three": "3.0000000000", "Leap": "2.0000000000", "Compute": "10.0000000000"} {
		if r := rowOf(rows, service); r == nil || r.DataDayAverages.A.Amount.String() != want {
			t.Errorf("%s: got %+v, want %s", service, r, want)
		}
	}
	// A fee on a provisional day is not in the settled days.
	if r := rowOf(rows, "Late"); r == nil || !r.DataDayAverages.B.Amount.IsZero() {
		t.Errorf("Late: got %+v", r)
	}
}

// The split reads the same days as the change, up to the data end date. Thus,
// for a monthly charge of a month that is not over, the sum of the parts is
// equal to the change.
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

func serviceAverages(t *testing.T, e *analytics.Engine, a, b domain.Period, service string) *analytics.DataDayAverages {
	t.Helper()
	res, err := e.Compare(context.Background(), analytics.CompareRequest{PeriodA: a, PeriodB: b, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	r := rowOf(res.Groups[0].Rows, service)
	if r == nil {
		t.Fatalf("no row of %s in %+v", service, res.Groups[0].Rows)
	}
	return r.DataDayAverages
}

// A monthly fee that becomes a charge of each day keeps the share of its last monthly month.
func TestDataDayAveragesOfAFeeThatBecomesDaily(t *testing.T) {
	data := timelineHeader + rowsOf("2026-06-01", "2026-10-12", "10.00", "Compute", "usage-based") +
		rowsOf("2026-06-01", "2026-06-01", "300.00", "Support", "recurring") + rowsOf("2026-07-01", "2026-07-01", "300.00", "Support", "recurring") +
		rowsOf("2026-08-01", "2026-08-01", "300.00", "Support", "recurring") + rowsOf("2026-09-01", "2026-09-01", "300.00", "Support", "recurring") +
		rowsOf("2026-10-01", "2026-10-12", "10.00", "Support", "recurring")
	e := engineWith(t, []byte(data))
	late := domain.Period{From: domain.MustDate("2026-09-16"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	if avg := serviceAverages(t, e, late, october, "Support"); avg.A.Amount.String() != "10.0000000000" || avg.B.Amount.String() != "10.0000000000" {
		t.Fatalf("got %+v", avg)
	}
}

// A charge of each day that becomes a monthly fee: its first monthly month
// stays on its days, and the later months get the share.
func TestDataDayAveragesOfADailyChargeThatBecomesMonthly(t *testing.T) {
	data := timelineHeader + rowsOf("2026-06-01", "2026-10-10", "10.00", "Compute", "usage-based") +
		rowsOf("2026-06-01", "2026-07-31", "10.00", "Support", "recurring") +
		rowsOf("2026-08-01", "2026-08-01", "300.00", "Support", "recurring") + rowsOf("2026-09-01", "2026-09-01", "300.00", "Support", "recurring") +
		rowsOf("2026-10-01", "2026-10-01", "300.00", "Support", "recurring")
	e := engineWith(t, []byte(data))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	if avg := serviceAverages(t, e, september, october, "Support"); avg.A.Amount.String() != "10.0000000000" || avg.B.Amount.String() != "9.6774193548" {
		t.Fatalf("got %+v", avg)
	}
}

// A monthly fee whose first charge comes after the first day with data.
func TestDataDayAveragesOfAFeeThatStartsInTheMonth(t *testing.T) {
	data := timelineHeader + rowsOf("2026-09-10", "2026-10-10", "10.00", "Compute", "usage-based") +
		rowsOf("2026-09-15", "2026-09-15", "300.00", "Support", "recurring") + rowsOf("2026-10-01", "2026-10-01", "310.00", "Support", "recurring")
	e := engineWith(t, []byte(data))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	if avg := serviceAverages(t, e, september, october, "Support"); avg.A.Amount.String() != "10.0000000000" || avg.B.Amount.String() != "10.0000000000" {
		t.Fatalf("got %+v", avg)
	}
}

// A month with a fee, a refund, and a new fee has 3 days. The fee of the next
// month still gets its share, because the day before it has no cost.
func TestDataDayAveragesAfterAMonthWithACorrection(t *testing.T) {
	one := func(day, amount string) string { return rowsOf(day, day, amount, "Support", "recurring") }
	data := timelineHeader + rowsOf("2026-07-01", "2026-10-10", "10.00", "Compute", "usage-based") +
		one("2026-07-01", "300.00") + one("2026-08-01", "310.00") + one("2026-09-01", "300.00") +
		one("2026-09-05", "-300.00") + one("2026-09-06", "300.00") + one("2026-10-01", "310.00")
	e := engineWith(t, []byte(data))
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	if avg := serviceAverages(t, e, september, october, "Support"); avg.B.Amount.String() != "10.0000000000" {
		t.Fatalf("got %+v", avg)
	}
}

// A fee on the last day of a month and the next one on the first day: both get their share.
func TestDataDayAveragesOfFeesOnTheLastAndFirstDay(t *testing.T) {
	one := func(day string) string { return rowsOf(day, day, "310.00", "Support", "recurring") }
	data := timelineHeader + rowsOf("2026-07-01", "2026-10-10", "10.00", "Compute", "usage-based") +
		one("2026-07-31") + one("2026-08-31") + one("2026-10-01")
	e := engineWith(t, []byte(data))
	late := domain.Period{From: domain.MustDate("2026-08-16"), To: domain.MustDate("2026-08-31")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	if avg := serviceAverages(t, e, late, october, "Support"); avg.A.Amount.String() != "10.0000000000" || avg.B.Amount.String() != "10.0000000000" {
		t.Fatalf("got %+v", avg)
	}
}

// The data starts in the middle of a month. A monthly fee gets its share, and
// a charge of each day that starts 2 days before the end of the month keeps its days.
func TestDataDayAveragesWhenTheDataStartsInAMonth(t *testing.T) {
	september := domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	october := domain.Period{From: domain.MustDate("2026-10-01"), To: domain.MustDate("2026-10-31")}
	fees := timelineHeader + rowsOf("2026-08-20", "2026-10-10", "10.00", "Compute", "usage-based") +
		rowsOf("2026-09-01", "2026-09-01", "300.00", "Support", "recurring") + rowsOf("2026-10-01", "2026-10-01", "310.00", "Support", "recurring")
	if avg := serviceAverages(t, engineWith(t, []byte(fees)), september, october, "Support"); avg.A.Amount.String() != "10.0000000000" || avg.B.Amount.String() != "10.0000000000" {
		t.Fatalf("fees: got %+v", avg)
	}
	daily := timelineHeader + rowsOf("2026-09-29", "2026-10-12", "24.00", "Support", "recurring")
	end := domain.Period{From: domain.MustDate("2026-09-29"), To: domain.MustDate("2026-09-30")}
	if avg := serviceAverages(t, engineWith(t, []byte(daily)), end, october, "Support"); avg.A.Amount.String() != "24.0000000000" || avg.B.Amount.String() != "24.0000000000" {
		t.Fatalf("daily: got %+v", avg)
	}
}
