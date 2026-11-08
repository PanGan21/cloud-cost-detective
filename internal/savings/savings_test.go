package savings

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func usd(s string) domain.Money { return domain.MustMoney(s, "USD") }

func dec(s string) domain.Decimal { return domain.MustDecimal(s) }

func obs(id, value string) Assumption {
	return Assumption{ID: id, Value: value, Unit: UnitNumber, Source: SourceObserved}
}

func input(rule, baseline string, observed ...Assumption) Input {
	return Input{RuleID: rule, Baseline: usd(baseline), Observed: observed, PriceSource: PriceObserved, PriceDetail: "The cost of r in the bill"}
}

func run(t *testing.T, in Input, overrides map[string]string) Estimate {
	t.Helper()
	e, err := Calculate(in, overrides, nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func want(t *testing.T, e Estimate, low, expected, high string) {
	t.Helper()
	if !e.Estimated() {
		t.Fatalf("no estimate: %s", e.Formula)
	}
	for _, v := range []struct {
		name string
		got  domain.Decimal
		want string
	}{{"low", *e.Low, low}, {"expected", *e.Expected, expected}, {"high", *e.High, high}} {
		if v.got.CmpTo(dec(v.want)) != 0 {
			t.Errorf("%s = %s, want %s\n%s", v.name, v.got, v.want, e.Formula)
		}
	}
}

func TestFormulasWithTheDefaults(t *testing.T) {
	cases := map[string]struct {
		in                  Input
		low, expected, high string
	}{
		"idle":       {input(RuleIdleCompute, "200"), "100", "200", "200"},
		"oversized":  {input(RuleOversized, "300"), "90", "150", "150"},
		"unattached": {input(RuleUnattachedStorage, "40"), "20", "40", "40"},
		// 1 − 31 GB × 90 ÷ 5200 GB = 0.4634..., high 1 − 31 × 7 ÷ 5200.
		"logs": {input(RuleLogRetention, "413.20", obs(ObservedDailyLogs, "31000000000"), obs(ObservedStoredSize, "5200000000000")),
			"95.75", "191.50", "395.96"},
		"gpu":       {input(RuleGPUUtilization, "400", obs(ObservedIdleShare, "50")), "80", "160", "200"},
		"inference": {input(RuleInferenceUnitCost, "360", obs(ObservedUnitCostNow, "0.625"), obs(ObservedUnitCostThen, "0.5"), obs(ObservedVolume, "800")), "50", "100", "100"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := run(t, c.in, nil)
			rounded := func(d *domain.Decimal) string { return d.Round(2).String() }
			if name == "logs" {
				if rounded(e.Low) != c.low || rounded(e.Expected) != c.expected || rounded(e.High) != c.high {
					t.Fatalf("got %s %s %s\n%s", rounded(e.Low), rounded(e.Expected), rounded(e.High), e.Formula)
				}
				return
			}
			want(t, e, c.low, c.expected, c.high)
			if e.PriceSource != PriceObserved || !strings.HasPrefix(e.Formula, "baseline_cost = ") {
				t.Errorf("got %s %q", e.PriceSource, e.Formula)
			}
		})
	}
}

func TestOverridesChangeTheEstimateAndUseTheNearestLimit(t *testing.T) {
	in := input(RuleLogRetention, "100", obs(ObservedDailyLogs, "1"), obs(ObservedStoredSize, "100"))
	e := run(t, in, map[string]string{KeepLogsDays: "30"})
	want(t, e, "35", "70", "93")
	if a := find(e, KeepLogsDays); a.Source != SourceUserSetting || a.Value != "30" {
		t.Errorf("got %+v", a)
	}
	e = run(t, in, map[string]string{KeepLogsDays: "4000"})
	// T = 3650 makes the expected value negative, so it becomes 0.
	want(t, e, "0", "0", "93")
	if !strings.Contains(e.Formula, "Your value 4000 is above the limit 3650. The estimate uses 3650.") {
		t.Errorf("formula %q", e.Formula)
	}
	e = run(t, in, map[string]string{KeepLogsDays: "1"})
	want(t, e, "46.5", "93", "93")
	if !strings.Contains(e.Formula, "below the limit 7") {
		t.Errorf("formula %q", e.Formula)
	}
	e = run(t, in, map[string]string{"gone": "5"})
	want(t, e, "5", "10", "93")
}

func find(e Estimate, id string) Assumption {
	for _, a := range e.Assumptions {
		if a.ID == id {
			return a
		}
	}
	return Assumption{}
}

func TestOversizedUsesThePriceOfTheSmallerType(t *testing.T) {
	in := input(RuleOversized, "300", obs(ObservedCurrentRate, "0.2"), Assumption{ID: ObservedConsumedUnit, Value: "Hours", Unit: UnitText, Source: SourceObserved})
	finder := func(name string) (TypePrice, error) {
		switch name {
		case "vm-standard-2":
			return TypePrice{Source: PriceUser, Rate: dec("0.05"), Detail: "Your price for vm-standard-2"}, nil
		case "vm-memory-8":
			return TypePrice{Source: PriceObserved, Rate: dec("0.3"), Detail: "vm-memory-8 at 0.3000 USD an hour"}, nil
		}
		return TypePrice{Note: "No price for " + name + "."}, nil
	}
	e, err := Calculate(in, map[string]string{SmallerType: "vm-standard-2"}, finder)
	if err != nil {
		t.Fatal(err)
	}
	want(t, e, "135", "225", "225")
	if e.PriceSource != PriceUser || e.PriceDetail != "Your price for vm-standard-2" {
		t.Errorf("got %s %q", e.PriceSource, e.PriceDetail)
	}
	// The type has a price, so the estimate does not use the smaller size and does not list it.
	if find(e, SmallerSize).ID != "" {
		t.Errorf("assumptions %+v", e.Assumptions)
	}
	// A type that is not cheaper gives no savings, and the formula says why.
	e, err = Calculate(in, map[string]string{SmallerType: "vm-memory-8"}, finder)
	if err != nil {
		t.Fatal(err)
	}
	want(t, e, "0", "0", "0")
	if !strings.Contains(e.Formula, "vm-memory-8 costs more than the current type, so no savings.") {
		t.Errorf("formula %q", e.Formula)
	}
	e, err = Calculate(in, map[string]string{SmallerType: "vm-x"}, finder)
	if err != nil {
		t.Fatal(err)
	}
	want(t, e, "90", "150", "150")
	if !strings.Contains(e.Formula, "No price for vm-x. The estimate uses the smaller size.") || e.PriceSource != PriceObserved || find(e, SmallerSize).ID == "" {
		t.Errorf("got %s %q", e.PriceSource, e.Formula)
	}
	// A reset gives the price detail of the bill again.
	back := run(t, InputOf(RuleOversized, e), nil)
	if back.PriceDetail != "The cost of r in the bill" {
		t.Errorf("detail %q", back.PriceDetail)
	}
}

func TestNoPriceDataGivesNoEstimate(t *testing.T) {
	in := input(RuleIdleCompute, "200")
	in.PriceSource = PriceNone
	e := run(t, in, nil)
	if e.Estimated() || e.Formula != NotEstimatedText || e.Low != nil || e.High != nil {
		t.Fatalf("got %+v", e)
	}
}

func TestRangesStayInOrderAndBelowTheBaseline(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b := domain.DecimalOf(rapid.Int64Range(0, 100000).Draw(t, "b"))
		rule := rapid.SampledFrom([]string{RuleIdleCompute, RuleOversized, RuleUnattachedStorage, RuleLogRetention, RuleGPUUtilization, RuleInferenceUnitCost,
			RuleK8sRequests}).Draw(t, "rule")
		in := Input{RuleID: rule, Baseline: domain.Money{Amount: b, Currency: "USD"}, PriceSource: PriceObserved, Observed: []Assumption{
			obs(ObservedDailyLogs, rapid.StringMatching(`[0-9]{1,6}`).Draw(t, "i")),
			obs(ObservedStoredSize, rapid.StringMatching(`[1-9][0-9]{0,6}`).Draw(t, "s")),
			obs(ObservedIdleShare, rapid.StringMatching(`[0-9]{1,2}`).Draw(t, "h")),
			obs(ObservedUnitCostNow, rapid.StringMatching(`[0-9]{1,3}`).Draw(t, "u1")),
			obs(ObservedUnitCostThen, rapid.StringMatching(`[0-9]{1,3}`).Draw(t, "u0")),
			obs(ObservedVolume, rapid.StringMatching(`[0-9]{1,6}`).Draw(t, "v")),
			obs(ObservedCPUCost, rapid.StringMatching(`[0-9]{1,5}`).Draw(t, "bc")),
			obs(ObservedMemoryCost, rapid.StringMatching(`[0-9]{1,5}`).Draw(t, "bm")),
			obs(ObservedCPUShare, rapid.StringMatching(`[0-9]{1,2}`).Draw(t, "pc")),
			obs(ObservedMemoryShare, rapid.StringMatching(`[0-9]{1,2}`).Draw(t, "mm")),
		}}
		overrides := map[string]string{}
		for _, a := range Assumptions(rule) {
			if a.Unit != UnitText {
				lo, _ := a.Min.Int64()
				hi, _ := a.Max.Int64()
				overrides[a.ID] = domain.DecimalOf(rapid.Int64Range(lo, hi).Draw(t, a.ID)).String()
			}
		}
		e, err := Calculate(in, overrides, nil)
		if err != nil {
			t.Fatal(err)
		}
		if e.Low.Sign() < 0 || e.Low.CmpTo(*e.Expected) > 0 || e.Expected.CmpTo(*e.High) > 0 || e.High.CmpTo(b) > 0 {
			t.Fatalf("got %s %s %s with baseline %s", e.Low, e.Expected, e.High, b)
		}
	})
}

// The example of section 5.5: Bc = 200.00, Bm = 100.00, Pc = 25 %, Mm = 50 %, and m = 30 %.
func TestKubernetesRequestsFormula(t *testing.T) {
	in := Input{RuleID: RuleK8sRequests, Baseline: usd("300"), PriceSource: PriceAllocated, PriceDetail: "Allocated cost of checkout",
		Observed: []Assumption{obs(ObservedCPUCost, "200"), obs(ObservedMemoryCost, "100"), obs(ObservedCPUShare, "25"), obs(ObservedMemoryShare, "50")}}
	e := run(t, in, nil)
	want(t, e, "85", "170", "200")
	if e.PriceSource != PriceAllocated || !strings.Contains(e.Formula, "rc = min(1, 0.25 × (1 + 0.30)) = 0.325") ||
		!strings.Contains(e.Formula, "avoidable_expected = 200.00 × (1 − 0.325) + 100.00 × (1 − 0.65) = 170.00 USD") {
		t.Fatalf("got %s\n%s", e.PriceSource, e.Formula)
	}
	// The stored estimate gives the same input, so an override keeps the price source.
	again := run(t, InputOf(RuleK8sRequests, e), map[string]string{Headroom: "0"})
	want(t, again, "100", "200", "200")
	if again.PriceSource != PriceAllocated {
		t.Fatalf("got %s", again.PriceSource)
	}
	// A memory condition that does not pass gives no memory share, so the memory part is 0. The share is at most 1.
	in.Observed = []Assumption{obs(ObservedCPUCost, "200"), obs(ObservedMemoryCost, "100"), obs(ObservedCPUShare, "90")}
	want(t, run(t, in, nil), "0", "0", "20")
}

// The new requests use the headroom of the estimate, round up to a whole percent, and are at most 100 %.
func TestNewRequests(t *testing.T) {
	in := Input{RuleID: RuleK8sRequests, Baseline: usd("300"), PriceSource: PriceAllocated,
		Observed: []Assumption{obs(ObservedCPUCost, "200"), obs(ObservedMemoryCost, "100"), obs(ObservedCPUShare, "25"), obs(ObservedMemoryShare, "40")}}
	for headroom, w := range map[string][2]string{"": {"33 %", "52 %"}, "40": {"35 %", "56 %"}, "0": {"25 %", "40 %"}, "100": {"50 %", "80 %"}} {
		overrides := map[string]string{}
		if headroom != "" {
			overrides[Headroom] = headroom
		}
		if cpu, memory := NewRequests(run(t, in, overrides)); cpu != w[0] || memory != w[1] {
			t.Errorf("headroom %q: got %s and %s, want %s and %s", headroom, cpu, memory, w[0], w[1])
		}
	}
	in.Observed = []Assumption{obs(ObservedCPUCost, "200"), obs(ObservedMemoryCost, "100"), obs(ObservedCPUShare, "90")}
	if cpu, memory := NewRequests(run(t, in, nil)); cpu != "100 %" || memory != "" {
		t.Fatalf("got %q and %q", cpu, memory)
	}
}

func TestMatchPrice(t *testing.T) {
	q := PriceQuery{Provider: "AWS", SKUOrType: "vm-2", Region: "eu-west-1", Unit: " Hours ", Currency: "USD"}
	all := Price{ID: "all", Provider: "AWS", SKUOrType: "vm-2", Unit: "hours", Amount: usd("0.10")}
	region := Price{ID: "region", Provider: "AWS", SKUOrType: "vm-2", Region: "eu-west-1", Unit: "HOURS", Amount: usd("0.12")}
	other := Price{ID: "other", Provider: "AWS", SKUOrType: "vm-2", Region: "us-east-1", Unit: "hours", Amount: usd("0.09")}
	eur := Price{ID: "eur", Provider: "AWS", SKUOrType: "vm-2", Unit: "hours", Amount: domain.MustMoney("0.11", "EUR")}
	for name, c := range map[string]struct {
		prices []Price
		id     string
		note   string
	}{
		"region wins":       {[]Price{all, region, other}, "region", ""},
		"no region applies": {[]Price{other, all}, "all", ""},
		"other region only": {[]Price{other}, "", "Your price for vm-2 is for the region us-east-1. This resource is not in that region."},
		"case of the type":  {[]Price{{ID: "x", Provider: "AWS", SKUOrType: "VM-2", Unit: "hours", Amount: usd("1")}}, "", ""},
		"other provider": {[]Price{{ID: "x", Provider: "Azure", SKUOrType: "vm-2", Unit: "hours", Amount: usd("1")}}, "",
			"Your price for vm-2 is for the provider Azure. This resource is from AWS."},
		"other unit": {[]Price{{ID: "x", Provider: "AWS", SKUOrType: "vm-2", Unit: "GB", Amount: usd("1")}}, "",
			"Your price for vm-2 has the unit GB. This resource has the unit Hours."},
		"currency never mixes": {[]Price{eur}, "", "Your price for vm-2 is in EUR. This cost is in USD."},
		"currency of the cost": {[]Price{eur, all}, "all", ""},
	} {
		p, ok, note := MatchPrice(c.prices, q)
		if (c.id == "") == ok || (ok && p.ID != c.id) || note != c.note {
			t.Errorf("%s: got %q %v %q", name, p.ID, ok, note)
		}
	}
	if !SameKey(all, Price{Provider: "AWS", SKUOrType: "vm-2", Unit: " Hours", Amount: usd("9")}) || SameKey(all, region) {
		t.Error("SameKey")
	}
	if ValidatePrice(Price{Provider: "AWS", SKUOrType: "x", Unit: "h", Amount: usd("0")}) == nil {
		t.Error("an amount of 0 is not valid")
	}
}

func estimated(low, expected, high string) *Estimate {
	l, e, h := dec(low), dec(expected), dec(high)
	return &Estimate{Low: &l, Expected: &e, High: &h}
}

func TestTotalsCountEachResourceOneTime(t *testing.T) {
	got := Totals([]Item{
		{RuleID: RuleOversized, Resource: "i-1", Currency: "USD", Estimate: estimated("90", "150", "150")},
		{RuleID: RuleIdleCompute, Resource: "i-1", Currency: "USD", Estimate: estimated("100", "200", "200")},
		{RuleID: RuleGPUUtilization, Resource: "g-1", Currency: "USD", Estimate: estimated("10", "20", "30")},
		{RuleID: RuleUnattachedStorage, Resource: "v-1", Currency: "EUR", Estimate: estimated("1", "2", "2")},
		{RuleID: RuleIdleCompute, Resource: "v-2", Currency: "EUR", Estimate: &Estimate{}},
		{RuleID: RuleIdleCompute, Resource: "v-3", Currency: "EUR"},
	})
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	eur, us := got[0], got[1]
	if us.Currency != "USD" || us.Low.CmpTo(dec("110")) != 0 || us.High.CmpTo(dec("230")) != 0 || us.Counted != 2 || us.NotEstimated != 0 {
		t.Errorf("USD %+v", us)
	}
	if eur.Low.CmpTo(dec("1")) != 0 || eur.High.CmpTo(dec("2")) != 0 || eur.Counted != 1 || eur.NotEstimated != 2 {
		t.Errorf("EUR %+v", eur)
	}
	// A tie goes to the rule ID that sorts first.
	tie := Totals([]Item{
		{RuleID: RuleOversized, Resource: "i-1", Currency: "USD", Estimate: estimated("1", "5", "9")},
		{RuleID: RuleIdleCompute, Resource: "i-1", Currency: "USD", Estimate: estimated("2", "5", "5")},
	})
	if tie[0].Low.CmpTo(dec("2")) != 0 {
		t.Errorf("tie %+v", tie)
	}
}

// Node findings and workload findings in one currency can count the same money two times, so the total says so.
func TestTotalsSayWhenNodeAndWorkloadSavingsOverlap(t *testing.T) {
	got := Totals([]Item{
		{RuleID: RuleOversized, Resource: "i-1", Currency: "USD", Estimate: estimated("1", "2", "3")},
		{RuleID: RuleK8sRequests, Resource: "w-1", Currency: "USD", Estimate: estimated("1", "2", "3")},
		{RuleID: RuleIdleCompute, Resource: "i-2", Currency: "EUR", Estimate: estimated("1", "2", "3")},
		{RuleID: RuleK8sRequests, Resource: "w-2", Currency: "EUR"},
	})
	if len(got) != 2 || got[0].Overlap || !got[1].Overlap {
		t.Fatalf("got %+v", got)
	}
}

func TestMeasuredSavings(t *testing.T) {
	r := domain.MustDate("2026-10-01")
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	m := Waiting(r)
	if m.Before.From.String() != "2026-09-01" || m.Before.To.String() != "2026-09-30" ||
		m.After.From.String() != "2026-10-08" || m.After.To.String() != "2026-11-06" || m.NeedsDataTo().String() != "2026-11-06" {
		t.Fatalf("windows %+v", m)
	}
	q := func(s string) *domain.Decimal { d := dec(s); return &d }
	in := MeasureInput{ResolvedOn: r, ReferenceDate: domain.MustDate("2026-11-05"), Account: "prod-main",
		Before: Window{Cost: dec("300"), Quantity: q("720"), Unit: "Hours"}, After: Window{Cost: dec("0")}}
	if got := Measure(in, at); got.Status != MeasuredWaiting || got.Value != nil {
		t.Fatalf("got %+v", got)
	}
	in.ReferenceDate = domain.MustDate("2026-11-06")
	got := Measure(in, at)
	if got.Status != MeasuredDone || got.Value.CmpTo(dec("304.4")) != 0 || got.Confidence != domain.ConfidenceHigh || got.ValuePerUnit != nil {
		t.Fatalf("got %+v", got)
	}
	in.After = Window{Cost: dec("150"), Quantity: q("800"), Unit: "Hours"}
	in.Caveats = []string{"Another finding of i-1 was resolved on Oct 2, 2026."}
	got = Measure(in, at)
	// rate before 300/720, rate after 150/800; (0.41666 − 0.1875) × 800 ÷ 30 × 30.44 = 186.02
	if got.ValuePerUnit == nil || got.ValuePerUnit.Round(2).String() != "186.02" || got.Unit != "Hours" {
		t.Fatalf("per unit %+v", got.ValuePerUnit)
	}
	if len(got.Caveats) != 2 || got.Caveats[1] != "Usage grew 11 % in the same period." || got.Confidence != domain.ConfidenceLow {
		t.Fatalf("caveats %+v %s", got.Caveats, got.Confidence)
	}
	in.After.MissingDays = 3
	got = Measure(in, at)
	if got.Status != MeasuredNotMeasurable || got.Reason != "prod-main has no data on 3 days of the after window." || got.Value != nil {
		t.Fatalf("got %+v", got)
	}
}

// Decimal baselines, fractional and out-of-range overrides, and a smaller type keep the order and round-trip through InputOf.
func TestRangesWithDecimalsAndOutOfRangeOverrides(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b := dec(rapid.StringMatching(`[0-9]{1,7}\.[0-9]{1,12}`).Draw(t, "b"))
		rule := rapid.SampledFrom([]string{RuleIdleCompute, RuleOversized, RuleUnattachedStorage, RuleLogRetention, RuleGPUUtilization, RuleInferenceUnitCost,
			RuleK8sRequests}).Draw(t, "rule")
		in := Input{RuleID: rule, Baseline: domain.Money{Amount: b, Currency: "JPY"}, PriceSource: PriceObserved, PriceDetail: "bill", Observed: []Assumption{
			obs(ObservedDailyLogs, rapid.StringMatching(`[0-9]{1,6}\.[0-9]{0,5}1`).Draw(t, "i")),
			obs(ObservedStoredSize, rapid.StringMatching(`[1-9][0-9]{0,6}\.[0-9]{1,4}`).Draw(t, "s")),
			obs(ObservedIdleShare, rapid.StringMatching(`[0-9]{1,2}\.[0-9]{1,10}`).Draw(t, "h")),
			obs(ObservedUnitCostNow, rapid.StringMatching(`[0-9]{1,3}\.[0-9]{1,10}`).Draw(t, "u1")),
			obs(ObservedUnitCostThen, rapid.StringMatching(`[0-9]{1,3}\.[0-9]{1,10}`).Draw(t, "u0")),
			obs(ObservedVolume, rapid.StringMatching(`[0-9]{1,6}\.[0-9]{1,3}`).Draw(t, "v")),
			obs(ObservedCurrentRate, rapid.StringMatching(`0\.[0-9]{1,6}1`).Draw(t, "rate")),
			obs(ObservedCPUCost, rapid.StringMatching(`[0-9]{1,5}\.[0-9]{1,10}`).Draw(t, "bc")),
			obs(ObservedMemoryCost, rapid.StringMatching(`[0-9]{1,5}\.[0-9]{1,10}`).Draw(t, "bm")),
			obs(ObservedCPUShare, rapid.StringMatching(`[0-9]{1,2}\.[0-9]{1,10}`).Draw(t, "pc")),
			obs(ObservedMemoryShare, rapid.StringMatching(`[0-9]{1,2}\.[0-9]{1,10}`).Draw(t, "mm")),
		}}
		overrides := map[string]string{}
		for _, a := range Assumptions(rule) {
			if a.Unit == UnitText {
				if rapid.Bool().Draw(t, "type") {
					overrides[a.ID] = "vm-small"
				}
				continue
			}
			overrides[a.ID] = rapid.StringMatching(`-?[0-9]{1,5}(\.[0-9]{1,3})?`).Draw(t, a.ID)
		}
		r := dec(rapid.StringMatching(`[0-9]\.[0-9]{1,5}`).Draw(t, "price"))
		find := func(string) (TypePrice, error) {
			return TypePrice{Source: PriceUser, Rate: r, Detail: "user", Note: "No price for vm-small."}, nil
		}
		e, err := Calculate(in, overrides, find)
		if err != nil {
			t.Fatal(err)
		}
		if e.Low.Sign() < 0 || e.Low.CmpTo(*e.Expected) > 0 || e.Expected.CmpTo(*e.High) > 0 || e.High.CmpTo(b.Round(10)) > 0 {
			t.Fatalf("order: %s %s %s B=%s\n%s", e.Low, e.Expected, e.High, b, e.Formula)
		}
		for _, d := range []*domain.Decimal{e.Low, e.Expected, e.High} {
			if d.Round(10).CmpTo(*d) != 0 {
				t.Fatalf("not rounded to 10 places: %s", d)
			}
		}
		// A stored estimate gives the same estimate again (no run).
		again, err := Calculate(InputOf(rule, e), overrides, find)
		if err != nil {
			t.Fatal(err)
		}
		if again.Expected.CmpTo(*e.Expected) != 0 || again.Formula != e.Formula || again.PriceDetail != e.PriceDetail || len(again.Assumptions) != len(e.Assumptions) {
			t.Fatalf("round trip:\n%+v\n%+v", e, again)
		}
		if strings.Contains(e.Formula, "E+") || strings.Contains(e.Formula, "E-") {
			t.Fatalf("exponent in formula: %s", e.Formula)
		}
	})
}

// Two findings of one resource in different currencies are two resources.
func TestTotalsKeepCurrenciesApart(t *testing.T) {
	got := Totals([]Item{
		{RuleID: RuleOversized, Resource: "i-1", Currency: "USD", Estimate: estimated("1", "5", "9")},
		{RuleID: RuleIdleCompute, Resource: "i-1", Currency: "EUR", Estimate: estimated("2", "6", "6")},
	})
	if len(got) != 2 || got[0].Counted != 1 || got[1].Counted != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{"50": "50", "18.0000000000": "18", "0.2300": "0.23", "1500": "1500", "0": "0", "-2.50": "-2.5"} {
		if got := Plain(dec(in)); got != want {
			t.Errorf("Plain(%s) = %s, want %s", in, got, want)
		}
	}
}

// Values of any size keep plain digits, with no exponent and no NaN.
func TestPlainAndValueTextOfHugeValues(t *testing.T) {
	for _, f := range []float64{1e3, 1e20, 1e99, 1e100, 1e101, 1e150, 1e300, -1e200, 5e-324} {
		d := domain.MustDecimal(strconv.FormatFloat(f, 'f', -1, 64))
		for _, x := range []string{Plain(d), ValueText(Assumption{Value: d.String(), Unit: UnitNumber}), ValueText(Assumption{Value: d.String(), Unit: UnitPercent})} {
			if strings.ContainsAny(x, "EN") || strings.Contains(x, "Inf") {
				t.Errorf("%g gives %q", f, x)
			}
		}
	}
	if got := Plain(domain.DecimalOf(1000).Mul(domain.DecimalOf(1000))); got != "1000000" {
		t.Errorf("got %s", got)
	}
}

// A total has the decimals of its currency, and a price for each unit has two more.
func TestMoneyValueText(t *testing.T) {
	for _, c := range []struct {
		unit Unit
		cur  domain.Currency
		want string
	}{{UnitAmount, "USD", "1,116.89 USD"}, {UnitAmount, "JPY", "1,117 JPY"}, {UnitMoney, "USD", "1,116.8896 USD"}} {
		if got := ValueText(Assumption{Value: "1116.889612", Unit: c.unit, Currency: c.cur}); got != c.want {
			t.Errorf("%s in %s: got %q, want %q", c.unit, c.cur, got, c.want)
		}
	}
}

// A percent reads the same as in the UI, whatever its source.
func TestPercentValueText(t *testing.T) {
	for value, want := range map[string]string{"18": "18 %", "18.0000000000": "18 %", "17.5": "17.5 %", "33.33333333": "33.3333 %"} {
		for _, src := range []Source{SourceObserved, SourceDefault, SourceUserSetting} {
			if got := ValueText(Assumption{Value: value, Unit: UnitPercent, Source: src}); got != want {
				t.Errorf("%s from %s: got %q, want %q", value, src, got, want)
			}
		}
	}
}
