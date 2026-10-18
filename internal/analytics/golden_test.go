package analytics_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// golden imports testdata/golden.csv. The expected values below come from
// the file by hand.
func golden(t *testing.T) *analytics.Engine {
	t.Helper()
	data, err := os.ReadFile("testdata/golden.csv")
	if err != nil {
		t.Fatal(err)
	}
	return engineWith(t, data)
}

// engineWith imports one CSV file into a new workspace.
func engineWith(t *testing.T, data []byte) *analytics.Engine {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	in := ingest.New(store)
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "golden.csv", map[string][]byte{"golden.csv": data})
	if err != nil {
		t.Fatal(err)
	}
	id := got.Import.ID
	noProgress := func(int, string) {}
	if _, err := in.SetMapping(ctx, id, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, id, noProgress); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, id, "", noProgress); err != nil {
		t.Fatal(err)
	}
	return analytics.New(store.DB())
}

var (
	august    = domain.Period{From: domain.MustDate("2026-08-01"), To: domain.MustDate("2026-08-31")}
	september = domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}
	usdActual = analytics.QueryOptions{Scope: domain.Scope{
		Filters: []domain.Filter{{Dimension: domain.DimensionBillingAccount, Values: []string{"acct-1"}}}, CostKinds: []domain.CostKind{domain.CostKindActual},
	}}
)

func TestGoldenSummary(t *testing.T) {
	e := golden(t)
	res, err := e.Summary(context.Background(), analytics.SummaryRequest{Period: september})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, g := range res.Groups {
		got[string(g.Currency)+"/"+string(g.CostKind)] = strings.Join([]string{
			g.Gross.Amount.String(), g.Credits.Amount.String(), g.Refunds.Amount.String(), g.Net.Amount.String(),
		}, " ") + " " + string(rune('0'+g.RecordCount))
	}
	want := map[string]string{
		"EUR/actual":    "20.0000000000 0.0000000000 0.0000000000 20.0000000000 1",
		"USD/actual":    "349.0000000000 -10.0000000000 -2.0000000000 337.0000000000 7",
		"USD/allocated": "7.0000000000 0.0000000000 0.0000000000 7.0000000000 1",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %s, want %s", k, got[k], v)
		}
	}
	if res.MainCurrency != "USD" || res.Groups[0].Currency != "EUR" || res.Groups[2].CostKind != domain.CostKindAllocated {
		t.Errorf("got main currency %s and order %+v", res.MainCurrency, res.Groups)
	}
	// Coverage: data from 2026-08-01 to 2026-09-30. September is complete, so no day is provisional.
	if res.Period.ProvisionalDays != 0 || !res.Period.Partial || res.Period.DaysWithData != 7 {
		t.Errorf("got period status %+v", res.Period)
	}
	list, err := e.Summary(context.Background(), analytics.SummaryRequest{QueryOptions: analytics.QueryOptions{Measure: domain.MeasureList}, Period: september})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range list.Groups {
		if g.Currency == "USD" && g.CostKind == domain.CostKindActual && g.Gross.Amount.String() != "260.0000000000" {
			t.Errorf("list cost: got %s, want 260", g.Gross.Amount)
		}
	}
}

func TestGoldenBreakdown(t *testing.T) {
	e := golden(t)
	ctx := context.Background()
	res, err := e.Breakdown(ctx, analytics.BreakdownRequest{QueryOptions: usdActual, Period: september, Dimension: domain.DimensionService, TopN: 2})
	if err != nil {
		t.Fatal(err)
	}
	rows := res.Groups[0].Rows
	if len(res.Groups) != 1 || res.Groups[0].Total.Amount.String() != "337.0000000000" || len(rows) != 3 {
		t.Fatalf("got %+v", res.Groups)
	}
	if rows[0].Key.Value != "Compute" || rows[0].Amount.Amount.String() != "230.0000000000" || rows[0].Share.String() != "0.6824925816" {
		t.Errorf("first row: %+v share %s", rows[0], rows[0].Share)
	}
	if rows[2].Key.Kind != analytics.KeyOther || rows[2].Key.OtherCount != 2 || rows[2].Amount.Amount.String() != "34.0000000000" {
		t.Errorf("other row: %+v", rows[2])
	}
	res, err = e.Breakdown(ctx, analytics.BreakdownRequest{QueryOptions: usdActual, Period: september, Dimension: domain.DimensionResource})
	if err != nil {
		t.Fatal(err)
	}
	rows = res.Groups[0].Rows
	last := rows[len(rows)-1]
	if rows[0].Key.Value != "i-1" || rows[0].Key.Label != "web-1" || last.Key.Kind != analytics.KeyMissing || last.Amount.Amount.String() != "-8.0000000000" {
		t.Errorf("got %+v", rows)
	}
}

func TestGoldenTagValues(t *testing.T) {
	e := golden(t)
	ctx := context.Background()
	byTag := func(p domain.Period, tv domain.TagValues) map[string]string {
		opts := usdActual
		opts.TagValues = tv
		res, err := e.Breakdown(ctx, analytics.BreakdownRequest{QueryOptions: opts, Period: p, Dimension: "tag:env"})
		if err != nil {
			t.Fatal(err)
		}
		if res.ReadsRecords != (tv == domain.TagValuesLatest) {
			t.Errorf("%s: reads_records is %t", tv, res.ReadsRecords)
		}
		out := map[string]string{}
		for _, r := range res.Groups[0].Rows {
			out[string(r.Key.Kind)+":"+r.Key.Value] = r.Amount.Amount.String()
		}
		return out
	}
	charged := byTag(august, domain.TagValuesAsCharged)
	latest := byTag(august, domain.TagValuesLatest)
	if charged["value:prod"] != "200.0000000000" || latest["value:staging"] != "200.0000000000" || latest["value:prod"] != "" {
		t.Fatalf("as charged %v, latest %v", charged, latest)
	}
	res, err := e.Breakdown(ctx, analytics.BreakdownRequest{QueryOptions: usdActual, Period: september, Dimension: "tag:nothing"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.ReadsRecords || len(res.Groups[0].Rows) != 1 || res.Groups[0].Rows[0].Key.Kind != analytics.KeyMissing {
		t.Fatalf("got %+v", res)
	}
}

func TestGoldenTrend(t *testing.T) {
	e := golden(t)
	res, err := e.Trend(context.Background(), analytics.TrendRequest{QueryOptions: usdActual, Period: september, Grain: domain.GrainWeek})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range res.Groups[0].Series[0].Points {
		got = append(got, p.Start.String()+"/"+string(rune('0'+p.DayCount))+"/"+p.Amount.Amount.String())
	}
	want := []string{
		"2026-09-01/6/120.0000000000", "2026-09-07/7/75.0000000000", "2026-09-14/7/138.0000000000",
		"2026-09-21/7/0.0000000000", "2026-09-28/3/4.0000000000",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v, want %v", got, want)
	}
	points := res.Groups[0].Series[0].Points
	if points[3].Provisional || points[4].Provisional {
		t.Errorf("provisional flags: %+v", points)
	}
	split, err := e.Trend(context.Background(), analytics.TrendRequest{QueryOptions: usdActual, Period: september, Grain: domain.GrainMonth, Dimension: domain.DimensionService, TopN: 1})
	if err != nil {
		t.Fatal(err)
	}
	series := split.Groups[0].Series
	if len(series) != 2 || series[0].Key.Value != "Compute" || series[1].Key.Kind != analytics.KeyOther || series[1].Points[0].Amount.Amount.String() != "107.0000000000" {
		t.Fatalf("got %+v", series)
	}
}

func TestGoldenCompare(t *testing.T) {
	e := golden(t)
	res, err := e.Compare(context.Background(), analytics.CompareRequest{QueryOptions: usdActual, PeriodA: august, PeriodB: september, Dimension: domain.DimensionService})
	if err != nil {
		t.Fatal(err)
	}
	v := res.Groups[0].Total
	got := strings.Join([]string{v.A.Amount.String(), v.B.Amount.String(), v.Change.Amount.String(), v.DailyAverageA.Amount.String(),
		v.DailyAverageB.Amount.String(), v.DailyAverageChange.Amount.String(), v.RelativeChange.String()}, " ")
	want := "255.0000000000 337.0000000000 82.0000000000 8.2258064516 11.2333333333 3.0075268817 0.3215686275"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	var keys []string
	for _, r := range res.Groups[0].Rows {
		keys = append(keys, r.Key.Value)
	}
	if strings.Join(keys, ",") != "Compute,Vector,Storage,DNS,Tax" {
		t.Fatalf("got order %v", keys)
	}
	// August has data on 4 days and September on 6: 255 / 4 and 337 / 6.
	d := res.Groups[0].DataDayAverages
	if d == nil || d.A.Amount.String() != "63.7500000000" || d.B.Amount.String() != "56.1666666667" || d.RelativeChange.String() != "-0.1189542484" {
		t.Errorf("data day averages: got %+v", d)
	}
	if s := res.Groups[0].Rows[0].Values.ShareOfChange.String(); s != "0.3658536585" {
		t.Errorf("share of change: got %s", s)
	}
}

func TestGoldenCompareKeepsTheLargestCosts(t *testing.T) {
	e := golden(t)
	res, err := e.Compare(context.Background(), analytics.CompareRequest{QueryOptions: usdActual, PeriodA: august, PeriodB: september, Dimension: domain.DimensionService, TopN: 2})
	if err != nil {
		t.Fatal(err)
	}
	// Vector changes more than Storage, but Storage costs more, so Storage is a row and Vector is in "other".
	var keys []string
	for _, r := range res.Groups[0].Rows {
		keys = append(keys, string(r.Key.Kind)+":"+r.Key.Value)
	}
	if strings.Join(keys, ",") != "value:Compute,value:Storage,other:" {
		t.Fatalf("got rows %v", keys)
	}
}

func TestGoldenContributors(t *testing.T) {
	e := golden(t)
	res, err := e.Contributors(context.Background(), analytics.ContributorsRequest{
		QueryOptions: usdActual, PeriodA: august, PeriodB: september, Dimension: domain.DimensionService, Limit: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	g := res.Groups[0]
	type want struct {
		key, status, change, volume, price, newOrRemoved string
	}
	wants := []want{
		{"Compute", "changed", "30.0000000000", "0.0000000000", "40.0000000000", "-10.0000000000"},
		{"Vector", "new", "30.0000000000", "0.0000000000", "0.0000000000", "30.0000000000"},
		{"Storage", "changed", "23.0000000000", "25.0000000000", "0.0000000000", "-2.0000000000"},
	}
	if len(g.Contributors) != len(wants) || g.Rest == nil || g.Rest.Count != 2 || g.Rest.Change.Amount.String() != "-1.0000000000" {
		t.Fatalf("got %+v", g)
	}
	for i, w := range wants {
		c := g.Contributors[i]
		s := c.Split
		if c.Key.Value != w.key || string(c.Status) != w.status || c.Change.Amount.String() != w.change || !s.Available ||
			s.Volume.Amount.String() != w.volume || s.Price.Amount.String() != w.price || s.NewOrRemoved.Amount.String() != w.newOrRemoved {
			t.Errorf("contributor %d: got %+v %+v", i, c, s)
		}
	}
	all, err := e.Contributors(context.Background(), analytics.ContributorsRequest{QueryOptions: usdActual, PeriodA: august, PeriodB: september})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Groups[0].Contributors) != 5 || all.Groups[0].Rest != nil {
		t.Fatalf("got %+v", all.Groups[0])
	}
}

func TestGoldenRecordsPages(t *testing.T) {
	e := golden(t)
	ctx := context.Background()
	var ids []string
	cursor := ""
	for page := 0; ; page++ {
		res, err := e.Records(ctx, analytics.RecordsRequest{Period: september, Limit: 4, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if res.TotalCount != 9 || len(res.Sources) != 1 || res.Sources[0].RecordCount != 9 {
			t.Fatalf("got total %d and sources %+v", res.TotalCount, res.Sources)
		}
		for _, r := range res.Records {
			ids = append(ids, r.ID)
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	if len(ids) != 9 {
		t.Fatalf("got %d records over the pages", len(ids))
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("record %s is on two pages", id)
		}
		seen[id] = true
	}
	if _, err := e.Records(ctx, analytics.RecordsRequest{Period: september, Cursor: "bad"}); err == nil {
		t.Fatal("a bad cursor gave no error")
	}
}

func TestGoldenCoverageAndMonthlySpend(t *testing.T) {
	e := golden(t)
	ctx := context.Background()
	c, err := e.Coverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.FirstDate.String() != "2026-08-01" || c.ReferenceDate.String() != "2026-09-30" || c.ProvisionalDays != 0 {
		t.Fatalf("got %+v", c)
	}
	if len(c.Accounts) != 2 || c.Accounts[0].BillingAccountID != "acct-1" || c.Currencies[0].Currency != "USD" {
		t.Fatalf("got accounts %+v and currencies %+v", c.Accounts, c.Currencies)
	}
	spends, err := e.MonthlySpends(ctx, usdActual.Scope, domain.MeasureEffective)
	if err != nil {
		t.Fatal(err)
	}
	if len(spends) != 1 || spends[0].Amount.Amount.String() != "337.0000000000" || spends[0].Scaled || spends[0].DaysOfData != 30 {
		t.Fatalf("got %+v", spends)
	}
}
