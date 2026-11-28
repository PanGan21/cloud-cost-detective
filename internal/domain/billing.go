package domain

import "slices"

// BillingField is a column of a source format: the generic billing format
// (section 5.1.3), the metrics format (section 5.1.8), or the inventory format
// (section 5.1.9). The billing names follow FOCUS. Columns that FOCUS does not
// define start with "x_".
type BillingField string

const (
	FieldChargePeriodStart  BillingField = "ChargePeriodStart"
	FieldChargePeriodEnd    BillingField = "ChargePeriodEnd"
	FieldBilledCost         BillingField = "BilledCost"
	FieldEffectiveCost      BillingField = "EffectiveCost"
	FieldListCost           BillingField = "ListCost"
	FieldBillingCurrency    BillingField = "BillingCurrency"
	FieldServiceName        BillingField = "ServiceName"
	FieldServiceCategory    BillingField = "ServiceCategory"
	FieldProviderName       BillingField = "ProviderName"
	FieldBillingAccountID   BillingField = "BillingAccountId"
	FieldSubAccountID       BillingField = "SubAccountId"
	FieldResourceID         BillingField = "ResourceId"
	FieldResourceName       BillingField = "ResourceName"
	FieldRegionID           BillingField = "RegionId"
	FieldSkuID              BillingField = "SkuId"
	FieldSkuPriceID         BillingField = "SkuPriceId"
	FieldPricingCategory    BillingField = "PricingCategory"
	FieldConsumedQuantity   BillingField = "ConsumedQuantity"
	FieldConsumedUnit       BillingField = "ConsumedUnit"
	FieldChargeCategory     BillingField = "ChargeCategory"
	FieldChargeFrequency    BillingField = "ChargeFrequency"
	FieldBillingPeriodStart BillingField = "BillingPeriodStart"
	FieldTags               BillingField = "Tags"
	FieldLineItemID         BillingField = "x_LineItemId"
	FieldCostKind           BillingField = "x_CostKind"
	FieldSourceTimeZone     BillingField = "x_SourceTimeZone"
)

var billingFields = []BillingField{
	FieldChargePeriodStart, FieldChargePeriodEnd, FieldBilledCost, FieldEffectiveCost, FieldListCost,
	FieldBillingCurrency, FieldServiceName, FieldServiceCategory, FieldProviderName,
	FieldBillingAccountID, FieldSubAccountID, FieldResourceID, FieldResourceName, FieldRegionID,
	FieldSkuID, FieldSkuPriceID, FieldPricingCategory, FieldConsumedQuantity, FieldConsumedUnit,
	FieldChargeCategory, FieldChargeFrequency, FieldBillingPeriodStart, FieldTags,
	FieldLineItemID, FieldCostKind, FieldSourceTimeZone,
}

// Values returns the fields of all formats: billing, then metrics, then inventory.
func (BillingField) Values() []BillingField {
	out := slices.Clone(billingFields)
	for _, f := range append(slices.Clone(metricsFields), inventoryFields...) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}
func (f BillingField) Valid() bool { return slices.Contains(f.Values(), f) }

// Required reports whether each row of a billing file must have a value for the field.
func (f BillingField) Required() bool {
	switch f {
	case FieldChargePeriodStart, FieldBilledCost, FieldBillingCurrency, FieldServiceName:
		return true
	}
	return false
}

// InPartition reports whether the field is part of the source partition. An
// import must give it a value for each row: a column or a constant (section 5.1.3).
func (f BillingField) InPartition() bool {
	return f == FieldProviderName || f == FieldBillingAccountID
}

// ProblemLevel is the severity of a validation problem (section 5.1.6).
type ProblemLevel string

const (
	// LevelError rejects the row.
	LevelError ProblemLevel = "error"
	// LevelWarning keeps the row and records the problem.
	LevelWarning ProblemLevel = "warning"
	// LevelInfo keeps the row. It only informs the user.
	LevelInfo ProblemLevel = "info"
)

func (ProblemLevel) Values() []ProblemLevel {
	return []ProblemLevel{LevelError, LevelWarning, LevelInfo}
}
func (l ProblemLevel) Valid() bool { return slices.Contains(l.Values(), l) }

// ProblemCode identifies one row of the validation table in section 5.1.6.
type ProblemCode string

const (
	ProblemRequiredFieldEmpty     ProblemCode = "required_field_empty"
	ProblemAmountInvalid          ProblemCode = "amount_invalid"
	ProblemDateInvalid            ProblemCode = "date_invalid"
	ProblemCurrencyInvalid        ProblemCode = "currency_invalid"
	ProblemValueInvalid           ProblemCode = "value_invalid"
	ProblemValueIgnored           ProblemCode = "value_ignored"
	ProblemOptionalFieldEmpty     ProblemCode = "optional_field_empty"
	ProblemChargeCategoryInferred ProblemCode = "charge_category_inferred"
	ProblemPurchaseNotSpread      ProblemCode = "purchase_not_spread"
	// ProblemChargeDateFuture is a charge date after the day of the
	// validation, which often shows a wrong year or time zone.
	ProblemChargeDateFuture   ProblemCode = "charge_date_future"
	ProblemChargePeriodSpread ProblemCode = "charge_period_spread"
	// ProblemChargePeriodSplit is a charge of 24 hours or less that covers
	// two dates in its time zone. An example is a day in UTC that the tool
	// reads in America/Los_Angeles.
	ProblemChargePeriodSplit  ProblemCode = "charge_period_split"
	ProblemMultipleCurrencies ProblemCode = "multiple_currencies"
	ProblemTagKeysMerged      ProblemCode = "tag_keys_merged"

	// Problems of metrics and inventory files (sections 5.1.8 and 5.1.9).
	ProblemCountNegative ProblemCode = "count_negative"
	// ProblemValueTooLarge is a metric value above the limit, which no real metric has (section 5.1.8).
	ProblemValueTooLarge        ProblemCode = "value_too_large"
	ProblemUnitInvalid          ProblemCode = "unit_invalid"
	ProblemPercentOutOfRange    ProblemCode = "percent_out_of_range"
	ProblemTimeFuture           ProblemCode = "time_future"
	ProblemMetricNameUnknown    ProblemCode = "metric_name_unknown"
	ProblemResourceTypeUnknown  ProblemCode = "resource_type_unknown"
	ProblemAliasUnlinked        ProblemCode = "alias_unlinked"
	ProblemOutsideBillingDates  ProblemCode = "outside_billing_dates"
	ProblemSamplesSparse        ProblemCode = "samples_sparse"
	ProblemDiffersFromWorkspace ProblemCode = "differs_from_workspace"

	// Problems of one file of a folder import.
	// ProblemFileColumnsMissing is a file without a column that a required field of the mapping uses. The tool skips all its rows.
	ProblemFileColumnsMissing ProblemCode = "file_columns_missing"
	// ProblemFileNoRows is a file with a header row and no data rows.
	ProblemFileNoRows ProblemCode = "file_no_rows"
	// ProblemNullAsEmpty is a CSV file that writes empty values as the text NULL.
	ProblemNullAsEmpty ProblemCode = "null_as_empty"
)

func (ProblemCode) Values() []ProblemCode {
	// The problems of a whole file come first, because they explain the problems of its rows.
	return []ProblemCode{
		ProblemFileColumnsMissing, ProblemFileNoRows, ProblemNullAsEmpty, ProblemRequiredFieldEmpty, ProblemAmountInvalid, ProblemDateInvalid, ProblemCurrencyInvalid,
		ProblemValueInvalid, ProblemValueIgnored, ProblemOptionalFieldEmpty, ProblemChargeCategoryInferred,
		ProblemPurchaseNotSpread, ProblemChargeDateFuture, ProblemChargePeriodSpread, ProblemChargePeriodSplit, ProblemMultipleCurrencies, ProblemTagKeysMerged,
		ProblemCountNegative, ProblemUnitInvalid, ProblemPercentOutOfRange, ProblemTimeFuture, ProblemMetricNameUnknown,
		ProblemResourceTypeUnknown, ProblemAliasUnlinked, ProblemOutsideBillingDates, ProblemSamplesSparse, ProblemDiffersFromWorkspace,
		ProblemValueTooLarge,
	}
}
func (c ProblemCode) Valid() bool { return slices.Contains(c.Values(), c) }

// Level returns the fixed severity of the problem.
func (c ProblemCode) Level() ProblemLevel {
	switch c {
	case ProblemRequiredFieldEmpty, ProblemAmountInvalid, ProblemDateInvalid, ProblemCurrencyInvalid, ProblemValueInvalid,
		ProblemCountNegative, ProblemUnitInvalid, ProblemValueTooLarge, ProblemFileColumnsMissing:
		return LevelError
	case ProblemValueIgnored, ProblemOptionalFieldEmpty, ProblemChargeCategoryInferred, ProblemPurchaseNotSpread, ProblemChargeDateFuture,
		ProblemPercentOutOfRange, ProblemTimeFuture:
		return LevelWarning
	}
	return LevelInfo
}
