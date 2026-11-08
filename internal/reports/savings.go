package reports

import (
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Savings is the savings estimate of an optimization finding at the time of export (section 5.5).
type Savings struct {
	BaselineCost      domain.Money         `json:"baseline_cost"`
	Low               *domain.Money        `json:"low,omitempty"`
	Expected          *domain.Money        `json:"expected,omitempty"`
	High              *domain.Money        `json:"high,omitempty"`
	Formula           string               `json:"formula"`
	Assumptions       []savings.Assumption `json:"assumptions"`
	PriceSource       savings.PriceSource  `json:"price_source"`
	PriceSourceDetail string               `json:"price_source_detail,omitempty"`
	Status            savings.Status       `json:"status"`
	Measured          *Measured            `json:"measured,omitempty"`
}

// Measured is the measured savings of a resolved finding.
type Measured struct {
	Status       savings.MeasuredStatus `json:"status"`
	ResolvedOn   domain.Date            `json:"resolved_on"`
	Before       domain.Period          `json:"before"`
	After        domain.Period          `json:"after"`
	Value        *domain.Money          `json:"value,omitempty"`
	ValuePerUnit *domain.Money          `json:"value_per_unit,omitempty"`
	Unit         string                 `json:"unit,omitempty"`
	Confidence   domain.Confidence      `json:"confidence,omitempty"`
	Caveats      []string               `json:"caveats,omitempty"`
	Reason       string                 `json:"reason,omitempty"`
}

func moneyOf(d *domain.Decimal, c domain.Currency) *domain.Money {
	if d == nil {
		return nil
	}
	return &domain.Money{Amount: *d, Currency: c}
}

func savingsOf(sv *storage.Savings) *Savings {
	if sv == nil {
		return nil
	}
	e := sv.Estimate
	c := e.Baseline.Currency
	out := &Savings{
		BaselineCost: e.Baseline, Low: moneyOf(e.Low, c), Expected: moneyOf(e.Expected, c), High: moneyOf(e.High, c),
		Formula: e.Formula, Assumptions: savings.Shown(e.Assumptions), PriceSource: e.PriceSource, PriceSourceDetail: e.PriceDetail,
		Status: e.Status,
	}
	if m := sv.Measured; m != nil {
		out.Measured = &Measured{
			Status: m.Status, ResolvedOn: m.ResolvedOn, Before: m.Before, After: m.After, Value: moneyOf(m.Value, c),
			ValuePerUnit: moneyOf(m.ValuePerUnit, c), Unit: m.Unit, Confidence: m.Confidence, Caveats: slices.Clone(m.Caveats), Reason: m.Reason,
		}
	}
	return out
}

// walkSavings changes the texts of a savings estimate that can hold an identifier (section 5.7, redaction in detail).
func walkSavings(s *Savings, fn func(string) string) {
	if s == nil {
		return
	}
	s.Formula, s.PriceSourceDetail = fn(s.Formula), fn(s.PriceSourceDetail)
	for i := range s.Assumptions {
		a := &s.Assumptions[i]
		a.Text, a.Value = fn(a.Text), fn(a.Value)
	}
	if m := s.Measured; m != nil {
		m.Reason = fn(m.Reason)
		walkList(m.Caveats, fn)
	}
}

// rangeText shows a savings range with the minor units of its currency, for example "120.00–310.00 USD a month, potential" (section 10.3).
func rangeText(s *Savings) string {
	if s.Low == nil || s.High == nil {
		return savings.NotEstimatedText
	}
	return rangeOf(*s.Low, *s.High) + " a month, potential"
}

// rangeOf shows a range of money with the minor units of its currency, for example "120.00–310.00 USD".
func rangeOf(low, high domain.Money) string {
	return domain.Grouped(low.Rounded().String(), minus) + "–" + moneyText(high)
}

var priceWords = map[savings.PriceSource]string{
	savings.PriceObserved: "From your bill", savings.PriceUser: "Your price", savings.PriceList: "List price in your bill",
	savings.PriceNone: "No price data",
}

var sourceWords = map[savings.Source]string{
	savings.SourceObserved: "observed", savings.SourceUserSetting: "your setting", savings.SourceDefault: "default",
}

// savingsView is the savings section of one currency.
type savingsView struct {
	Name  string
	Total string
	Rows  []savingsRow
}

type savingsRow struct {
	Title, Range, Price string
	// RangeAmount is the amounts of the range, and RangeWords the words after them, so that only the amounts use the mono type.
	RangeAmount, RangeWords string
	Formula                 []string
	Assumptions             []string
	Measured                string
}

// savingsSection makes the savings section: one part for each currency
// with the findings that have an estimate. The second value is the note
// above the parts.
func savingsSection(s Snapshot) ([]savingsView, string) {
	var parts []savingsView
	for _, f := range s.Findings {
		if f.Savings == nil {
			continue
		}
		c := f.Savings.BaselineCost.Currency
		i := slices.IndexFunc(parts, func(p savingsView) bool { return p.Name == string(c) })
		if i < 0 {
			parts = append(parts, savingsView{Name: string(c), Total: totalText(s, c)})
			i = len(parts) - 1
		}
		parts[i].Rows = append(parts[i].Rows, savingsRowOf(f))
	}
	if len(parts) == 0 {
		return nil, "No savings estimates in this report."
	}
	note := "The estimates come from the latest analysis, not from the report period."
	if s.AnalysisRun != nil {
		note = "Estimates from the analysis on " + s.AnalysisRun.FinishedAt.Format("Jan 2, 2006") + "."
	}
	return parts, note
}

// SavingsTotal is the potential savings total of the open, active findings of the report in one currency, in the
// same form as the savings totals of the findings list (section 5.5).
type SavingsTotal struct {
	Currency        domain.Currency `json:"currency"`
	Low             domain.Money    `json:"low"`
	High            domain.Money    `json:"high"`
	FindingsCounted int             `json:"findings_counted"`
	NotEstimated    int             `json:"not_estimated"`
	Overlap         bool            `json:"overlap"`
}

// savingsTotals adds the estimates of the open, active optimization findings of the report in each currency.
// The currencies of the spend come first, in their order.
func savingsTotals(s Snapshot) []SavingsTotal {
	var items []savings.Item
	for _, f := range s.Findings {
		if f.Savings == nil || f.Status != domain.ReviewOpen || f.DetectionState != domain.DetectionActive {
			continue
		}
		e := savings.Estimate{}
		if f.Savings.Low != nil && f.Savings.Expected != nil && f.Savings.High != nil {
			e.Low, e.Expected, e.High = &f.Savings.Low.Amount, &f.Savings.Expected.Amount, &f.Savings.High.Amount
		}
		c := f.Savings.BaselineCost.Currency
		items = append(items, savings.Item{RuleID: f.RuleID, Resource: savings.ResourceKey(f.Scope), Currency: c, Estimate: &e})
	}
	out := []SavingsTotal{}
	for _, t := range savings.Totals(items) {
		out = append(out, SavingsTotal{
			Currency: t.Currency, Low: domain.Money{Amount: t.Low, Currency: t.Currency}, High: domain.Money{Amount: t.High, Currency: t.Currency},
			FindingsCounted: t.Counted, NotEstimated: t.NotEstimated, Overlap: t.Overlap,
		})
	}
	order := currencies(s.Spend)
	rank := func(c domain.Currency) int {
		if i := slices.Index(order, c); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(out, func(a, b SavingsTotal) int { return rank(a.Currency) - rank(b.Currency) })
	return out
}

// totalText is the potential savings total of the findings of the report in one currency (section 5.5).
func totalText(s Snapshot, c domain.Currency) string {
	text := "No open findings with an estimate in " + string(c) + "."
	i := slices.IndexFunc(s.SavingsTotals, func(t SavingsTotal) bool { return t.Currency == c })
	if i < 0 {
		return text
	}
	t := s.SavingsTotals[i]
	if t.FindingsCounted > 0 {
		text = "Potential savings: " + rangeOf(t.Low, t.High) + " a month. The total counts only the open findings."
	}
	switch t.NotEstimated {
	case 0:
	case 1:
		text += " 1 finding is not estimated."
	default:
		text += " " + plural(t.NotEstimated, "finding") + " are not estimated."
	}
	if t.Overlap {
		text += " " + savings.OverlapText
	}
	return text
}

func savingsRowOf(f Finding) savingsRow {
	sv := f.Savings
	r := savingsRow{Title: f.Title, Range: rangeText(sv), Price: priceWords[sv.PriceSource], Formula: strings.Split(sv.Formula, "\n")}
	r.RangeWords = r.Range
	if sv.Low != nil && sv.High != nil {
		r.RangeAmount, r.RangeWords = rangeOf(*sv.Low, *sv.High), "a month, potential"
	}
	switch {
	// The detail of the allocated cost starts with "Allocated cost of", so it goes alone.
	case sv.PriceSource == savings.PriceAllocated:
		r.Price = sv.PriceSourceDetail
	case sv.PriceSourceDetail != "":
		r.Price += ": " + sv.PriceSourceDetail
	}
	for _, a := range sv.Assumptions {
		r.Assumptions = append(r.Assumptions, a.Text+": "+savings.ValueText(a)+" ("+sourceWords[a.Source]+")")
	}
	if f.Status == domain.ReviewResolved {
		r.Measured = "Resolved."
		if m := sv.Measured; m != nil {
			r.Measured = "Resolved on " + dayText(m.ResolvedOn) + ". " + measuredText(*m)
		}
	}
	return r
}

// measuredText is the line of the measured savings of a resolved finding, with its caveats.
func measuredText(m Measured) string {
	switch m.Status {
	case savings.MeasuredWaiting:
		return "Not measured yet: needs data up to " + dayText(m.After.To) + "."
	case savings.MeasuredNotMeasurable:
		return "Not measurable: " + m.Reason
	}
	text := "Measured: " + moneyText(*m.Value) + " a month, confidence " + string(m.Confidence) + "."
	if m.ValuePerUnit != nil {
		text += " From the cost for each " + savings.UnitWords(m.Unit, true) + ": " + moneyText(*m.ValuePerUnit) + " a month."
	}
	if len(m.Caveats) > 0 {
		text += " " + strings.Join(m.Caveats, " ")
	}
	return text
}

// savingsCells are the savings columns of the CSV report: plain decimals, as the other number columns.
func savingsCells(f Finding) []string {
	sv := f.Savings
	if sv == nil {
		return []string{"", "", "", "", "", ""}
	}
	value := func(m *domain.Money) string {
		if m == nil {
			return ""
		}
		return savings.Plain(m.Amount)
	}
	out := []string{value(sv.Low), value(sv.Expected), value(sv.High), string(sv.PriceSource), "", ""}
	if m := sv.Measured; m != nil {
		out[4], out[5] = value(m.Value), string(m.Status)
	}
	return out
}
