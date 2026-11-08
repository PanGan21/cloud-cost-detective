package savings

import (
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// IDs of the rules with a savings formula (section 5.4.3).
const (
	RuleIdleCompute       = "optimize.idle_compute"
	RuleOversized         = "optimize.oversized"
	RuleUnattachedStorage = "optimize.unattached_storage"
	RuleLogRetention      = "optimize.log_retention"
	RuleGPUUtilization    = "optimize.gpu_utilization"
	RuleInferenceUnitCost = "optimize.inference_unit_cost"
	RuleK8sRequests       = "optimize.k8s_requests"
)

// IDs of the assumptions that the user can change.
const (
	ShareThatStops  = "share_that_stops"
	SmallerSize     = "smaller_size"
	SmallerType     = "smaller_type"
	SnapshotCost    = "snapshot_cost"
	KeepLogsDays    = "keep_logs_days"
	IdleHoursToStop = "idle_hours_that_stop"
	Headroom        = "headroom"
)

// IDs of the observed inputs that the formulas read.
const (
	ObservedCurrentRate  = "current_rate"
	ObservedConsumedUnit = "consumed_unit"
	ObservedStoredSize   = "stored_size"
	ObservedDailyLogs    = "daily_log_volume"
	ObservedIdleShare    = "idle_share"
	ObservedUnitCostNow  = "unit_cost_now"
	ObservedUnitCostThen = "unit_cost_before"
	ObservedVolume       = "monthly_volume"
	ObservedInstanceType = "instance_type"
	// The monthly allocated cost of the SKUs cpu and memory, and the observed shares of the requests. A share is
	// absent when its condition does not pass, so its part of the savings is 0.
	ObservedCPUCost     = "cpu_cost"
	ObservedMemoryCost  = "memory_cost"
	ObservedCPUShare    = "cpu_p95_share"
	ObservedMemoryShare = "memory_max_share"
)

// formula is the savings formula of one rule.
type formula struct {
	assumptions []Assumption
	calc        func(c *calc, find PriceFinder) (low, expected, high domain.Decimal, err error)
}

func rangeAssumption(id, text string, unit Unit, def, lo, hi string) Assumption {
	l, h := domain.MustDecimal(lo), domain.MustDecimal(hi)
	return Assumption{ID: id, Text: text, Unit: unit, Default: def, Min: &l, Max: &h}
}

// Assumptions returns the assumptions that the user can change for a rule, with their defaults and ranges.
func Assumptions(ruleID string) []Assumption { return formulas[ruleID].assumptions }

var formulas = map[string]formula{
	RuleIdleCompute: {
		assumptions: []Assumption{rangeAssumption(ShareThatStops, "Share of the cost that stops", UnitPercent, "100", "50", "100")},
		calc:        idleCompute,
	},
	RuleOversized: {
		assumptions: []Assumption{
			rangeAssumption(SmallerSize, "Smaller size", UnitPercent, "50", "25", "75"),
			{ID: SmallerType, Text: "Smaller type", Unit: UnitText, Default: ""},
		},
		calc: oversized,
	},
	RuleUnattachedStorage: {
		assumptions: []Assumption{rangeAssumption(SnapshotCost, "Snapshot cost", UnitPercent, "50", "0", "100")},
		calc:        unattachedStorage,
	},
	RuleLogRetention: {
		assumptions: []Assumption{rangeAssumption(KeepLogsDays, "Keep logs for", UnitDays, "90", "7", "3650")},
		calc:        logRetention,
	},
	RuleGPUUtilization: {
		assumptions: []Assumption{rangeAssumption(IdleHoursToStop, "Idle hours that can stop", UnitPercent, "80", "10", "100")},
		calc:        gpuUtilization,
	},
	RuleInferenceUnitCost: {calc: inferenceUnitCost},
	RuleK8sRequests: {
		assumptions: []Assumption{rangeAssumption(Headroom, "Headroom above peak use", UnitPercent, "30", "0", "100")},
		calc:        k8sRequests,
	},
}

func (c *calc) need(id string) (domain.Decimal, error) {
	v, ok := c.value(id)
	if !ok {
		return domain.Decimal{}, fmt.Errorf("the estimate of rule %s needs the value %s", c.in.RuleID, id)
	}
	return v, nil
}

// idleCompute: expected B × s, low B × 0.5, high B.
func idleCompute(c *calc, _ PriceFinder) (domain.Decimal, domain.Decimal, domain.Decimal, error) {
	s := fraction(c.values[ShareThatStops])
	expected, low := c.b.Mul(s), c.b.Mul(domain.MustDecimal("0.5"))
	c.line("avoidable_expected = %s × %s = %s", c.amount(c.b), ratioText(s), c.money(expected))
	c.line("avoidable_low = %s × 0.5 = %s   (A smaller server stays)", c.amount(c.b), c.money(low))
	c.line("avoidable_high = %s   (The full cost)", c.money(c.b))
	return low, expected, c.b, nil
}

// oversized: expected B × (1 − p), low expected × 0.6, high expected. p is the
// size t, or the price of the smaller type ÷ the current rate.
func oversized(c *calc, find PriceFinder) (domain.Decimal, domain.Decimal, domain.Decimal, error) {
	t := fraction(c.values[SmallerSize])
	p, err := c.priceRatio(t, find)
	if err != nil {
		return zero, zero, zero, err
	}
	if name := c.text(SmallerType); c.price != "" {
		switch p.CmpTo(one) {
		case 1:
			c.notes = append(c.notes, fmt.Sprintf("%s costs more than the current type, so no savings.", name))
		case 0:
			c.notes = append(c.notes, fmt.Sprintf("%s costs the same as the current type, so no savings.", name))
		}
	}
	p = clamp(p, zero, one)
	expected := c.b.Mul(one.Sub(p))
	low := expected.Mul(domain.MustDecimal("0.6"))
	c.line("avoidable_expected = %s × (1 − %s) = %s", c.amount(c.b), ratioText(p), c.money(expected))
	c.line("avoidable_low = %s × 0.6 = %s   (Prices of sizes are not always linear)", c.amount(expected), c.money(low))
	c.line("avoidable_high = %s", c.money(expected))
	return low, expected, expected, nil
}

// priceRatio returns the price of the smaller type ÷ the current rate, or t
// when the user named no type or no price exists.
func (c *calc) priceRatio(t domain.Decimal, find PriceFinder) (domain.Decimal, error) {
	name := c.text(SmallerType)
	if name == "" {
		c.line("price ratio = %s   (The same family, so the price is linear in the size)", ratioText(t))
		return t, nil
	}
	rate, hasRate := c.value(ObservedCurrentRate)
	if !hasRate || rate.Sign() <= 0 || find == nil {
		c.notes = append(c.notes, fmt.Sprintf("The bill has no usage quantity in one unit for this resource, so the tool cannot compare the price of %s. The estimate uses the smaller size.", name))
		c.line("price ratio = %s   (The smaller size)", ratioText(t))
		return t, nil
	}
	price, err := find(name)
	if err != nil {
		return zero, err
	}
	if price.Rate.Sign() <= 0 {
		c.notes = append(c.notes, price.Note+" The estimate uses the smaller size.")
		c.line("price ratio = %s   (The smaller size)", ratioText(t))
		return t, nil
	}
	c.price, c.detail, c.unused = price.Source, price.Detail, SmallerSize
	p := price.Rate.Quo(rate)
	c.line("price ratio = %s ÷ %s = %s   (The price of %s ÷ the current price)", rateText(price.Rate), rateText(rate), ratioText(p), name)
	return p, nil
}

// rateText shows a price for each unit with 4 decimal places.
func rateText(v domain.Decimal) string { return v.Round(4).String() }

// unattachedStorage: expected B, low B × (1 − n), high B.
func unattachedStorage(c *calc, _ PriceFinder) (domain.Decimal, domain.Decimal, domain.Decimal, error) {
	n := fraction(c.values[SnapshotCost])
	low := c.b.Mul(one.Sub(n))
	c.line("avoidable_expected = %s   (The full cost of the volume)", c.money(c.b))
	c.line("avoidable_low = %s × (1 − %s) = %s   (A snapshot of the data stays)", c.amount(c.b), ratioText(n), c.money(low))
	c.line("avoidable_high = %s", c.money(c.b))
	return low, c.b, c.b, nil
}

// logRetention: expected B × max(0, 1 − I × T ÷ S), low expected × 0.5,
// high B × max(0, 1 − I × 7 ÷ S).
func logRetention(c *calc, _ PriceFinder) (domain.Decimal, domain.Decimal, domain.Decimal, error) {
	i, err := c.need(ObservedDailyLogs)
	if err != nil {
		return zero, zero, zero, err
	}
	s, err := c.need(ObservedStoredSize)
	if err != nil {
		return zero, zero, zero, err
	}
	t := c.values[KeepLogsDays]
	kept := func(days domain.Decimal) domain.Decimal {
		if s.Sign() <= 0 {
			return zero
		}
		return maxDecimal(zero, one.Sub(i.Mul(days).Quo(s)))
	}
	expected := c.b.Mul(kept(t))
	low := expected.Mul(domain.MustDecimal("0.5"))
	high := c.b.Mul(kept(domain.DecimalOf(7)))
	c.line("avoidable_expected = %s × (1 − %s × %s ÷ %s) = %s", c.amount(c.b), BytesText(i), t, BytesText(s), c.money(expected))
	c.line("avoidable_low = %s × 0.5 = %s   (Some old logs are still needed)", c.amount(expected), c.money(low))
	c.line("avoidable_high = %s × (1 − %s × 7 ÷ %s) = %s   (Logs kept for 7 days)", c.amount(c.b), BytesText(i), BytesText(s), c.money(high))
	return low, expected, high, nil
}

func maxDecimal(a, b domain.Decimal) domain.Decimal {
	if a.CmpTo(b) >= 0 {
		return a
	}
	return b
}

// gpuUtilization: expected B × h × d, low expected × 0.5, high B × h.
func gpuUtilization(c *calc, _ PriceFinder) (domain.Decimal, domain.Decimal, domain.Decimal, error) {
	h, err := c.need(ObservedIdleShare)
	if err != nil {
		return zero, zero, zero, err
	}
	h = fraction(h)
	d := fraction(c.values[IdleHoursToStop])
	high := c.b.Mul(h)
	expected := high.Mul(d)
	low := expected.Mul(domain.MustDecimal("0.5"))
	c.line("avoidable_expected = %s × %s × %s = %s", c.amount(c.b), ratioText(h), ratioText(d), c.money(expected))
	c.line("avoidable_low = %s × 0.5 = %s   (Some idle hours must stay)", c.amount(expected), c.money(low))
	c.line("avoidable_high = %s × %s = %s   (All idle hours stop)", c.amount(c.b), ratioText(h), c.money(high))
	return low, expected, high, nil
}

// inferenceUnitCost: expected (u1 − u0) × V, low expected × 0.5, high expected.
func inferenceUnitCost(c *calc, _ PriceFinder) (domain.Decimal, domain.Decimal, domain.Decimal, error) {
	u1, err := c.need(ObservedUnitCostNow)
	if err != nil {
		return zero, zero, zero, err
	}
	u0, err := c.need(ObservedUnitCostThen)
	if err != nil {
		return zero, zero, zero, err
	}
	v, err := c.need(ObservedVolume)
	if err != nil {
		return zero, zero, zero, err
	}
	expected := u1.Sub(u0).Mul(v)
	low := expected.Mul(domain.MustDecimal("0.5"))
	// The volume has 1 decimal place, the same as its assumption, so that the product of the shown values is right.
	c.line("avoidable_expected = (%s − %s) × %s = %s", rateText(u1), rateText(u0), domain.Grouped(v.Round(1).String(), "-"), c.money(expected))
	c.line("avoidable_low = %s × 0.5 = %s   (Part of the rise may be needed)", c.amount(expected), c.money(low))
	c.line("avoidable_high = %s", c.money(expected))
	return low, expected, expected, nil
}

// k8sRequests: expected Bc × (1 − rc) + Bm × (1 − rm), low expected × 0.5, high Bc × (1 − Pc) + Bm × (1 − Mm).
// rc = min(1, Pc × (1 + m)) and rm = min(1, Mm × (1 + m)). A part whose condition does not pass has the shares 1, so it is 0.
func k8sRequests(c *calc, _ PriceFinder) (domain.Decimal, domain.Decimal, domain.Decimal, error) {
	bc, err := c.need(ObservedCPUCost)
	if err != nil {
		return zero, zero, zero, err
	}
	bm, err := c.need(ObservedMemoryCost)
	if err != nil {
		return zero, zero, zero, err
	}
	m := fraction(c.values[Headroom])
	share := func(id, name, symbol string) (observed, target domain.Decimal) {
		v, ok := c.value(id)
		if !ok {
			c.line("%s = 1   (The %s condition does not pass, so the %s request stays)", symbol, name, name)
			return one, one
		}
		observed = fraction(v)
		target = minDecimal(one, observed.Mul(one.Add(m)))
		c.line("%s = min(1, %s × (1 + %s)) = %s", symbol, ratioText(observed), ratioText(m), ratioText(target))
		return observed, target
	}
	pc, rc := share(ObservedCPUShare, "CPU", "rc")
	mm, rm := share(ObservedMemoryShare, "memory", "rm")
	expected := bc.Mul(one.Sub(rc)).Add(bm.Mul(one.Sub(rm)))
	low := expected.Mul(domain.MustDecimal("0.5"))
	high := bc.Mul(one.Sub(pc)).Add(bm.Mul(one.Sub(mm)))
	c.line("avoidable_expected = %s × (1 − %s) + %s × (1 − %s) = %s", c.amount(bc), ratioText(rc), c.amount(bm), ratioText(rm), c.money(expected))
	c.line("avoidable_low = %s × 0.5 = %s   (The cluster saves money only when it runs fewer nodes)", c.amount(expected), c.money(low))
	c.line("avoidable_high = %s × (1 − %s) + %s × (1 − %s) = %s   (The requests equal the peak use)",
		c.amount(bc), ratioText(pc), c.amount(bm), ratioText(mm), c.money(high))
	return low, expected, high, nil
}

func minDecimal(a, b domain.Decimal) domain.Decimal {
	if a.CmpTo(b) <= 0 {
		return a
	}
	return b
}

// BytesText shows a size in GB or TB with 1 decimal place, for example "5.2 TB" (section 10.3). A TB is 1,000 GB.
func BytesText(v domain.Decimal) string {
	gb := v.Quo(domain.DecimalOf(1_000_000_000))
	if gb.CmpTo(domain.DecimalOf(1000)) >= 0 {
		return domain.Grouped(gb.Quo(domain.DecimalOf(1000)).Round(1).String(), "-") + " TB"
	}
	return domain.Grouped(gb.Round(1).String(), "-") + " GB"
}

// NewRequests are the new requests of an estimate of optimize.k8s_requests as a share of the current requests, for
// example "33 %": min(100, the observed share × (1 + the headroom)), with the headroom of the estimate. They round up
// to a whole percent, so that the new request keeps at least the headroom. A share is "" when its condition does not pass.
func NewRequests(e Estimate) (cpu, memory string) {
	def := formulas[RuleK8sRequests].assumptions[0]
	c := calc{}
	overrides := map[string]string{}
	if a, ok := observed(e.Assumptions, Headroom); ok {
		overrides[Headroom] = a.Value
	}
	c.assume(def, overrides)
	m := c.values[Headroom]
	share := func(id string) string {
		a, ok := observed(e.Assumptions, id)
		if !ok {
			return ""
		}
		v, err := domain.ParseDecimal(a.Value)
		if err != nil {
			return ""
		}
		v = minDecimal(hundred, v.Mul(hundred.Add(m)).Quo(hundred))
		whole := v.Round(0)
		if whole.CmpTo(v) < 0 {
			whole = whole.Add(one)
		}
		return whole.String() + " %"
	}
	return share(ObservedCPUShare), share(ObservedMemoryShare)
}
