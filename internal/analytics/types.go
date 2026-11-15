package analytics

import (
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// QueryOptions are the request fields that all analytics functions share.
type QueryOptions struct {
	Scope     domain.Scope     `json:"scope,omitempty" doc:"The records to include. An empty scope includes all active records."`
	Measure   domain.Measure   `json:"measure,omitempty" default:"effective" doc:"The cost column to sum."`
	TagValues domain.TagValues `json:"tag_values,omitempty" default:"as_charged" doc:"Use the tag values of each record on its charge date, or the latest tag values of each resource."`
}

// PeriodStatus tells how complete the data of a period is (section 5.3.4).
type PeriodStatus struct {
	Period          domain.Period `json:"period"`
	DayCount        int           `json:"day_count" minimum:"1" doc:"Calendar days in the period. Daily averages divide by this number."`
	DaysWithData    int           `json:"days_with_data" minimum:"0" doc:"Days of the period that have at least one active record in the scope."`
	ProvisionalDays int           `json:"provisional_days" minimum:"0" doc:"Days of the period inside the settle window. Their costs can still change."`
	Partial         bool          `json:"partial" doc:"True when the period has days with no data or provisional days."`
}

// OriginKind is the origin kind of a source partition (section 5.4.2): the daily totals of a quick start, or line items.
type OriginKind string

const (
	OriginTotals    OriginKind = "totals"
	OriginLineItems OriginKind = "line_items"
)

// KeyKind tells what a result row stands for.
type KeyKind string

const (
	KeyValue   KeyKind = "value"
	KeyMissing KeyKind = "missing"
	KeyOther   KeyKind = "other"
	// KeyAccount is the total of an account whose two periods differ in origin kind (section 5.4.2, "Origin kind").
	KeyAccount KeyKind = "account"
)

func (KeyKind) Values() []KeyKind { return []KeyKind{KeyValue, KeyMissing, KeyOther, KeyAccount} }

// DimensionKey identifies one row of a result that groups by a dimension.
type DimensionKey struct {
	Kind       KeyKind `json:"kind" doc:"value: one dimension value. missing: the records with no value, for example \"(no resource ID)\". other: all values below the top N. account: all records of one billing account, because its periods differ in origin kind (see totals_accounts)."`
	Value      string  `json:"value,omitempty" doc:"The dimension value. Only for kind value. For kind account: the billing account ID."`
	Label      string  `json:"label,omitempty" doc:"A display name for the value, for example the resource name of a resource ID."`
	OtherCount int     `json:"other_count,omitempty" doc:"The number of values in the row. Only for kind other."`
}

// Text is the name of the row, for example "Other (3 values)" or "i-1 (web)".
func (k DimensionKey) Text() string {
	switch k.Kind {
	case KeyMissing:
		return "(no value)"
	case KeyOther:
		return fmt.Sprintf("Other (%d values)", k.OtherCount)
	case KeyAccount:
		return "Total of account " + k.Value
	}
	if k.Label != "" && k.Label != k.Value {
		return k.Value + " (" + k.Label + ")"
	}
	return k.Value
}

// CostGroup is the currency and the cost kind of a result group. No result
// adds amounts of different currencies or different cost kinds.
type CostGroup struct {
	Currency domain.Currency `json:"currency"`
	CostKind domain.CostKind `json:"cost_kind"`
}

// SummaryRequest is the input of summary(scope, period, measure).
type SummaryRequest struct {
	QueryOptions
	Period domain.Period `json:"period"`
}

// SummaryResponse has the totals for each currency and each cost kind.
type SummaryResponse struct {
	QueryRef     domain.QueryRef `json:"query_ref"`
	Measure      domain.Measure  `json:"measure"`
	Period       PeriodStatus    `json:"period"`
	MainCurrency domain.Currency `json:"main_currency,omitempty" doc:"The currency with the most cost. The Overview shows it first. Empty when the scope has no records."`
	Groups       []SummaryGroup  `json:"groups" doc:"One group for each currency and cost kind, sorted by currency and then by cost kind."`
}

// SummaryGroup has the totals of one currency and one cost kind.
type SummaryGroup struct {
	CostGroup
	Gross       domain.Money `json:"gross" doc:"All charges except credits and refunds."`
	Credits     domain.Money `json:"credits" doc:"Charges with the category credit. Usually negative."`
	Refunds     domain.Money `json:"refunds" doc:"Charges with the category refund. Usually negative."`
	Net         domain.Money `json:"net" doc:"Gross plus credits plus refunds."`
	RecordCount int64        `json:"record_count" minimum:"0"`
	// MissingListCost is only for the list measure.
	MissingListCost *MissingListCost `json:"missing_list_cost,omitempty" doc:"With the measure list: the records that have no list cost. The list cost sums do not include them. Absent when every record has a list cost."`
}

// MissingListCost is the cost of the records with no list cost.
type MissingListCost struct {
	EffectiveCost domain.Money `json:"effective_cost" doc:"The effective cost of these records."`
	RecordCount   int64        `json:"record_count" minimum:"1"`
}

// BreakdownRequest is the input of breakdown(scope, period, measure, dimension, top_n).
type BreakdownRequest struct {
	QueryOptions
	Period    domain.Period    `json:"period"`
	Dimension domain.Dimension `json:"dimension"`
	TopN      int              `json:"top_n,omitempty" default:"10" minimum:"1" maximum:"100" doc:"The number of values to show. One \"other\" row holds the rest."`
}

// BreakdownResponse has the cost for each value of one dimension.
type BreakdownResponse struct {
	QueryRef     domain.QueryRef  `json:"query_ref"`
	Measure      domain.Measure   `json:"measure"`
	Dimension    domain.Dimension `json:"dimension"`
	Period       PeriodStatus     `json:"period"`
	ReadsRecords bool             `json:"reads_records" doc:"True when the dimension is a tag key outside the daily rollup. Such a query can be slow on large data."`
	Groups       []BreakdownGroup `json:"groups"`
}

// BreakdownGroup has the rows of one currency and one cost kind.
type BreakdownGroup struct {
	CostGroup
	Total           domain.Money     `json:"total"`
	Rows            []BreakdownRow   `json:"rows" doc:"Sorted by amount, largest first. The missing and other rows are always last."`
	MissingListCost *MissingListCost `json:"missing_list_cost,omitempty" doc:"With the measure list: the records that have no list cost. Absent when every record has a list cost."`
}

// BreakdownRow is the cost of one dimension value.
type BreakdownRow struct {
	Key    DimensionKey    `json:"key"`
	Amount domain.Money    `json:"amount"`
	Share  *domain.Decimal `json:"share,omitempty" doc:"The amount divided by the group total, from 0 to 1 for positive amounts. Absent when the total is zero."`
}

// TrendRequest is the input of trend(scope, period, measure, grain). The
// optional dimension splits each bucket into its top values.
type TrendRequest struct {
	QueryOptions
	Period       domain.Period    `json:"period"`
	Grain        domain.Grain     `json:"grain,omitempty" default:"day"`
	RollingWeeks bool             `json:"rolling_weeks,omitempty" doc:"With the grain week: 7-day weeks from the first day of the period, not ISO weeks (Monday to Sunday)."`
	Dimension    domain.Dimension `json:"dimension,omitempty" doc:"Split the trend by this dimension. Empty gives one series for each group."`
	TopN         int              `json:"top_n,omitempty" default:"6" minimum:"1" maximum:"20" doc:"With a dimension: the number of series. One \"other\" series holds the rest."`
	Values       []string         `json:"values,omitempty" maxItems:"20" doc:"With a dimension: show these values as the series, in this order, in place of the top_n values with the largest cost. One \"other\" series holds the rest. Explore sends the values at the top of its table, so the chart and the table agree."`
}

// TrendResponse has the cost for each time bucket.
type TrendResponse struct {
	QueryRef     domain.QueryRef  `json:"query_ref"`
	Measure      domain.Measure   `json:"measure"`
	Grain        domain.Grain     `json:"grain"`
	Dimension    domain.Dimension `json:"dimension,omitempty"`
	Period       PeriodStatus     `json:"period"`
	ReadsRecords bool             `json:"reads_records" doc:"True when the dimension is a tag key outside the daily rollup."`
	Groups       []TrendGroup     `json:"groups"`
}

// TrendGroup has the series of one currency and one cost kind.
type TrendGroup struct {
	CostGroup
	Series []TrendSeries `json:"series"`
}

// TrendSeries is one line or one stack layer of a trend chart.
type TrendSeries struct {
	Key    *DimensionKey `json:"key,omitempty" doc:"The dimension value of the series. Absent when the request has no dimension."`
	Points []TrendPoint  `json:"points" doc:"One point for each bucket of the period, in time order, also for buckets with no cost."`
}

// TrendPoint is the cost of one day, week, or month.
type TrendPoint struct {
	Start       domain.Date  `json:"start"`
	End         domain.Date  `json:"end" doc:"The last day of the bucket inside the period."`
	DayCount    int          `json:"day_count" minimum:"1" doc:"Days of the bucket inside the period. The first and the last week or month can be short."`
	Provisional bool         `json:"provisional" doc:"True when the bucket has one or more provisional days."`
	Amount      domain.Money `json:"amount"`
}

// CompareRequest is the input of compare(scope, period_a, period_b, measure, dimension).
type CompareRequest struct {
	QueryOptions
	PeriodA   domain.Period    `json:"period_a" doc:"The earlier period, the base of the comparison."`
	PeriodB   domain.Period    `json:"period_b" doc:"The later period."`
	Dimension domain.Dimension `json:"dimension,omitempty" doc:"Compare each value of this dimension. Empty compares the totals only."`
	TopN      int              `json:"top_n,omitempty" default:"10" minimum:"1" maximum:"100" doc:"With a dimension: the number of rows. The rows are the values with the largest amount in either period. One \"other\" row holds the rest."`
}

// CompareResponse compares two periods.
type CompareResponse struct {
	QueryRef     domain.QueryRef  `json:"query_ref"`
	Measure      domain.Measure   `json:"measure"`
	Dimension    domain.Dimension `json:"dimension,omitempty"`
	PeriodA      PeriodStatus     `json:"period_a"`
	PeriodB      PeriodStatus     `json:"period_b"`
	ReadsRecords bool             `json:"reads_records"`
	Groups       []CompareGroup   `json:"groups"`
	// TotalsAccounts are the accounts whose rows became one row of kind account.
	TotalsAccounts []TotalsAccount `json:"totals_accounts,omitempty" doc:"The accounts whose two periods differ in origin kind. Each one has one row of kind account in place of its rows of the dimension (section 5.4.2, \"Origin kind\"). Absent when no account differs."`
}

// TotalsAccount is an account with the daily totals of a quick start in one
// period and line items in the other period. The names of the two kinds can
// differ, so a result compares only the total of the account (section 5.4.2, "Origin kind", rule 3).
type TotalsAccount struct {
	Provider         string `json:"provider"`
	BillingAccountID string `json:"billing_account_id"`
	TotalsA          bool   `json:"totals_a" doc:"True when period A has totals of a quick start for this account."`
	TotalsB          bool   `json:"totals_b" doc:"True when period B has totals of a quick start for this account."`
	Connection       string `json:"connection,omitempty" doc:"The name of the quick start of the totals. Empty when the quick start is deleted permanently."`
}

// CompareGroup compares the totals and the rows of one currency and one cost kind.
type CompareGroup struct {
	CostGroup
	Total            CompareValues    `json:"total"`
	DataDayAverages  *DataDayAverages `json:"data_day_averages,omitempty" doc:"The daily averages over the settled days with data only (section 5.3.4, rule 8). Use them when a period has missing or provisional days. Absent when a period has no settled day with data."`
	MissingListCostA *MissingListCost `json:"missing_list_cost_a,omitempty" doc:"With the measure list: the records of period A that have no list cost. Absent when every record has a list cost."`
	MissingListCostB *MissingListCost `json:"missing_list_cost_b,omitempty" doc:"With the measure list: the records of period B that have no list cost. Absent when every record has a list cost."`
	Rows             []CompareRow     `json:"rows" doc:"Empty when the request has no dimension. Sorted by the size of the change, largest first."`
}

// DataDayAverages compares the daily averages over the settled days with data
// of each period. The sums and the day counts do not include days with no
// data and provisional days.
type DataDayAverages struct {
	DaysA          int             `json:"days_a" minimum:"1" doc:"The settled days with data of period A. The averages of A divide by this number."`
	DaysB          int             `json:"days_b" minimum:"1" doc:"The settled days with data of period B. The averages of B divide by this number."`
	A              domain.Money    `json:"a" doc:"The cost of the settled days of period A divided by days_a."`
	B              domain.Money    `json:"b" doc:"The cost of the settled days of period B divided by days_b."`
	Change         domain.Money    `json:"change" doc:"B minus A."`
	RelativeChange *domain.Decimal `json:"relative_change,omitempty" doc:"Change divided by A. Absent when A is zero."`
}

// CompareRow compares one dimension value.
type CompareRow struct {
	Key             DimensionKey     `json:"key"`
	Values          CompareValues    `json:"values"`
	DataDayAverages *DataDayAverages `json:"data_day_averages,omitempty" doc:"The daily averages of the row over the settled days with data of each period, as for the group. The day counts are the same for all rows."`
}

// CompareValues are the figures of one comparison.
type CompareValues struct {
	A                          domain.Money    `json:"a" doc:"Total in period A."`
	B                          domain.Money    `json:"b" doc:"Total in period B."`
	DailyAverageA              domain.Money    `json:"daily_average_a" doc:"Total in period A divided by its day count."`
	DailyAverageB              domain.Money    `json:"daily_average_b" doc:"Total in period B divided by its day count."`
	Change                     domain.Money    `json:"change" doc:"B minus A."`
	DailyAverageChange         domain.Money    `json:"daily_average_change" doc:"Daily average B minus daily average A. Use it when the periods have different day counts."`
	RelativeChange             *domain.Decimal `json:"relative_change,omitempty" doc:"Change divided by A, for example 0.27 for +27 %. Absent when A is zero."`
	DailyAverageRelativeChange *domain.Decimal `json:"daily_average_relative_change,omitempty" doc:"Daily average change divided by daily average A. Absent when A is zero."`
	ShareOfChange              *domain.Decimal `json:"share_of_change,omitempty" doc:"Change divided by the change of the group total. Absent when the total change is zero."`
}

// ContributorsRequest is the input of contributors(scope, period_a, period_b, measure).
type ContributorsRequest struct {
	QueryOptions
	PeriodA   domain.Period    `json:"period_a" doc:"The earlier period, the base of the comparison."`
	PeriodB   domain.Period    `json:"period_b" doc:"The later period."`
	Dimension domain.Dimension `json:"dimension,omitempty" doc:"Take the contributors from this dimension only. Their sum plus the rest is then equal to the total change. Empty takes the largest changes across all dimensions. These overlap, so their sum is not the total change."`
	Limit     int              `json:"limit,omitempty" default:"5" minimum:"1" maximum:"50" doc:"The number of contributors."`
}

// ContributorsResponse lists the changes that explain the difference between two periods.
type ContributorsResponse struct {
	QueryRef  domain.QueryRef     `json:"query_ref"`
	Measure   domain.Measure      `json:"measure"`
	Dimension domain.Dimension    `json:"dimension,omitempty"`
	PeriodA   PeriodStatus        `json:"period_a"`
	PeriodB   PeriodStatus        `json:"period_b"`
	Groups    []ContributorsGroup `json:"groups"`
	// TotalsAccounts are the accounts whose changes became one change of kind account.
	TotalsAccounts []TotalsAccount `json:"totals_accounts,omitempty" doc:"The accounts whose two periods differ in origin kind. With a dimension, each one has one change of kind account. With no dimension, only the billing account can name them (section 5.4.2, \"Origin kind\"). Absent when no account differs."`
}

// ContributorsGroup has the contributors of one currency and one cost kind.
type ContributorsGroup struct {
	CostGroup
	TotalA       domain.Money     `json:"total_a"`
	TotalB       domain.Money     `json:"total_b"`
	Change       domain.Money     `json:"change" doc:"Total B minus total A."`
	Contributors []Contributor    `json:"contributors" doc:"Sorted by the size of the change, largest first."`
	Rest         *ContributorRest `json:"rest,omitempty" doc:"The changes of all other values. Only when the request has a dimension, so that A plus all changes plus the rest equals B."`
}

// ContributorStatus tells if a value exists in one or both periods.
type ContributorStatus string

const (
	ContributorChanged ContributorStatus = "changed"
	ContributorNew     ContributorStatus = "new"
	ContributorRemoved ContributorStatus = "removed"
)

func (ContributorStatus) Values() []ContributorStatus {
	return []ContributorStatus{ContributorChanged, ContributorNew, ContributorRemoved}
}

// Contributor is the change of one dimension value.
type Contributor struct {
	Dimension     domain.Dimension  `json:"dimension"`
	Key           DimensionKey      `json:"key"`
	Status        ContributorStatus `json:"status" doc:"new: no cost in period A. removed: no cost in period B."`
	A             domain.Money      `json:"a"`
	B             domain.Money      `json:"b"`
	Change        domain.Money      `json:"change" doc:"B minus A."`
	ShareOfChange *domain.Decimal   `json:"share_of_change,omitempty" doc:"Change divided by the group change. Absent when the group change is zero."`
	Split         PriceVolumeSplit  `json:"split"`
}

// ContributorRest is the change of all values that are not contributors.
type ContributorRest struct {
	Count  int          `json:"count" minimum:"0" doc:"The number of values."`
	Change domain.Money `json:"change"`
}

// SplitUnavailableReason tells why the price and volume split is not available.
type SplitUnavailableReason string

const (
	SplitNoQuantity   SplitUnavailableReason = "no_quantity"
	SplitUnitMismatch SplitUnavailableReason = "unit_mismatch"
	SplitCredits      SplitUnavailableReason = "credits"
	SplitTotals       SplitUnavailableReason = "totals"
)

func (SplitUnavailableReason) Values() []SplitUnavailableReason {
	return []SplitUnavailableReason{SplitNoQuantity, SplitUnitMismatch, SplitCredits, SplitTotals}
}

// PriceVolumeSplit separates a change into usage and price (section 5.3.5).
// When it is available, volume plus price plus new_or_removed plus
// without_quantity equals the change.
type PriceVolumeSplit struct {
	Available             bool                   `json:"available"`
	Reason                SplitUnavailableReason `json:"reason,omitempty" doc:"Why the split is not available. no_quantity: no charge has a consumed quantity. credits: the charges are credits or refunds, which have no consumed quantity. unit_mismatch: a SKU has different units in the two periods. totals: a change of kind account, where one period has only the totals of a quick start. Only when available is false."`
	Volume                *domain.Money          `json:"volume,omitempty" doc:"The change from more or less usage. Only when available is true."`
	Price                 *domain.Money          `json:"price,omitempty" doc:"The change from a different price for each unit. Only when available is true."`
	NewOrRemoved          *domain.Money          `json:"new_or_removed,omitempty" doc:"The change from SKUs that exist in only one period. Only when available is true."`
	WithoutQuantity       *domain.Money          `json:"without_quantity,omitempty" doc:"The change of the charges with no consumed quantity, for example credits. The usage and price parts do not include them. Only when available is true and such charges exist."`
	WithoutQuantityReason SplitUnavailableReason `json:"without_quantity_reason,omitempty" doc:"Why without_quantity has no split. credits: all these charges are credits or refunds. no_quantity: other charges have no consumed quantity. Only with without_quantity."`
}

// RecordsRequest is the input of records(scope, period, limit).
type RecordsRequest struct {
	Scope     domain.Scope     `json:"scope,omitempty"`
	TagValues domain.TagValues `json:"tag_values,omitempty" default:"as_charged"`
	Period    domain.Period    `json:"period"`
	Limit     int              `json:"limit,omitempty" default:"100" minimum:"1" maximum:"1000" doc:"The number of records in one page."`
	Cursor    string           `json:"cursor,omitempty" doc:"The next_cursor of the previous page. Empty gives the first page."`
}

// RecordsCSVRequest selects the records to export.
type RecordsCSVRequest struct {
	Scope     domain.Scope     `json:"scope,omitempty"`
	TagValues domain.TagValues `json:"tag_values,omitempty" default:"as_charged"`
	Period    domain.Period    `json:"period"`
}

// RecordsResponse has one page of the active cost records in the scope.
type RecordsResponse struct {
	QueryRef   domain.QueryRef `json:"query_ref"`
	TotalCount int64           `json:"total_count" minimum:"0" doc:"The number of records in the scope and the period."`
	Records    []CostRecord    `json:"records" doc:"Sorted by charge date, newest first, then by import and source row."`
	NextCursor string          `json:"next_cursor,omitempty" doc:"Send it as cursor to get the next page. Absent on the last page."`
	Sources    []RecordSource  `json:"sources" doc:"The imports that the records in the scope and the period come from."`
}

// RecordSource tells where a set of records came from.
type RecordSource struct {
	ImportID           string    `json:"import_id"`
	SourceName         string    `json:"source_name" doc:"The file or folder name."`
	ImportedAt         time.Time `json:"imported_at"`
	MappingProfileName string    `json:"mapping_profile_name,omitempty"`
	FirstRow           int64     `json:"first_row" doc:"The first source row of these records."`
	LastRow            int64     `json:"last_row" doc:"The last source row of these records."`
	RecordCount        int64     `json:"record_count"`
}

// CostRecord is one active cost record with its provenance.
type CostRecord struct {
	ID                      string                 `json:"id"`
	ImportID                string                 `json:"import_id"`
	SourceFile              string                 `json:"source_file" doc:"The source file of the record, with its path inside the folder for a folder import."`
	SourceRow               int64                  `json:"source_row" doc:"The row number in the source file. The header row is row 1."`
	ChargeDate              domain.Date            `json:"charge_date"`
	ChargePeriodStart       time.Time              `json:"charge_period_start"`
	ChargePeriodEnd         time.Time              `json:"charge_period_end"`
	BillingPeriodStart      domain.Date            `json:"billing_period_start"`
	Provider                string                 `json:"provider"`
	BillingAccountID        string                 `json:"billing_account_id"`
	SubAccountID            string                 `json:"sub_account_id,omitempty"`
	ServiceCategory         string                 `json:"service_category,omitempty"`
	ServiceName             string                 `json:"service_name"`
	ResourceID              string                 `json:"resource_id,omitempty"`
	ResourceName            string                 `json:"resource_name,omitempty"`
	RegionID                string                 `json:"region_id,omitempty"`
	SkuID                   string                 `json:"sku_id,omitempty"`
	SkuPriceID              string                 `json:"sku_price_id,omitempty"`
	PricingCategory         domain.PricingCategory `json:"pricing_category,omitempty"`
	ConsumedQuantity        *domain.Decimal        `json:"consumed_quantity,omitempty"`
	ConsumedUnit            string                 `json:"consumed_unit,omitempty"`
	ChargeCategory          domain.ChargeCategory  `json:"charge_category"`
	ChargeFrequency         domain.ChargeFrequency `json:"charge_frequency"`
	ChargeFrequencyInferred bool                   `json:"charge_frequency_inferred" doc:"True when analytics inferred the charge frequency."`
	CostKind                domain.CostKind        `json:"cost_kind"`
	BilledCost              domain.Money           `json:"billed_cost"`
	EffectiveCost           domain.Money           `json:"effective_cost"`
	ListCost                *domain.Money          `json:"list_cost,omitempty"`
	Tags                    map[string]string      `json:"tags" doc:"The normalized tags."`
	MissingFields           []domain.BillingField  `json:"missing_fields" doc:"The optional fields that the source row had no value for."`
	PeriodCost              *RecordPeriodCost      `json:"period_cost,omitempty" doc:"The cost of the record inside the requested period. A charge longer than one day spreads over its days, so this part can be less than the full cost. For the records of a number, the sum of these parts is equal to the number."`
}

// RecordPeriodCost is the part of the cost of one record inside a period.
type RecordPeriodCost struct {
	BilledCost    domain.Money  `json:"billed_cost"`
	EffectiveCost domain.Money  `json:"effective_cost"`
	ListCost      *domain.Money `json:"list_cost,omitempty"`
}

// Coverage describes the data in the workspace: coverage(scope) for all records.
type Coverage struct {
	Empty                bool               `json:"empty" doc:"True when the workspace has no active records. The date fields are then absent."`
	FirstDate            *domain.Date       `json:"first_date,omitempty" doc:"The first charge date with data."`
	DataEndDate          *domain.Date       `json:"data_end_date,omitempty" doc:"The last charge date with data."`
	ReferenceDate        *domain.Date       `json:"reference_date,omitempty" doc:"The data end date minus the settle window. Relative periods end on this date."`
	SettleWindowDays     int                `json:"settle_window_days" minimum:"0"`
	ProvisionalDays      int                `json:"provisional_days" minimum:"0" doc:"The number of days with data inside the settle window."`
	MissingDays          []domain.Date      `json:"missing_days" doc:"Dates from the first date to the data end date that have no data in any account."`
	Accounts             []AccountCoverage  `json:"accounts"`
	Currencies           []CurrencyCoverage `json:"currencies" doc:"One entry for each currency, the main currency first."`
	TimeZones            []string           `json:"time_zones" doc:"The source time zones of the active records. More than one means that daily totals combine days from different time zones."`
	TagKeys              []string           `json:"tag_keys" doc:"All normalized tag keys of the active records, most used first."`
	RollupTagKeys        []string           `json:"rollup_tag_keys" doc:"The tag keys in the daily rollup. Queries on other tag keys read the cost records and can be slow."`
	PurchasesNotSpread   bool               `json:"purchases_not_spread" doc:"True when some purchase records have no effective cost, so commitment purchases are not spread."`
	EffectiveCostMissing bool               `json:"effective_cost_missing" doc:"True when no record has an effective cost from its source. Effective cost then equals billed cost."`
	Metrics              MetricsCoverage    `json:"metrics" doc:"The metrics and the inventory. They do not change the dates above (section 5.1.8)."`
}

// AccountCoverage describes the data of one billing account.
type AccountCoverage struct {
	Provider         string            `json:"provider"`
	BillingAccountID string            `json:"billing_account_id"`
	FirstDate        domain.Date       `json:"first_date"`
	LastDate         domain.Date       `json:"last_date"`
	MissingDays      []domain.Date     `json:"missing_days" doc:"Dates between the first and the last date with no data for this account."`
	Currencies       []domain.Currency `json:"currencies"`
	TotalsMonths     []string          `json:"totals_months" doc:"The months, for example 2026-09, with daily totals of a quick start for this account (section 5.12.11)."`
	TotalsConnection string            `json:"totals_connection,omitempty" doc:"The name of the quick start that gives the totals of totals_months. Empty when the quick start is deleted permanently."`
}

// CurrencyCoverage tells how much of the cost in one currency has resource IDs and tags.
type CurrencyCoverage struct {
	Currency        domain.Currency `json:"currency"`
	ResourceIDShare domain.Decimal  `json:"resource_id_share" doc:"The part of the cost that has a resource ID, from 0 to 1."`
	TagShares       []TagShare      `json:"tag_shares" doc:"The part of the cost that has each rollup tag key, most used first."`
}

// TagShare is the part of the cost that has one tag key.
type TagShare struct {
	Key   string         `json:"key"`
	Share domain.Decimal `json:"share" doc:"From 0 to 1."`
}
