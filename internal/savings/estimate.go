// Package savings calculates the savings estimates of optimization findings,
// matches user prices, adds the potential savings totals, and measures the
// savings after a resolve (section 5.5). A language model never makes or
// changes an estimate.
package savings

import (
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// PriceSource is where the price of an estimate comes from, in the order of use.
type PriceSource string

const (
	PriceObserved PriceSource = "observed_unit_rate"
	PriceUser     PriceSource = "user_price"
	PriceList     PriceSource = "list_cost"
	// PriceAllocated is the allocated cost of a Kubernetes workload, the baseline of optimize.k8s_requests.
	PriceAllocated PriceSource = "allocated_cost"
	PriceNone      PriceSource = "none"
)

func (PriceSource) Values() []PriceSource {
	return []PriceSource{PriceObserved, PriceUser, PriceList, PriceAllocated, PriceNone}
}
func (p PriceSource) Valid() bool { return slices.Contains(p.Values(), p) }

// Unit tells how to read the value of an assumption. Observed inputs also use
// bytes and number, because a stored size or a unit cost is not a percent.
type Unit string

const (
	UnitPercent Unit = "percent"
	UnitDays    Unit = "days"
	UnitText    Unit = "text"
	UnitBytes   Unit = "bytes"
	UnitNumber  Unit = "number"
	// UnitMoney is an amount in the currency of the assumption, for example a price for each unit.
	UnitMoney Unit = "money"
	// UnitAmount is a total in the currency of the assumption, for example a cost each month. It shows with the minor units of the currency.
	UnitAmount Unit = "amount"
)

func (Unit) Values() []Unit {
	return []Unit{UnitPercent, UnitDays, UnitText, UnitBytes, UnitNumber, UnitMoney, UnitAmount}
}
func (u Unit) Valid() bool { return slices.Contains(u.Values(), u) }

// Source is where the value of an assumption comes from.
type Source string

const (
	SourceObserved    Source = "observed"
	SourceUserSetting Source = "user_setting"
	SourceDefault     Source = "default"
)

func (Source) Values() []Source { return []Source{SourceObserved, SourceUserSetting, SourceDefault} }
func (s Source) Valid() bool    { return slices.Contains(s.Values(), s) }

// Status tells if an estimate is a potential saving or a measured one.
type Status string

const (
	StatusPotential Status = "potential"
	StatusMeasured  Status = "measured"
)

func (Status) Values() []Status { return []Status{StatusPotential, StatusMeasured} }
func (s Status) Valid() bool    { return slices.Contains(s.Values(), s) }

// Assumption is one input of a formula. The user can change an assumption
// with a range or the unit text. An observed value has no range and no default.
type Assumption struct {
	ID    string `json:"id" doc:"The stable ID of the assumption, for example \"keep_logs_days\"."`
	Text  string `json:"text" doc:"The name of the assumption, for example \"Keep logs for\"."`
	Value string `json:"value" doc:"The value: a decimal for percent, days, bytes, number, and money, else free text."`
	Unit  Unit   `json:"unit"`
	// Currency is the currency of a value with the unit money.
	Currency domain.Currency `json:"currency,omitempty" doc:"The currency of a value with the unit money or amount, for example a price for each unit."`
	Min      *domain.Decimal `json:"min,omitempty" doc:"The lowest allowed value. Absent for observed values and text."`
	Max      *domain.Decimal `json:"max,omitempty" doc:"The highest allowed value. Absent for observed values and text."`
	Default  string          `json:"default" doc:"The default value. Empty for an observed value."`
	Source   Source          `json:"source"`
}

// Estimate is the savings estimate of one finding. Low, Expected, and High
// are monthly amounts in the currency of the baseline. They are nil when the
// price source is none.
type Estimate struct {
	Baseline    domain.Money
	Low         *domain.Decimal
	Expected    *domain.Decimal
	High        *domain.Decimal
	Formula     string
	Assumptions []Assumption
	PriceSource PriceSource
	PriceDetail string
	Status      Status
}

// Estimated reports whether the estimate has a range.
func (e Estimate) Estimated() bool { return e.Expected != nil }

// NotEstimatedText is the text of a finding with no price data (section 5.5, limit 2).
const NotEstimatedText = "Savings not estimated: no price data"

// Input is what a rule observed for one finding. Calculate makes the estimate
// from it, with the defaults or the overrides of the user.
type Input struct {
	RuleID   string
	Baseline domain.Money
	// Observed are the observed inputs of the formula, with the source observed.
	Observed    []Assumption
	PriceSource PriceSource
	PriceDetail string
}

// InputOf returns the input of a stored estimate, so that an override can
// calculate it again without an analysis run.
func InputOf(ruleID string, e Estimate) Input {
	in := Input{RuleID: ruleID, Baseline: e.Baseline, PriceSource: PriceObserved, PriceDetail: e.PriceDetail}
	if e.PriceSource == PriceAllocated {
		in.PriceSource = PriceAllocated
	}
	for _, a := range e.Assumptions {
		if a.Source == SourceObserved {
			in.Observed = append(in.Observed, a)
		}
	}
	if !e.Estimated() {
		in.PriceSource = PriceNone
	}
	if base, ok := observed(in.Observed, BasePriceID); ok {
		in.PriceDetail = base.Value
		in.Observed = slices.DeleteFunc(in.Observed, func(a Assumption) bool { return a.ID == BasePriceID })
	}
	return in
}

// BasePriceID keeps the price detail of the rule in the stored assumptions, so
// that a reset of "Smaller type" gives the detail of the bill again.
const BasePriceID = "base_price"

// TypePrice is the price for each unit of a smaller type, for the
// assumption "Smaller type" of optimize.oversized.
type TypePrice struct {
	Source PriceSource
	// Rate is the price for each consumed unit. It is zero when Note says why no price applies.
	Rate   domain.Decimal
	Detail string
	// Note says why the estimate uses the smaller size, for example "No price for vm-standard-2.".
	Note string
}

// PriceFinder returns the price of a smaller type for optimize.oversized.
type PriceFinder func(typeName string) (TypePrice, error)

// Calculate makes the estimate of the rule from the input and the overrides
// of the user, by assumption ID. It ignores an override whose assumption the
// rule does not have. A value outside the range uses the nearest limit, and
// the formula says so. find is only called for a smaller type, and can be nil.
func Calculate(in Input, overrides map[string]string, find PriceFinder) (Estimate, error) {
	f, ok := formulas[in.RuleID]
	if !ok {
		return Estimate{}, fmt.Errorf("rule %s has no savings formula", in.RuleID)
	}
	c := calc{in: in, b: in.Baseline.Amount}
	for _, def := range f.assumptions {
		c.assume(def, overrides)
	}
	for _, a := range in.Observed {
		if _, err := domain.ParseDecimal(a.Value); err != nil && a.Unit != UnitText {
			return Estimate{}, fmt.Errorf("observed value %s of rule %s: %w", a.ID, in.RuleID, err)
		}
	}
	e := Estimate{Baseline: in.Baseline, PriceSource: in.PriceSource, PriceDetail: in.PriceDetail, Status: StatusPotential}
	if in.PriceSource == PriceNone {
		e.Formula = NotEstimatedText
		e.Assumptions = c.list()
		return e, nil
	}
	low, expected, high, err := f.calc(&c, find)
	if err != nil {
		return Estimate{}, err
	}
	// The amounts keep the 10 decimal places of DECIMAL(38, 10), so that the stored estimate is the calculated one.
	high = clamp(high, zero, c.b).Round(storedScale)
	expected = clamp(expected, zero, high).Round(storedScale)
	low = clamp(low, zero, expected).Round(storedScale)
	e.Low, e.Expected, e.High = &low, &expected, &high
	e.PriceSource, e.PriceDetail = c.priceSource(), c.priceDetail()
	lines := append([]string{fmt.Sprintf("baseline_cost = %s a month (observed, scaled to 30.44 days)", c.money(c.b))}, c.lines...)
	lines = append(lines, c.notes...)
	e.Formula = strings.Join(lines, "\n")
	e.Assumptions = c.list()
	return e, nil
}

func clamp(v, lo, hi domain.Decimal) domain.Decimal {
	if v.CmpTo(lo) < 0 {
		return lo
	}
	if v.CmpTo(hi) > 0 {
		return hi
	}
	return v
}

// storedScale is the number of decimal places of the money columns.
const storedScale = 10

var (
	zero    = domain.DecimalOf(0)
	one     = domain.DecimalOf(1)
	hundred = domain.DecimalOf(100)
)

// calc holds the values of one calculation.
type calc struct {
	in      Input
	b       domain.Decimal
	assumed []Assumption
	values  map[string]domain.Decimal
	texts   map[string]string
	lines   []string
	notes   []string
	// price and detail replace the price source of the input, for a smaller type with a price.
	price  PriceSource
	detail string
	// unused is the ID of an assumption that the formula did not use, for example the smaller size when a smaller type has a price.
	unused string
}

// assume adds an assumption that the user can change, with the override of the user if it has one.
func (c *calc) assume(def Assumption, overrides map[string]string) {
	if c.values == nil {
		c.values, c.texts = map[string]domain.Decimal{}, map[string]string{}
	}
	a := def
	a.Value, a.Source = def.Default, SourceDefault
	if v, ok := overrides[def.ID]; ok {
		a.Value, a.Source = v, SourceUserSetting
	}
	c.assumed = append(c.assumed, a)
	if a.Unit == UnitText {
		c.texts[a.ID] = a.Value
		return
	}
	v, err := domain.ParseDecimal(a.Value)
	if err != nil {
		c.notes = append(c.notes, fmt.Sprintf("Your value %q is not a number. The estimate uses %s.", a.Value, def.Default))
		v = domain.MustDecimal(def.Default)
	}
	switch {
	case def.Min != nil && v.CmpTo(*def.Min) < 0:
		c.notes = append(c.notes, fmt.Sprintf("Your value %s is below the limit %s. The estimate uses %s.", v, def.Min, def.Min))
		v = *def.Min
	case def.Max != nil && v.CmpTo(*def.Max) > 0:
		c.notes = append(c.notes, fmt.Sprintf("Your value %s is above the limit %s. The estimate uses %s.", v, def.Max, def.Max))
		v = *def.Max
	}
	c.values[a.ID] = v
}

// value returns an assumption or an observed value.
func (c *calc) value(id string) (domain.Decimal, bool) {
	if v, ok := c.values[id]; ok {
		return v, true
	}
	if a, ok := observed(c.in.Observed, id); ok {
		v, err := domain.ParseDecimal(a.Value)
		return v, err == nil
	}
	return domain.Decimal{}, false
}

func (c *calc) text(id string) string {
	if t, ok := c.texts[id]; ok {
		return t
	}
	if a, ok := observed(c.in.Observed, id); ok {
		return a.Value
	}
	return ""
}

func observed(list []Assumption, id string) (Assumption, bool) {
	i := slices.IndexFunc(list, func(a Assumption) bool { return a.ID == id })
	if i < 0 {
		return Assumption{}, false
	}
	return list[i], true
}

// list returns the assumptions that the user can change, then the observed
// values, and last the price detail of the rule.
func (c *calc) list() []Assumption {
	out := slices.DeleteFunc(slices.Clone(c.assumed), func(a Assumption) bool { return a.ID == c.unused })
	out = append(out, c.in.Observed...)
	// The price detail of the rule stays also when it is empty, so that a reset of "Smaller type" gives it back.
	return append(out, Assumption{ID: BasePriceID, Text: "Price in the bill", Value: c.in.PriceDetail, Unit: UnitText, Source: SourceObserved})
}

func (c *calc) priceSource() PriceSource {
	if c.price != "" {
		return c.price
	}
	return c.in.PriceSource
}

func (c *calc) priceDetail() string {
	if c.price != "" {
		return c.detail
	}
	return c.in.PriceDetail
}

// money shows an amount in the currency of the baseline, for example "300.00 USD".
func (c *calc) money(v domain.Decimal) string {
	return moneyText(domain.Money{Amount: v, Currency: c.in.Baseline.Currency})
}

func (c *calc) amount(v domain.Decimal) string {
	return domain.Grouped(v.Round(c.in.Baseline.Currency.MinorUnits()).String(), "-")
}

func (c *calc) line(format string, args ...any) {
	c.lines = append(c.lines, fmt.Sprintf(format, args...))
}

func moneyText(m domain.Money) string {
	return domain.Grouped(m.Rounded().String(), "-") + " " + string(m.Currency)
}

// ratioText shows a fraction with at least 2 and at most 4 decimal places, for example "0.50".
func ratioText(v domain.Decimal) string {
	s := v.Round(4).String()
	whole, frac, _ := strings.Cut(s, ".")
	frac = strings.TrimRight(frac, "0")
	for len(frac) < 2 {
		frac += "0"
	}
	return whole + "." + frac
}

// fraction changes a percent into a fraction: 50 gives 0.5.
func fraction(percent domain.Decimal) domain.Decimal { return percent.Quo(hundred) }
