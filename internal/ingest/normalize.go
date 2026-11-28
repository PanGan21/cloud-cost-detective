package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// issue is one problem of one source row (section 5.1.6).
type issue struct {
	code  domain.ProblemCode
	field domain.BillingField
	value string
	// detail completes the message, for example the decimal separator that
	// an amount seems to use. The first row of a problem gives it.
	detail string
}

// normalizer changes source rows into records with one mapping.
type normalizer struct {
	columns    map[domain.BillingField][]int
	constants  map[domain.BillingField]string
	separators map[domain.BillingField]string
	dates      map[domain.BillingField]dateParser
	// values are the lists of values of the mapping, for each field that has one.
	values map[domain.BillingField]map[string]string
	// taxService is the service name of the tax rows, or empty to keep the service name of the file.
	taxService  string
	loc         *time.Location
	zoneName    string
	tagRules    tagRules
	tagColumns  []tagColumn
	occurrences map[[sha256.Size]byte]int
	// decimalComma reads "5,41" as 5.41.
	decimalComma bool
	// checkedAt is the time of the validation. A charge date after its day in the time zone of the row gets a
	// warning. The zero time checks nothing.
	checkedAt time.Time
}

type tagColumn struct {
	index int
	key   string
}

var dateFields = []domain.BillingField{
	domain.FieldChargePeriodStart, domain.FieldChargePeriodEnd, domain.FieldBillingPeriodStart, domain.FieldTimestamp, domain.FieldObservedAt,
}

// newNormalizer checks that the mapping can read a table with the columns.
func newNormalizer(m domain.Mapping, columns []string) (*normalizer, error) {
	if err := m.Validate(); err != nil {
		return nil, invalidMapping(err)
	}
	loc, err := time.LoadLocation(m.SourceTimeZone)
	if err != nil {
		return nil, invalidMapping(err)
	}
	index := make(map[string]int, len(columns))
	for i, c := range columns {
		index[c] = i
	}
	n := &normalizer{
		columns: map[domain.BillingField][]int{}, constants: map[domain.BillingField]string{},
		separators: map[domain.BillingField]string{}, dates: map[domain.BillingField]dateParser{},
		values: map[domain.BillingField]map[string]string{}, taxService: m.TaxServiceName,
		loc: loc, zoneName: m.SourceTimeZone, tagRules: tagRulesOf(m),
		occurrences: map[[sha256.Size]byte]int{}, decimalComma: m.DecimalSeparator == domain.DecimalComma,
	}
	for _, f := range m.Fields {
		for _, c := range f.Columns {
			i, ok := index[c]
			if !ok {
				return nil, invalidMapping(fmt.Errorf("field %s uses the column %q, which the file does not have", f.Field, c))
			}
			n.columns[f.Field] = append(n.columns[f.Field], i)
		}
		n.constants[f.Field] = f.Constant
		n.separators[f.Field] = f.Separator
		if len(f.Values) > 0 {
			n.values[f.Field] = f.Values
		}
		if f.DateFormat != "" && !slices.Contains(dateFields, f.Field) {
			return nil, invalidMapping(fmt.Errorf("field %s is not a date and cannot have a date format", f.Field))
		}
		p, err := newDateParser(f.DateFormat)
		if err != nil {
			return nil, invalidMapping(fmt.Errorf("field %s: %w", f.Field, err))
		}
		n.dates[f.Field] = p
	}
	if m.ImportKind() != domain.KindBilling {
		return n, nil
	}
	for _, f := range domain.FieldsOf(domain.KindBilling) {
		if f.InPartition() && len(n.columns[f]) == 0 && strings.TrimSpace(n.constants[f]) == "" {
			return nil, invalidMapping(fmt.Errorf("field %s has no value: choose the column that holds it, or set one value for the import", f))
		}
	}
	prefix := tagPrefixOf(m)
	for i, c := range columns {
		if len(c) > len(prefix) && strings.EqualFold(c[:len(prefix)], prefix) {
			n.tagColumns = append(n.tagColumns, tagColumn{index: i, key: c[len(prefix):]})
		}
	}
	return n, nil
}

func invalidMapping(err error) error {
	return domain.Errorf(domain.KindInvalid, "Correct the mapping and send it again.", "The mapping cannot read this file: %v.", err)
}

// value returns the text of a field in a row: one column, joined columns, or the constant. A list of values of the
// mapping changes the text, and a text that is not in the list is empty.
func (n *normalizer) value(f domain.BillingField, values []string) string {
	cols := n.columns[f]
	if len(cols) == 0 {
		return strings.TrimSpace(n.constants[f])
	}
	var v string
	if len(cols) == 1 {
		v = strings.TrimSpace(values[cols[0]])
	} else {
		parts := make([]string, len(cols))
		for i, c := range cols {
			parts[i] = strings.TrimSpace(values[c])
		}
		v = strings.Join(parts, n.separators[f])
	}
	if m, ok := n.values[f]; ok {
		return m[v]
	}
	return v
}

// row normalizes one source row. It returns the record, or nil if the row
// has an error, and all issues of the row.
func (n *normalizer) row(values []string) (*storage.Record, []issue) {
	r := &rowState{n: n, values: values, rec: &storage.Record{}}
	r.normalize()
	if r.rejected() {
		return nil, r.issues
	}
	r.futureDate()
	n.setKeys(r.rec)
	return r.rec, r.issues
}

// rowState collects the record and the issues of one row.
type rowState struct {
	n      *normalizer
	values []string
	rec    *storage.Record
	issues []issue
	loc    *time.Location
}

func (r *rowState) add(code domain.ProblemCode, f domain.BillingField, value string) {
	r.issues = append(r.issues, issue{code: code, field: f, value: value})
}

func (r *rowState) rejected() bool {
	for _, is := range r.issues {
		if is.code.Level() == domain.LevelError {
			return true
		}
	}
	return false
}

// text returns a field value. It records an empty optional field in
// missing_fields, and also as a warning when the mapping has the field. The
// charge category and the effective cost have their own warnings. Empty
// tags are normal for untagged resources, so they are no warning. The
// fields of the source partition are required.
func (r *rowState) text(f domain.BillingField) string {
	v := r.n.value(f, r.values)
	if v != "" {
		return v
	}
	if f.Required() || f.InPartition() {
		r.add(domain.ProblemRequiredFieldEmpty, f, "")
		return ""
	}
	r.rec.MissingFields = append(r.rec.MissingFields, f)
	_, mapped := r.n.columns[f]
	if mapped && f != domain.FieldChargeCategory && f != domain.FieldEffectiveCost && f != domain.FieldTags {
		r.add(domain.ProblemOptionalFieldEmpty, f, "")
	}
	return ""
}

func (r *rowState) normalize() {
	c := r.rec
	c.MissingFields = []domain.BillingField{}
	r.timeZone()
	r.period()
	r.amounts()
	r.currency()
	r.categories()
	c.Provider = r.text(domain.FieldProviderName)
	c.BillingAccountID = r.text(domain.FieldBillingAccountID)
	c.SubAccountID = r.text(domain.FieldSubAccountID)
	c.ServiceName = r.text(domain.FieldServiceName)
	if c.ChargeCategory == domain.ChargeCategoryTax && r.n.taxService != "" {
		c.ServiceName = r.n.taxService
	}
	c.ServiceCategory = r.text(domain.FieldServiceCategory)
	if c.ServiceCategory == "" && c.ServiceName != "" {
		c.ServiceCategory = serviceCategoryOf(c.ServiceName)
	}
	c.ResourceID = r.text(domain.FieldResourceID)
	c.ResourceName = r.text(domain.FieldResourceName)
	// A row with no resource has no resource name either, so the missing ID is the only warning.
	if c.ResourceID == "" {
		r.issues = slices.DeleteFunc(r.issues, func(is issue) bool {
			return is.code == domain.ProblemOptionalFieldEmpty && is.field == domain.FieldResourceName
		})
	}
	c.RegionID = r.text(domain.FieldRegionID)
	c.SkuID = r.text(domain.FieldSkuID)
	c.SkuPriceID = r.text(domain.FieldSkuPriceID)
	c.ConsumedUnit = r.text(domain.FieldConsumedUnit)
	c.LineItemID = r.text(domain.FieldLineItemID)
	r.dropUsageWarnings()
	r.tags()
	r.billingPeriod()
	if !r.rejected() {
		r.spread()
	}
	slices.Sort(c.MissingFields)
}

// usageFields are empty on rows with no usage, so an empty value there is no warning. A tax or a credit of the whole
// bill also has no sub-account, resource, or region, for example the tax row of a Google Cloud export.
var usageFields = []domain.BillingField{
	domain.FieldSkuID, domain.FieldSkuPriceID, domain.FieldConsumedQuantity, domain.FieldConsumedUnit,
	domain.FieldSubAccountID, domain.FieldResourceID, domain.FieldRegionID,
}

// dropUsageWarnings removes the warnings about empty usage fields of a
// credit, refund, or tax row. These rows have no usage, so the fields are
// normally empty. The fields stay in missing_fields.
func (r *rowState) dropUsageWarnings() {
	switch r.rec.ChargeCategory {
	case domain.ChargeCategoryCredit, domain.ChargeCategoryRefund, domain.ChargeCategoryTax:
	default:
		return
	}
	r.issues = slices.DeleteFunc(r.issues, func(is issue) bool {
		return is.code == domain.ProblemOptionalFieldEmpty && slices.Contains(usageFields, is.field)
	})
}

// futureDate warns about a charge date after the day of the check in the time zone of the row.
func (r *rowState) futureDate() {
	if r.n.checkedAt.IsZero() {
		return
	}
	checked := domain.DateOf(r.n.checkedAt.In(r.loc))
	if r.rec.ChargeDate.Compare(checked) > 0 {
		r.issues = append(r.issues, issue{code: domain.ProblemChargeDateFuture, field: domain.FieldChargePeriodStart, detail: checked.String()})
	}
}

func (r *rowState) timeZone() {
	r.loc = r.n.loc
	r.rec.SourceTimeZone = r.n.zoneName
	name := r.text(domain.FieldSourceTimeZone)
	if name == "" {
		return
	}
	if err := domain.ValidateTimeZone(name); err != nil {
		r.add(domain.ProblemValueInvalid, domain.FieldSourceTimeZone, name)
		return
	}
	// ValidateTimeZone has loaded the zone, so this cannot fail.
	r.loc, _ = time.LoadLocation(name)
	r.rec.SourceTimeZone = name
}

func (r *rowState) period() {
	start := r.text(domain.FieldChargePeriodStart)
	if start == "" {
		return
	}
	sv, ok := r.n.dates[domain.FieldChargePeriodStart].parse(start, r.loc)
	if !ok {
		r.add(domain.ProblemDateInvalid, domain.FieldChargePeriodStart, start)
		return
	}
	r.rec.ChargePeriodStart, r.rec.ChargeDate = sv.instant, sv.date
	r.rec.ChargePeriodEnd = sv.instant.In(r.loc).AddDate(0, 0, 1).UTC()
	if sv.dateOnly {
		r.rec.ChargePeriodEnd = sv.date.AddDays(1).Midnight(r.loc).UTC()
	}
	end := r.text(domain.FieldChargePeriodEnd)
	if end == "" {
		return
	}
	ev, ok := r.n.dates[domain.FieldChargePeriodEnd].parse(end, r.loc)
	if !ok || !ev.instant.After(sv.instant) {
		r.add(domain.ProblemDateInvalid, domain.FieldChargePeriodEnd, end)
		return
	}
	r.rec.ChargePeriodEnd = ev.instant
}

func (r *rowState) amounts() {
	c := r.rec
	if v := r.text(domain.FieldBilledCost); v != "" {
		d, ok := r.n.amount(v)
		if !ok {
			r.addAmountError(domain.FieldBilledCost, v)
		}
		c.BilledCost = d
	}
	c.EffectiveCost = c.BilledCost
	if v := r.text(domain.FieldEffectiveCost); v != "" {
		d, ok := r.n.amount(v)
		if !ok {
			r.addAmountError(domain.FieldEffectiveCost, v)
		}
		c.EffectiveCost = d
	}
	c.ListCost = r.optionalAmount(domain.FieldListCost)
	c.ConsumedQuantity = r.optionalAmount(domain.FieldConsumedQuantity)
}

func (r *rowState) optionalAmount(f domain.BillingField) *domain.Decimal {
	v := r.text(f)
	if v == "" {
		return nil
	}
	d, ok := r.n.amount(v)
	if !ok {
		r.addAmountError(f, v)
		return nil
	}
	return &d
}

// Separator hints of an amount that is not a number with the decimal
// separator of the mapping, but is a number with the other one.
const (
	hintComma = "comma"
	hintPoint = "point"
)

func (r *rowState) addAmountError(f domain.BillingField, v string) {
	r.issues = append(r.issues, r.n.amountIssue(f, v))
}

// amountIssue is the problem of a number that the tool cannot read, with a hint
// when the number seems to use the other decimal separator.
func (n *normalizer) amountIssue(f domain.BillingField, v string) issue {
	is := issue{code: domain.ProblemAmountInvalid, field: f, value: v}
	v = strings.TrimSpace(v)
	switch {
	case !n.decimalComma && commaAmount.MatchString(v) && strings.Contains(v, ","):
		is.detail = hintComma
	case n.decimalComma && pointAmount.MatchString(v):
		is.detail = hintPoint
	}
	return is
}

// amount reads a decimal number with the decimal separator of the mapping.
func (n *normalizer) amount(s string) (domain.Decimal, bool) {
	if n.decimalComma {
		var ok bool
		if s, ok = commaToPoint(s); !ok {
			return domain.Decimal{}, false
		}
	}
	return parseAmount(s)
}

func (r *rowState) currency() {
	v := r.text(domain.FieldBillingCurrency)
	if v == "" {
		return
	}
	c := domain.Currency(strings.ToUpper(v))
	if !c.Known() {
		r.add(domain.ProblemCurrencyInvalid, domain.FieldBillingCurrency, v)
		return
	}
	r.rec.Currency = c
}

// enumText changes "One-Time" or "Usage Based" into "one_time" and "usage_based".
func enumText(s string) string {
	return strings.NewReplacer("-", "_", " ", "_").Replace(strings.ToLower(s))
}

func (r *rowState) categories() {
	c := r.rec
	category, ignored := r.enumValue(domain.FieldChargeCategory, func(v string) bool { return domain.ChargeCategory(v).Valid() })
	c.ChargeCategory = domain.ChargeCategory(category)
	if c.ChargeCategory == "" {
		c.ChargeCategory = domain.ChargeCategoryUsage
		if c.BilledCost.Negative && !c.BilledCost.IsZero() {
			c.ChargeCategory = domain.ChargeCategoryAdjustment
		}
		// The warning of an ignored value already says that the tool infers the category.
		if !ignored {
			r.add(domain.ProblemChargeCategoryInferred, domain.FieldChargeCategory, "")
		}
	}
	if slices.Contains(c.MissingFields, domain.FieldEffectiveCost) {
		_, mapped := r.n.columns[domain.FieldEffectiveCost]
		switch {
		case c.ChargeCategory == domain.ChargeCategoryPurchase:
			r.add(domain.ProblemPurchaseNotSpread, domain.FieldEffectiveCost, "")
		case mapped:
			r.add(domain.ProblemOptionalFieldEmpty, domain.FieldEffectiveCost, "")
		}
	}
	frequency, _ := r.enumValue(domain.FieldChargeFrequency, func(v string) bool { return domain.ChargeFrequency(v).Valid() })
	c.ChargeFrequency = domain.ChargeFrequency(frequency)
	pricing, _ := r.enumValue(domain.FieldPricingCategory, func(v string) bool { return domain.PricingCategory(v).Valid() })
	c.PricingCategory = domain.PricingCategory(pricing)
	// An unknown cost kind stays an error: as "actual", an estimate would add to the actual totals.
	c.CostKind = domain.CostKindActual
	if v := r.text(domain.FieldCostKind); v != "" {
		c.CostKind = domain.CostKind(enumText(v))
		if !c.CostKind.Valid() {
			r.add(domain.ProblemValueInvalid, domain.FieldCostKind, v)
		}
	}
}

// previewValues change the values of FOCUS 1.0-preview into the values of FOCUS 1.0.
var previewValues = map[domain.BillingField]map[string]string{
	domain.FieldPricingCategory: {"on_demand": "standard", "commitment_based": "committed"},
}

// enumValue reads an optional field with a fixed list of values. A value that is not in the list gives a warning and
// an empty field, so that the row keeps its cost. ignored reports that warning.
func (r *rowState) enumValue(f domain.BillingField, valid func(string) bool) (value string, ignored bool) {
	v := r.text(f)
	if v == "" {
		return "", false
	}
	e := enumText(v)
	if to, ok := previewValues[f][e]; ok {
		e = to
	}
	if !valid(e) {
		r.add(domain.ProblemValueIgnored, f, v)
		r.rec.MissingFields = append(r.rec.MissingFields, f)
		return "", true
	}
	return e, false
}

func (r *rowState) tags() {
	text := r.text(domain.FieldTags)
	tags, err := parseTagText(text)
	if err != nil {
		r.add(domain.ProblemValueIgnored, domain.FieldTags, text)
		tags = nil
	}
	for _, tc := range r.n.tagColumns {
		if v := strings.TrimSpace(r.values[tc.index]); v != "" {
			tags = append(tags, rawTag{tc.key, r.values[tc.index]})
		}
	}
	normalized, raw, merged, err := normalizeTags(tags, r.n.tagRules)
	if err != nil {
		r.add(domain.ProblemValueIgnored, domain.FieldTags, text)
		r.rec.Tags, r.rec.TagsRaw = map[string]string{}, map[string]string{}
		return
	}
	r.rec.Tags, r.rec.TagsRaw = normalized, raw
	if merged {
		r.add(domain.ProblemTagKeysMerged, domain.FieldTags, text)
	}
}

// billingPeriod sets the first day of the invoice month. With no value it
// is the calendar month of the charge date.
func (r *rowState) billingPeriod() {
	c := r.rec
	if c.ChargeDate.IsZero() {
		return
	}
	d := c.ChargeDate
	if v := r.text(domain.FieldBillingPeriodStart); v != "" {
		bv, ok := r.n.dates[domain.FieldBillingPeriodStart].parse(v, r.loc)
		if !ok {
			r.add(domain.ProblemDateInvalid, domain.FieldBillingPeriodStart, v)
			return
		}
		d = bv.date
	}
	t := d.Time()
	c.BillingPeriodStart = domain.NewDate(t.Year(), t.Month(), 1)
}

// spread divides a charge that is longer than one charge date into daily
// parts. The parts follow the hours of each day in the source time zone
// (section 5.3.4, rule 3).
// A purchase with no effective cost stays on its charge date (rule 4).
func (r *rowState) spread() {
	c := r.rec
	c.LastChargeDate = c.ChargeDate
	if c.ChargeCategory == domain.ChargeCategoryPurchase && slices.Contains(c.MissingFields, domain.FieldEffectiveCost) {
		return
	}
	last := domain.DateOf(c.ChargePeriodEnd.Add(-time.Nanosecond).In(r.loc))
	if last.Compare(c.ChargeDate) <= 0 {
		return
	}
	c.LastChargeDate = last
	var days []domain.Date
	var weights []int64
	for d := c.ChargeDate; d.Compare(last) <= 0; d = d.AddDays(1) {
		from := maxTime(c.ChargePeriodStart, d.Midnight(r.loc))
		to := minTime(c.ChargePeriodEnd, d.AddDays(1).Midnight(r.loc))
		days = append(days, d)
		weights = append(weights, int64(to.Sub(from)/time.Second))
	}
	billed := shares(c.BilledCost, weights)
	effective := shares(c.EffectiveCost, weights)
	var list, quantity []domain.Decimal
	if c.ListCost != nil {
		list = shares(*c.ListCost, weights)
	}
	if c.ConsumedQuantity != nil {
		quantity = shares(*c.ConsumedQuantity, weights)
	}
	c.Spread = make([]storage.DayPart, len(days))
	for i, d := range days {
		p := storage.DayPart{Date: d, BilledCost: billed[i], EffectiveCost: effective[i]}
		if list != nil {
			p.ListCost = &list[i]
		}
		if quantity != nil {
			p.ConsumedQuantity = &quantity[i]
		}
		c.Spread[i] = p
	}
	if c.ChargePeriodEnd.Sub(c.ChargePeriodStart) <= 24*time.Hour {
		r.issues = append(r.issues, issue{code: domain.ProblemChargePeriodSplit, field: domain.FieldChargePeriodEnd, detail: r.rec.SourceTimeZone})
		return
	}
	r.add(domain.ProblemChargePeriodSpread, domain.FieldChargePeriodEnd, "")
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

const keySeparator = "\x1f"

// setKeys sets the row key, the occurrence number, and the row fingerprint
// (section 5.1.7).
func (n *normalizer) setKeys(c *storage.Record) {
	base := naturalKey(c)
	if c.LineItemID != "" {
		base = strings.Join([]string{"line", c.Provider, c.BillingAccountID, instantText(c.ChargePeriodStart), c.LineItemID}, keySeparator)
	}
	h := sha256.Sum256([]byte(base))
	n.occurrences[h]++
	c.Occurrence = n.occurrences[h]
	c.RowKey = hashText(base + keySeparator + strconv.Itoa(c.Occurrence))
	c.RowFingerprint = hashText(c.RowKey + keySeparator + c.BilledCost.String() + keySeparator + c.EffectiveCost.String())
}

func naturalKey(c *storage.Record) string {
	tags := make([]string, 0, len(c.Tags))
	for k, v := range c.Tags {
		tags = append(tags, k+"="+v)
	}
	slices.Sort(tags)
	return strings.Join([]string{
		"natural", c.Provider, c.BillingAccountID, c.SubAccountID,
		instantText(c.ChargePeriodStart), instantText(c.ChargePeriodEnd),
		c.ServiceName, c.SkuID, c.SkuPriceID, string(c.PricingCategory), string(c.ChargeCategory), string(c.ChargeFrequency),
		string(c.CostKind), c.ResourceID, c.RegionID, c.ConsumedUnit, string(c.Currency), strings.Join(tags, "\x1e"),
	}, keySeparator)
}

func instantText(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func hashText(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
