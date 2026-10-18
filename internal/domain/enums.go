package domain

import "slices"

// Measure is the cost column that a result sums (section 5.3.1).
type Measure string

const (
	MeasureEffective Measure = "effective"
	MeasureBilled    Measure = "billed"
	MeasureList      Measure = "list"
)

func (Measure) Values() []Measure { return []Measure{MeasureEffective, MeasureBilled, MeasureList} }
func (m Measure) Valid() bool     { return slices.Contains(m.Values(), m) }

// CostKind is the origin of an amount. Totals never add different cost kinds.
type CostKind string

const (
	CostKindActual    CostKind = "actual"
	CostKindEstimated CostKind = "estimated"
	CostKindAllocated CostKind = "allocated"
)

func (CostKind) Values() []CostKind {
	return []CostKind{CostKindActual, CostKindEstimated, CostKindAllocated}
}
func (k CostKind) Valid() bool { return slices.Contains(k.Values(), k) }

// ChargeCategory is the reason for a charge.
type ChargeCategory string

const (
	ChargeCategoryUsage      ChargeCategory = "usage"
	ChargeCategoryPurchase   ChargeCategory = "purchase"
	ChargeCategoryTax        ChargeCategory = "tax"
	ChargeCategoryCredit     ChargeCategory = "credit"
	ChargeCategoryRefund     ChargeCategory = "refund"
	ChargeCategoryAdjustment ChargeCategory = "adjustment"
)

func (ChargeCategory) Values() []ChargeCategory {
	return []ChargeCategory{
		ChargeCategoryUsage, ChargeCategoryPurchase, ChargeCategoryTax,
		ChargeCategoryCredit, ChargeCategoryRefund, ChargeCategoryAdjustment,
	}
}
func (c ChargeCategory) Valid() bool { return slices.Contains(c.Values(), c) }

// ChargeFrequency is how often a charge occurs.
type ChargeFrequency string

const (
	ChargeFrequencyUsageBased ChargeFrequency = "usage_based"
	ChargeFrequencyRecurring  ChargeFrequency = "recurring"
	ChargeFrequencyOneTime    ChargeFrequency = "one_time"
)

func (ChargeFrequency) Values() []ChargeFrequency {
	return []ChargeFrequency{ChargeFrequencyUsageBased, ChargeFrequencyRecurring, ChargeFrequencyOneTime}
}
func (f ChargeFrequency) Valid() bool { return slices.Contains(f.Values(), f) }

// PricingCategory is the price model of a charge.
type PricingCategory string

const (
	PricingCategoryStandard  PricingCategory = "standard"
	PricingCategoryCommitted PricingCategory = "committed"
	PricingCategoryDynamic   PricingCategory = "dynamic"
	PricingCategoryOther     PricingCategory = "other"
)

func (PricingCategory) Values() []PricingCategory {
	return []PricingCategory{PricingCategoryStandard, PricingCategoryCommitted, PricingCategoryDynamic, PricingCategoryOther}
}
func (p PricingCategory) Valid() bool { return slices.Contains(p.Values(), p) }

// Grain is the length of one time bucket in a trend.
type Grain string

const (
	GrainDay   Grain = "day"
	GrainWeek  Grain = "week"
	GrainMonth Grain = "month"
)

func (Grain) Values() []Grain { return []Grain{GrainDay, GrainWeek, GrainMonth} }
func (g Grain) Valid() bool   { return slices.Contains(g.Values(), g) }

// TagValues selects which tag values analytics uses for each record.
type TagValues string

const (
	// TagValuesAsCharged uses the tag values of each record on its charge date.
	TagValuesAsCharged TagValues = "as_charged"
	// TagValuesLatest uses the latest tag values of each resource.
	TagValuesLatest TagValues = "latest"
)

func (TagValues) Values() []TagValues { return []TagValues{TagValuesAsCharged, TagValuesLatest} }
func (t TagValues) Valid() bool       { return slices.Contains(t.Values(), t) }

// ReportFormat is the file format of a report (section 5.7).
type ReportFormat string

const (
	ReportHTML     ReportFormat = "html"
	ReportMarkdown ReportFormat = "md"
	ReportCSV      ReportFormat = "csv"
	ReportJSON     ReportFormat = "json"
)

func (ReportFormat) Values() []ReportFormat {
	return []ReportFormat{ReportHTML, ReportMarkdown, ReportCSV, ReportJSON}
}
func (f ReportFormat) Valid() bool { return slices.Contains(f.Values(), f) }
