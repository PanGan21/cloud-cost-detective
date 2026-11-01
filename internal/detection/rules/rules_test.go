package rules

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func weekend(day int) bool {
	w := start.AddDays(day).Time().Weekday()
	return w == time.Saturday || w == time.Sunday
}

// transfer is a service with a weekly pattern: weekends cost 40 % less.
func transfer(d *data, days int, spikeDay int) {
	d.daily(0, days-1, charge{service: "Data Transfer"}, func(day int) int64 {
		v := wobble(10000, day, 5)
		if weekend(day) {
			v = v * 6 / 10
		}
		if day == spikeDay {
			v = 40000
		}
		return v
	})
	d.daily(0, days-1, charge{service: "Compute", resource: "vm-1"}, func(int) int64 { return 50000 })
}

func TestSpike(t *testing.T) {
	d := &data{}
	transfer(d, 70, 60)
	e := d.workspace(t)
	found := evaluated(t, evaluate(t, e, spike{}, domain.Date{}))
	if len(found) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(found), found)
	}
	f := found[0]
	if filterValue(f.Scope, domain.DimensionService) != "Data Transfer" || f.EventStart.Compare(start.AddDays(60)) != 0 ||
		f.EventEnd.Compare(start.AddDays(60)) != 0 || f.ImpactLabel != domain.ImpactOneTime || f.Impact.Amount.CmpTo(domain.DecimalOf(250)) < 0 {
		t.Fatalf("got %+v", f)
	}
	if f.Confidence != domain.ConfidenceHigh || len(f.Evidence) != 3 || f.Observation.Chart == nil || len(f.NextSteps.Investigate) == 0 {
		t.Fatalf("got confidence %s, evidence %+v", f.Confidence, f.Evidence)
	}
	base := *f.Observation.BaselinePeriod
	if chart := refPeriod(t, f.Observation.Chart); chart.From != base.From {
		t.Errorf("the chart must start at the baseline %v: got %v", base, chart)
	}
	event := domain.Period{From: *f.EventStart, To: *f.EventEnd}
	if a, b := comparePeriods(t, f.Evidence[0].QueryRef); f.Evidence[0].ValueIsTotal || a != base || b != event {
		t.Errorf("E1 must compare the baseline with the event, and the usual cost is no total: got %+v", f.Evidence[0])
	}
	if e := f.Evidence[1]; e.ValueIsTotal || refPeriod(t, e.QueryRef) != base {
		t.Errorf("the score must select the records of the baseline: got %+v", e)
	}
	if e := f.Evidence[1]; !strings.HasPrefix(e.Label, "Rise above normal ups and downs") || e.Value.Unit != "times" {
		t.Errorf("the score must say that it measures the ups and downs, not the cost: got %+v", e)
	}
	checkTotals(t, e, f)
}

// checkTotals runs the query of each evidence item whose records have a sum equal
// to its value. It checks that the totals equal the value and the previous value.
func checkTotals(t *testing.T, e *analytics.Engine, f detection.Finding) {
	t.Helper()
	checked := 0
	for _, ev := range f.Evidence {
		if !ev.ValueIsTotal {
			continue
		}
		checked++
		got, previous := queryTotals(t, e, ev.QueryRef)
		if got.CmpTo(ev.Value.Money.Amount) != 0 {
			t.Errorf("%s %s: the records add up to %s, the value is %s", ev.ID, ev.Label, got, ev.Value.Money.Amount)
		}
		if previous != nil && (ev.Previous == nil || previous.CmpTo(ev.Previous.Money.Amount) != 0) {
			t.Errorf("%s %s: the earlier records add up to %s, the previous value is %+v", ev.ID, ev.Label, previous, ev.Previous)
		}
	}
	if checked == 0 {
		t.Errorf("%s has no evidence whose records add up to its value", f.Title)
	}
}

// queryTotals returns the net total of a records or summary query, or the
// totals of the later and the earlier period of a compare query.
func queryTotals(t *testing.T, e *analytics.Engine, ref *domain.QueryRef) (domain.Decimal, *domain.Decimal) {
	t.Helper()
	ctx := t.Context()
	switch ref.Function {
	case domain.QueryRecords, domain.QuerySummary:
		var req analytics.SummaryRequest
		if err := json.Unmarshal(ref.Params, &req); err != nil {
			t.Fatal(err)
		}
		req.Measure = domain.MeasureEffective
		res, err := e.Summary(ctx, req)
		if err != nil || len(res.Groups) != 1 {
			t.Fatalf("summary of %s: %v, groups %+v", ref.Params, err, res.Groups)
		}
		return res.Groups[0].Net.Amount, nil
	case domain.QueryCompare:
		var req analytics.CompareRequest
		if err := json.Unmarshal(ref.Params, &req); err != nil {
			t.Fatal(err)
		}
		res, err := e.Compare(ctx, req)
		if err != nil || len(res.Groups) != 1 {
			t.Fatalf("compare of %s: %v, groups %+v", ref.Params, err, res.Groups)
		}
		return res.Groups[0].Total.B.Amount, &res.Groups[0].Total.A.Amount
	}
	t.Fatalf("query %s has no total", ref.Function)
	return domain.Decimal{}, nil
}

// comparePeriods returns the earlier and the later period of a compare query.
func comparePeriods(t *testing.T, ref *domain.QueryRef) (domain.Period, domain.Period) {
	t.Helper()
	var params struct {
		PeriodA domain.Period `json:"period_a"`
		PeriodB domain.Period `json:"period_b"`
	}
	if ref.Function != domain.QueryCompare {
		t.Fatalf("got the function %s, want compare", ref.Function)
	}
	if err := json.Unmarshal(ref.Params, &params); err != nil {
		t.Fatal(err)
	}
	return params.PeriodA, params.PeriodB
}

// refPeriod returns the period of a query reference.
func refPeriod(t *testing.T, ref *domain.QueryRef) domain.Period {
	t.Helper()
	var params struct{ Period domain.Period }
	if err := json.Unmarshal(ref.Params, &params); err != nil {
		t.Fatal(err)
	}
	return params.Period
}

// A spike spread over 10 services is too small in each service, but not in the account total.
func TestSpikeOfTheAccountTotal(t *testing.T) {
	d := &data{}
	for i := range 10 {
		d.daily(0, 69, charge{service: fmt.Sprintf("Service %d", i)}, func(day int) int64 {
			if day == 60 {
				return 1400
			}
			return wobble(1000, day, 5)
		})
	}
	found := evaluated(t, evaluate(t, d.workspace(t), spike{}, domain.Date{}))
	if len(found) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(found), found)
	}
	f := found[0]
	if filterValue(f.Scope, domain.DimensionService) != "" || filterValue(f.Scope, domain.DimensionBillingAccount) != "acct-1" ||
		f.EventStart.Compare(start.AddDays(60)) != 0 || f.Title != "Cost in acct-1 spiked on Mar 6" {
		t.Fatalf("got %+v", f)
	}
}

func TestSpikeIgnoresNormalFluctuation(t *testing.T) {
	d := &data{}
	transfer(d, 100, -1)
	if found := evaluated(t, evaluate(t, d.workspace(t), spike{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestSpikeNeedsHistory(t *testing.T) {
	d := &data{}
	transfer(d, 12, -1)
	notEnoughHistory(t, evaluate(t, d.workspace(t), spike{}, domain.Date{}), 14)
}

func TestSpikeIsTheSameOnTwoRunDates(t *testing.T) {
	d := &data{}
	transfer(d, 70, 60)
	e := d.workspace(t)
	ref := start.AddDays(67)
	a := evaluated(t, evaluate(t, e, spike{}, ref))
	b := evaluated(t, evaluate(t, e, spike{}, ref.AddDays(-4)))
	sameFindings(t, a, b)
	if a[0].Impact != b[0].Impact {
		t.Fatalf("the impact of a past event changed: %s and %s", a[0].Impact, b[0].Impact)
	}
}

// A lookback window that starts inside an event must not move the start of the event.
func TestSpikeStartDoesNotDependOnTheLookback(t *testing.T) {
	d := &data{}
	d.daily(0, 69, charge{service: "Data Transfer"}, func(day int) int64 {
		if day >= 60 && day <= 64 {
			return 40000
		}
		return wobble(10000, day, 5)
	})
	e := d.workspace(t)
	ref := start.AddDays(69)
	for _, from := range []int{38, 61, 63} {
		found := evaluated(t, evaluateLookback(t, e, spike{}, ref, 69-from+1))
		if len(found) != 1 || found[0].EventStart.Compare(start.AddDays(60)) != 0 || found[0].EventEnd.Compare(start.AddDays(64)) != 0 {
			t.Fatalf("lookback from day %d: got %+v", from, found)
		}
	}
	if found := evaluated(t, evaluateLookback(t, e, spike{}, ref, 69-65+1)); len(found) != 0 {
		t.Fatalf("an event that ends before the lookback window: got %+v", found)
	}
}

func TestSpikeLeavesOutRecurringCharges(t *testing.T) {
	d := &data{}
	transfer(d, 70, -1)
	for _, day := range []int{26, 55} {
		d.add(charge{day: day, service: "Data Transfer", cents: 200000, frequency: "recurring"})
	}
	if found := evaluated(t, evaluate(t, d.workspace(t), spike{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

// usage is one SKU with 1000 hours each day at 0.10 for each hour. Another
// SKU of the service changes its cost by up to 50 % each day. Thus the extra
// usage is not a cost spike of the service.
func usage(d *data, days, spikeDay int) {
	usageOnly(d, days, spikeDay)
	d.daily(0, days-1, charge{service: "Compute", sku: "vm-spot"}, func(day int) int64 { return wobble(50000, day, 50) })
}

// usageOnly is the SKU of usage, alone in its service.
func usageOnly(d *data, days, spikeDay int) {
	for day := range days {
		q := wobble(1000, day, 5)
		if day == spikeDay {
			q = 4000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: q, cents: q * 10})
	}
}

func TestUsageChange(t *testing.T) {
	d := &data{}
	usage(d, 70, 50)
	found := evaluated(t, evaluate(t, d.workspace(t), usageChange{}, domain.Date{}))
	if len(found) != 1 || filterValue(found[0].Scope, domain.DimensionSKU) != "vm-4" ||
		found[0].EventStart.Compare(start.AddDays(50)) != 0 || found[0].Observation.Observed.Unit != "hours" {
		t.Fatalf("got %+v", found)
	}
}

// The extra usage is also a cost spike of the service. When the spike rule
// finds it in the same run, the spike finding already shows it.
func TestUsageChangeLeavesOutACostSpikeOfTheService(t *testing.T) {
	d := &data{}
	usageOnly(d, 70, 50)
	e := d.workspace(t)
	// The usage on day 50 is not a cost spike of the service, but day 60 is.
	d = &data{}
	usage(d, 70, 50)
	d.add(charge{day: 60, service: "Compute", sku: "vm-extra", cents: 500000})
	otherDay := d.workspace(t)
	spikeID, usageID := spike{}.ID(), usageChange{}.ID()
	stricter := detection.Params{"min_z": domain.MustDecimal("20"), "min_increase_percent": domain.MustDecimal("1000")}
	for name, c := range map[string]struct {
		e           *analytics.Engine
		spike       detection.Setting
		spikes, use int
	}{
		"spike rule on":        {e, detection.Setting{Enabled: true}, 1, 0},
		"spike rule off":       {e, detection.Setting{}, 0, 1},
		"stricter spike rule":  {e, detection.Setting{Enabled: true, Params: stricter}, 0, 1},
		"spike on another day": {otherDay, detection.Setting{Enabled: true}, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			found := runSpikeAndUsage(t, c.e, map[string]detection.Setting{spikeID: c.spike})
			if len(found[spikeID]) != c.spikes || len(found[usageID]) != c.use {
				t.Fatalf("got %d spikes and %d usage changes, want %d and %d", len(found[spikeID]), len(found[usageID]), c.spikes, c.use)
			}
			if c.use == 1 && found[usageID][0].EventStart.Compare(start.AddDays(50)) != 0 {
				t.Fatalf("got %+v", found[usageID][0])
			}
		})
	}
}

// A spike of another service on the same day does not show the extra usage.
func TestUsageChangeKeepsASpikeOfAnotherService(t *testing.T) {
	d := &data{}
	usage(d, 70, 50)
	d.daily(0, 69, charge{service: "Storage", sku: "disk"}, func(day int) int64 {
		if day == 50 {
			return 100000
		}
		return wobble(10000, day, 5)
	})
	found := runSpikeAndUsage(t, d.workspace(t), map[string]detection.Setting{})
	if spikes := found[spike{}.ID()]; len(spikes) != 1 || filterValue(spikes[0].Scope, domain.DimensionService) != "Storage" {
		t.Fatalf("got spikes %+v", spikes)
	}
	if len(found[usageChange{}.ID()]) != 1 {
		t.Fatalf("got %+v", found[usageChange{}.ID()])
	}
}

// secondUnit adds the charges of the SKU vm-4 again in the unit GB, so that the SKU has two units.
func secondUnit(d *data) {
	for _, c := range d.charges {
		if c.sku == "vm-4" {
			c.unit = "GB"
			d.add(c)
		}
	}
}

// A SKU with two units would give two findings with the same key, so the rule omits it.
func TestUsageChangeLeavesOutASKUWithTwoUnits(t *testing.T) {
	d := &data{}
	usage(d, 70, 50)
	secondUnit(d)
	res := evaluate(t, d.workspace(t), usageChange{}, domain.Date{})
	if found := evaluated(t, res); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
	if want := []string{"Omitted 1 SKU with more than one unit: vm-4 in acct-1."}; !slices.Equal(res.Notes, want) {
		t.Fatalf("got notes %q, want %q", res.Notes, want)
	}
}

func TestUsageChangeIgnoresNormalFluctuation(t *testing.T) {
	d := &data{}
	usage(d, 70, -1)
	if found := evaluated(t, evaluate(t, d.workspace(t), usageChange{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestUsageChangeNeedsHistory(t *testing.T) {
	d := &data{}
	usage(d, 12, -1)
	notEnoughHistory(t, evaluate(t, d.workspace(t), usageChange{}, domain.Date{}), 14)
}

func TestUsageChangeIsTheSameOnTwoRunDates(t *testing.T) {
	d := &data{}
	usage(d, 70, 50)
	e := d.workspace(t)
	ref := start.AddDays(67)
	sameFindings(t, evaluated(t, evaluate(t, e, usageChange{}, ref)), evaluated(t, evaluate(t, e, usageChange{}, ref.AddDays(-5))))
}

// newService adds a service that starts on day first, or no new service when first is negative.
func newService(d *data, days, first int) {
	d.daily(0, days-1, charge{service: "Compute", resource: "vm-1"}, func(day int) int64 { return wobble(50000, day, 5) })
	if first >= 0 {
		d.daily(first, days-1, charge{service: "Vector DB", resource: "vdb-1", tags: "env=prod"}, func(int) int64 { return 4000 })
	}
}

func TestNewCost(t *testing.T) {
	d := &data{}
	newService(d, 70, 55)
	e := d.workspace(t)
	found := evaluated(t, evaluate(t, e, newCost{}, domain.Date{}))
	if len(found) != 1 {
		t.Fatalf("got %d findings, want 1 for the service and none for its resource: %+v", len(found), found)
	}
	checkTotals(t, e, found[0])
	f := found[0]
	if filterValue(f.Scope, domain.DimensionService) != "Vector DB" || filterValue(f.Scope, domain.DimensionResource) != "" ||
		f.EventStart.Compare(start.AddDays(55)) != 0 || f.ImpactLabel != domain.ImpactIfItContinues ||
		f.Impact.Amount.CmpTo(domain.MustDecimal("1217.6")) != 0 {
		t.Fatalf("got %+v", f)
	}
	// Base risk medium, raised by the production tag.
	if f.Risk != domain.RiskHigh || len(f.RiskReasons) != 2 {
		t.Fatalf("got risk %s %v", f.Risk, f.RiskReasons)
	}
}

func TestNewCostIgnoresCostsFromTheStart(t *testing.T) {
	d := &data{}
	newService(d, 70, -1)
	if found := evaluated(t, evaluate(t, d.workspace(t), newCost{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestNewCostNeedsHistory(t *testing.T) {
	d := &data{}
	newService(d, 12, 5)
	notEnoughHistory(t, evaluate(t, d.workspace(t), newCost{}, domain.Date{}), 15)
}

func TestNewCostIsTheSameOnTwoRunDates(t *testing.T) {
	d := &data{}
	newService(d, 70, 55)
	e := d.workspace(t)
	ref := start.AddDays(67)
	sameFindings(t, evaluated(t, evaluate(t, e, newCost{}, ref)), evaluated(t, evaluate(t, e, newCost{}, ref.AddDays(-3))))
}

// buckets adds a log bucket and a flat bucket in the same service. When grows
// is true, the log bucket grows by 8 % of its first week each week.
func buckets(d *data, days int, grows bool) {
	d.daily(0, days-1, charge{service: "Object Storage", resource: "logs"}, func(day int) int64 {
		if grows {
			return 1000 + int64(day/7)*80
		}
		return wobble(1000, day, 5)
	})
	d.daily(0, days-1, charge{service: "Object Storage", resource: "media"}, func(day int) int64 { return wobble(5000, day, 2) })
}

func TestSustainedGrowth(t *testing.T) {
	d := &data{}
	buckets(d, 72, true)
	e := d.workspace(t)
	found := evaluated(t, evaluate(t, e, sustainedGrowth{}, domain.Date{}))
	if len(found) != 1 || filterValue(found[0].Scope, domain.DimensionResource) != "logs" || found[0].EventStart != nil ||
		found[0].ImpactLabel != domain.ImpactAddedEachMonth || found[0].Impact.Amount.Sign() <= 0 {
		t.Fatalf("got %+v", found)
	}
	f := found[0]
	var chart analytics.TrendRequest
	if err := json.Unmarshal(f.Observation.Chart.Params, &chart); err != nil {
		t.Fatal(err)
	}
	// The chart shows the weeks that the rule sums: 7-day weeks that end at the reference date.
	if !chart.RollingWeeks || chart.Period.From != f.Observation.BaselinePeriod.From || chart.Period.To != f.Observation.Period.To {
		t.Errorf("got chart %+v", chart)
	}
	if recent := refPeriod(t, f.Evidence[2].QueryRef); recent.Days() != 7*(recentWeeks+1) || recent.To != f.Observation.Period.To {
		t.Errorf("E3 must select the 7 weeks that its 6 comparisons read: got %v", recent)
	}
	checkTotals(t, e, f)
}

// An earlier version allowed a shorter minimum history than the 6 weeks that the rule reads.
func TestSustainedGrowthWithAShortMinimumHistory(t *testing.T) {
	d := &data{}
	buckets(d, 40, true)
	res := evaluateWith(t, d.workspace(t), sustainedGrowth{}, domain.Date{}, domain.DefaultLookbackDays,
		detection.Params{"min_history_weeks": domain.DecimalOf(4)})
	if found := evaluated(t, res); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestSustainedGrowthIgnoresNormalFluctuation(t *testing.T) {
	d := &data{}
	buckets(d, 72, false)
	if found := evaluated(t, evaluate(t, d.workspace(t), sustainedGrowth{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestSustainedGrowthNeedsHistory(t *testing.T) {
	d := &data{}
	buckets(d, 30, true)
	notEnoughHistory(t, evaluate(t, d.workspace(t), sustainedGrowth{}, domain.Date{}), 49)
}

// The minimum history is the current week and 6 weeks before it. Thus the
// rule counts the growth of 6 weeks, and the impact compares with 6 weeks ago.
func TestSustainedGrowthAtTheMinimumHistory(t *testing.T) {
	d := &data{}
	// The last 2 days are not settled.
	buckets(d, 50, true)
	notEnoughHistory(t, evaluate(t, d.workspace(t), sustainedGrowth{}, domain.Date{}), 49)

	d = &data{}
	buckets(d, 51, true)
	all := detection.Params{"min_growth_weeks": domain.DecimalOf(6)}
	found := evaluated(t, evaluateWith(t, d.workspace(t), sustainedGrowth{}, domain.Date{}, domain.DefaultLookbackDays, all))
	// The daily cost rose from 10.00 to 14.80 in 6 weeks: 4.80 × 30.44.
	if len(found) != 1 || found[0].Impact.Amount.CmpTo(domain.MustDecimal("146.112")) != 0 ||
		found[0].ConfidenceReasons[0] != "The cost grew in 6 of the last 6 weeks." {
		t.Fatalf("got %+v", found)
	}
}

func TestSustainedGrowthIsTheSameOnTwoRunDates(t *testing.T) {
	d := &data{}
	buckets(d, 72, true)
	e := d.workspace(t)
	ref := start.AddDays(69)
	sameFindings(t, evaluated(t, evaluate(t, e, sustainedGrowth{}, ref)), evaluated(t, evaluate(t, e, sustainedGrowth{}, ref.AddDays(-3))))
}

// monthlyCompute adds a service that costs 100.00 each day, and 150.00 from March when rises is true.
func monthlyCompute(d *data, days int, rises bool) {
	d.daily(0, days-1, charge{service: "Compute", resource: "vm-1"}, func(day int) int64 {
		if rises && start.AddDays(day).Time().Month() >= time.March {
			return 15000
		}
		return wobble(10000, day, 3)
	})
}

// The data runs from Jan 5 to Apr 5, so the reference date is Apr 3 and the last full month is March.
const throughApril5 = 91

func TestPeriodChange(t *testing.T) {
	d := &data{}
	monthlyCompute(d, throughApril5, true)
	e := d.workspace(t)
	found := evaluated(t, evaluate(t, e, periodChange{}, domain.Date{}))
	if len(found) != 1 {
		t.Fatalf("got %d findings, want 1 for the service and none for the account: %+v", len(found), found)
	}
	checkTotals(t, e, found[0])
	f := found[0]
	if filterValue(f.Scope, domain.DimensionService) != "Compute" || f.EventStart.String() != "2026-03-01" ||
		f.EventEnd.String() != "2026-03-31" || f.Observation.BaselinePeriod.From.String() != "2026-02-01" {
		t.Fatalf("got %+v", f)
	}
}

// The largest change names its dimension in the query, so that a reader can tell a tag from a service.
func TestLargestChangeNamesItsDimension(t *testing.T) {
	g := group{series: analytics.Series{Currency: "USD", CostKind: domain.CostKindActual}}
	top := analytics.ContributorsResponse{Groups: []analytics.ContributorsGroup{{
		CostGroup: analytics.CostGroup{Currency: "USD", CostKind: domain.CostKindActual},
		Contributors: []analytics.Contributor{{
			Dimension: domain.TagDimension("cost_center"), Key: analytics.DimensionKey{Kind: analytics.KeyValue, Value: "x"},
			Change: domain.MustMoney("5", "USD"),
		}},
	}}}
	var rf refs
	ev, ok := topContributor(&rf, top, g, domain.Period{}, domain.Period{})
	var req analytics.ContributorsRequest
	if !ok || rf.err != nil || json.Unmarshal(ev.QueryRef.Params, &req) != nil || req.Dimension != "tag:cost_center" {
		t.Fatalf("got %+v, %v", ev, rf.err)
	}
	// The query also keeps the value, so that redaction finds it there and not only in the label.
	if f := req.Scope.Filters; len(f) != 1 || f[0].Dimension != "tag:cost_center" || len(f[0].Values) != 1 || f[0].Values[0] != "x" {
		t.Fatalf("got the filters %+v", f)
	}
}

func TestPeriodChangeIgnoresNormalFluctuation(t *testing.T) {
	d := &data{}
	monthlyCompute(d, throughApril5, false)
	if found := evaluated(t, evaluate(t, d.workspace(t), periodChange{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestPeriodChangeNeedsHistory(t *testing.T) {
	d := &data{}
	monthlyCompute(d, 12, false)
	res := evaluate(t, d.workspace(t), periodChange{}, domain.Date{})
	if res.Status != domain.RuleNotEnoughHistory || res.HistoryDays >= res.RequiredHistoryDays {
		t.Fatalf("got %+v", res)
	}
}

func TestPeriodChangeIsTheSameOnTwoRunDates(t *testing.T) {
	d := &data{}
	monthlyCompute(d, throughApril5, true)
	e := d.workspace(t)
	sameFindings(t, evaluated(t, evaluate(t, e, periodChange{}, domain.MustDate("2026-04-03"))),
		evaluated(t, evaluate(t, e, periodChange{}, domain.MustDate("2026-04-02"))))
}

// price adds a SKU with 1000 hours each day at 0.20 an hour, and 0.24 from day rise.
func price(d *data, days, rise int, pct int) {
	for day := range days {
		cents := wobble(20000, day, pct)
		if rise >= 0 && day >= rise {
			cents = 24000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: 1000, cents: cents})
	}
}

func TestUnitRateChange(t *testing.T) {
	d := &data{}
	price(d, 93, 50, 0)
	found := evaluated(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{}))
	if len(found) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(found), found)
	}
	f := found[0]
	if filterValue(f.Scope, domain.DimensionSKU) != "vm-4" || f.EventStart.Compare(start.AddDays(50)) != 0 ||
		f.Observation.Baseline.Number.CmpTo(domain.MustDecimal("0.2")) != 0 || f.Observation.Observed.Number.CmpTo(domain.MustDecimal("0.24")) != 0 ||
		f.Impact.Amount.CmpTo(domain.MustDecimal("1200")) != 0 {
		t.Fatalf("got %+v", f)
	}
	if v := f.Evidence[0].Value; v.Number.String() != "0.2400" || f.Observation.Baseline.Number.String() != "0.2000" {
		t.Fatalf("rates must have 4 decimal places: got %+v and %+v", v, f.Observation.Baseline)
	}
	// The new price holds to the reference date, and the baseline is the 28 days just before the change.
	if f.EventEnd.Compare(start.AddDays(90)) != 0 || f.Observation.BaselinePeriod.From.Compare(start.AddDays(22)) != 0 ||
		f.Observation.BaselinePeriod.To.Compare(start.AddDays(49)) != 0 {
		t.Fatalf("got event to %s and baseline %+v", f.EventEnd, f.Observation.BaselinePeriod)
	}
	if a, b := comparePeriods(t, f.Evidence[0].QueryRef); a != *f.Observation.BaselinePeriod || b != f.Observation.Period {
		t.Errorf("E1 must compare the baseline with the new price: got %v and %v", a, b)
	}
}

// The event ends on the last day of the new price.
func TestUnitRateChangeEndsWhenThePriceReturns(t *testing.T) {
	d := &data{}
	for day := range 93 {
		cents := int64(20000)
		if day >= 50 && day <= 70 {
			cents = 24000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: 1000, cents: cents})
	}
	found := evaluated(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{}))
	if len(found) != 1 || found[0].EventStart.Compare(start.AddDays(50)) != 0 || found[0].EventEnd.Compare(start.AddDays(70)) != 0 {
		t.Fatalf("got %+v", found)
	}
}

// One cheaper day does not end the event, so the whole rise is one finding.
func TestUnitRateChangeKeepsTheEventOverADip(t *testing.T) {
	d := &data{}
	for day := range 93 {
		cents := int64(20000)
		if day >= 50 && day != 53 {
			cents = 24000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: 1000, cents: cents})
	}
	found := evaluated(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{}))
	if len(found) != 1 || found[0].EventStart.Compare(start.AddDays(50)) != 0 || found[0].EventEnd.Compare(start.AddDays(90)) != 0 {
		t.Fatalf("got %+v", found)
	}
}

// A drop of a week or more ends the event, and the rise after it is a new event.
func TestUnitRateChangeRisesAgainAfterADrop(t *testing.T) {
	d := &data{}
	for day := range 93 {
		cents := int64(20000)
		if day >= 50 && (day < 60 || day >= 70) {
			cents = 24000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: 1000, cents: cents})
	}
	found := evaluated(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{}))
	if len(found) != 2 || found[0].EventEnd.Compare(start.AddDays(59)) != 0 || found[1].EventStart.Compare(start.AddDays(70)) != 0 ||
		found[1].EventEnd.Compare(start.AddDays(90)) != 0 {
		t.Fatalf("got %+v", found)
	}
}

// A second rise after the first one makes a second event.
func TestUnitRateChangeTwoRises(t *testing.T) {
	d := &data{}
	for day := range 120 {
		cents := int64(20000)
		switch {
		case day >= 85:
			cents = 30000
		case day >= 40:
			cents = 24000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: 1000, cents: cents})
	}
	found := evaluated(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{}))
	if len(found) != 2 || found[0].EventStart.Compare(start.AddDays(40)) != 0 || found[0].EventEnd.Compare(start.AddDays(84)) != 0 ||
		found[1].EventStart.Compare(start.AddDays(85)) != 0 || found[1].Observation.Baseline.Number.String() != "0.2400" {
		t.Fatalf("got %+v", found)
	}
}

func TestSingularUnit(t *testing.T) {
	for unit, want := range map[string]string{"Hours": "hour", "hours": "hour", "GB": "GB", "GB-Mo": "GB-Mo", "1K Requests": "1K request", "Class": "class"} {
		if got := singularUnit(unit); got != want {
			t.Errorf("%q: got %q, want %q", unit, got, want)
		}
	}
	if got := lowerUnit("Hours"); got != "hours" {
		t.Errorf("got %q, want hours", got)
	}
}

func TestUnitRateChangeLeavesOutASKUWithTwoUnits(t *testing.T) {
	d := &data{}
	price(d, 93, 50, 0)
	secondUnit(d)
	res := evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{})
	if found := evaluated(t, res); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
	if want := []string{"Omitted 1 SKU with more than one unit: vm-4 in acct-1."}; !slices.Equal(res.Notes, want) {
		t.Fatalf("got notes %q, want %q", res.Notes, want)
	}
}

func TestUnitRateChangeIgnoresNormalFluctuation(t *testing.T) {
	d := &data{}
	price(d, 93, -1, 3)
	if found := evaluated(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestUnitRateChangeIgnoresLowerPrices(t *testing.T) {
	d := &data{}
	for day := range 93 {
		cents := int64(20000)
		if day >= 50 {
			cents = 15000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: 1000, cents: cents})
	}
	if found := evaluated(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got %+v", found)
	}
}

func TestUnitRateChangeNeedsHistory(t *testing.T) {
	d := &data{}
	price(d, 20, -1, 0)
	notEnoughHistory(t, evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{}), 35)
}

func TestUnitRateChangeIsTheSameOnTwoRunDates(t *testing.T) {
	d := &data{}
	// The price returns to 0.20 on day 80, so the event is in the past on both run dates.
	for day := range 93 {
		cents := int64(20000)
		if day >= 50 && day < 80 {
			cents = 24000
		}
		d.add(charge{day: day, service: "Compute", sku: "vm-4", quantity: 1000, cents: cents})
	}
	e := d.workspace(t)
	ref := start.AddDays(90)
	a := evaluated(t, evaluate(t, e, unitRateChange{}, ref))
	b := evaluated(t, evaluate(t, e, unitRateChange{}, ref.AddDays(-3)))
	sameFindings(t, a, b)
	if a[0].EventEnd.Compare(*b[0].EventEnd) != 0 {
		t.Fatalf("the end of a past event changed: %s and %s", a[0].EventEnd, b[0].EventEnd)
	}
}

func TestUnitRateChangeStartDoesNotDependOnTheLookback(t *testing.T) {
	d := &data{}
	price(d, 93, 50, 0)
	e := d.workspace(t)
	ref := start.AddDays(92)
	for _, from := range []int{40, 55, 57} {
		found := evaluated(t, evaluateLookback(t, e, unitRateChange{}, ref, 92-from+1))
		if len(found) != 1 || found[0].EventStart.Compare(start.AddDays(50)) != 0 {
			t.Fatalf("lookback from day %d: got %+v", from, found)
		}
	}
}

func TestOffScheduleNeedsHourlyDataAndASchedule(t *testing.T) {
	rc := detection.RuleContext{Available: []domain.DataNeed{domain.NeedCostDaily}}
	out, err := detection.Run(t.Context(), All(), map[string]detection.Setting{"anomaly.off_schedule": {Enabled: true}}, rc,
		func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(out, func(o detection.Outcome) bool { return o.Rule.ID() == "anomaly.off_schedule" })
	if i < 0 || out[i].Result.Status != domain.RuleMissingData ||
		len(out[i].Result.Needs) != 2 || out[i].Result.Reason != "Needs hourly cost data and a schedule of working hours." {
		t.Fatalf("got %+v", out)
	}
}

// More days of data never move the start of an event or split it, also on a
// noisy price. Thus each event keeps one finding from run to run.
func TestUnitRateChangeStartIsStableWhenDataArrives(t *testing.T) {
	d := &data{}
	seed := uint32(7)
	for day := range 80 {
		seed = seed*1664525 + 1013904223
		d.add(charge{day: day, service: "BigQuery", sku: "Analysis", quantity: 4, cents: 100 + int64(seed>>16)%200})
	}
	e := d.workspace(t)
	starts := func(ref int) map[string]bool {
		out := map[string]bool{}
		for _, f := range evaluated(t, evaluate(t, e, unitRateChange{}, start.AddDays(ref))) {
			out[f.EventStart.String()] = true
		}
		return out
	}
	total := 0
	for ref := 40; ref < 79; ref++ {
		before, after := starts(ref), starts(ref+1)
		total += len(before)
		for s := range before {
			if !after[s] {
				t.Fatalf("the event from %s on day %d is gone on day %d: %v", s, ref, ref+1, after)
			}
		}
	}
	if total == 0 {
		t.Fatal("the test data has no events")
	}
}

// A credit on one day makes the days around it look like a change. The
// anomaly rules omit credits, so flat usage gives no finding.
func TestCreditInTheBaselineMakesNoFinding(t *testing.T) {
	d := &data{}
	// Day 69 is Sunday Mar 15. The credit falls on Sunday Mar 8, in the week before the last full week.
	d.daily(0, 69, charge{service: "Compute"}, func(int) int64 { return 10000 })
	d.add(charge{day: 62, service: "Compute", cents: -30000, category: "credit", frequency: "one_time"})
	e := d.workspace(t)
	ref := start.AddDays(69)
	for _, r := range []detection.Rule{periodChange{}, spike{}, sustainedGrowth{}, newCost{}} {
		if found := evaluated(t, evaluate(t, e, r, ref)); len(found) != 0 {
			t.Errorf("%s: got %+v", r.ID(), found)
		}
	}
}

// A week compared with one week before is a short baseline, so the confidence is not high.
func TestWeekChangeIsNotHighConfidence(t *testing.T) {
	d := &data{}
	d.daily(0, 69, charge{service: "Compute"}, func(day int) int64 {
		if day >= 63 {
			return 15000
		}
		return 10000
	})
	found := evaluated(t, evaluate(t, d.workspace(t), periodChange{}, start.AddDays(69)))
	if len(found) != 1 || found[0].EventStart.String() != "2026-03-09" || found[0].Confidence != domain.ConfidenceMedium {
		t.Fatalf("got %+v", found)
	}
}

// Each account has its own reference date. New data of one account does not
// change the findings of another account.
func TestNewDataOfOneAccountKeepsTheFindingsOfAnother(t *testing.T) {
	a := &data{}
	spikeAt := func(c charge, to int) func(*data) {
		return func(d *data) {
			d.daily(0, to, c, func(day int) int64 {
				if day == 50 {
					return 40000
				}
				return wobble(10000, day, 5)
			})
			price(d, to+1, 40, 0)
		}
	}
	spikeAt(charge{service: "Data Transfer"}, 60)(a)
	// A monthly charge spreads past the last day of the account. It must not move the data end of the account.
	a.add(charge{day: 45, service: "Support", cents: 10000, frequency: "recurring", length: 30})
	// The same account in a second currency has a data end of its own.
	a.daily(0, 90, charge{service: "CDN", currency: "EUR"}, func(day int) int64 { return 2000 + int64(day)*30 })
	b := &data{charges: append([]charge{}, a.charges...)}
	b.daily(0, 120, charge{service: "Storage", account: "acct-2"}, func(day int) int64 { return 5000 + int64(day)*40 })
	alone, both := a.workspace(t), b.workspace(t)
	total := 0
	for _, r := range All() {
		if r.ID() == "anomaly.off_schedule" {
			continue
		}
		var got [2][]string
		for i, e := range []*analytics.Engine{alone, both} {
			res := evaluate(t, e, r, domain.Date{})
			for _, f := range res.Findings {
				if filterValue(f.Scope, domain.DimensionBillingAccount) == "acct-1" && f.Scope.Currencies[0] == "USD" {
					got[i] = append(got[i], identity(f)+" "+f.Title+" "+f.Impact.String())
				}
			}
		}
		if !slices.Equal(got[0], got[1]) {
			t.Errorf("%s: alone %v\nwith new data of acct-2 %v", r.ID(), got[0], got[1])
		}
		total += len(got[0])
	}
	if total < 2 {
		t.Fatalf("the test data of acct-1 must give findings: got %d", total)
	}
}

// Each account and currency has its own dates. A long charge counts with its
// first day, so it does not move the data end of its account.
func TestAccountsHaveTheirOwnDates(t *testing.T) {
	d := &data{}
	d.daily(0, 60, charge{service: "Compute"}, func(int) int64 { return 1000 })
	d.add(charge{day: 45, service: "Support", cents: 10000, frequency: "recurring", length: 30})
	d.daily(10, 90, charge{service: "CDN", currency: "EUR"}, func(int) int64 { return 1000 })
	d.daily(0, 120, charge{service: "Storage", account: "acct-2"}, func(int) int64 { return 1000 })
	rc := ruleContext(t, d.workspace(t), domain.Date{}, domain.DefaultLookbackDays)
	got := map[string]string{}
	for _, a := range rc.Accounts {
		got[a.ID+" "+string(a.Currency)] = a.FirstDate.String() + " " + a.ReferenceDate.String()
	}
	want := map[string]string{
		"acct-1 USD": start.String() + " " + start.AddDays(58).String(),
		"acct-1 EUR": start.AddDays(10).String() + " " + start.AddDays(88).String(),
		"acct-2 USD": start.String() + " " + start.AddDays(118).String(),
	}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A unit that appears only after the reference date of its account has no
// settled day, so the SKU still has one unit.
func TestUnitAfterTheReferenceDateIsLeftOut(t *testing.T) {
	d := &data{}
	price(d, 61, 40, 0)
	d.add(charge{day: 60, service: "Compute", sku: "vm-4", quantity: 3600, unit: "Seconds", cents: 100})
	// Another account reads to day 118, so the query of the rule includes day 60.
	d.daily(0, 120, charge{service: "Storage", account: "acct-2"}, func(int) int64 { return 1000 })
	res := evaluate(t, d.workspace(t), unitRateChange{}, domain.Date{})
	if found := evaluated(t, res); len(found) != 1 || len(res.Notes) != 0 {
		t.Fatalf("got %+v, notes %v", found, res.Notes)
	}
}
