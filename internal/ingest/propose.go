package ingest

import (
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// headerNames lists, for each field, the normalized column names that hold
// it, best first. A normalized name has only lowercase letters and digits.
type headerName struct {
	field domain.BillingField
	names []string
}

var headerNames = []headerName{
	{domain.FieldChargePeriodStart, []string{"chargeperiodstart", "usagestartdate", "lineitemusagestartdate", "usagestarttime", "usagedate", "chargedate", "date", "day", "starttime"}},
	{domain.FieldChargePeriodEnd, []string{"chargeperiodend", "usageenddate", "lineitemusageenddate", "usageendtime", "enddate", "endtime"}},
	{domain.FieldBilledCost, []string{"billedcost", "cost", "unblendedcost", "lineitemunblendedcost", "costinbillingcurrency", "pretaxcost", "amount", "totalcost", "charge"}},
	{domain.FieldEffectiveCost, []string{"effectivecost", "amortizedcost", "netamortizedcost"}},
	{domain.FieldListCost, []string{"listcost", "publicondemandcost", "pricingpublicondemandcost", "lineitempublicondemandcost"}},
	{domain.FieldBillingCurrency, []string{"billingcurrency", "currency", "currencycode", "lineitemcurrencycode", "billingcurrencycode"}},
	{domain.FieldServiceName, []string{"servicename", "service", "productname", "productproductname", "product", "metercategory", "servicedescription"}},
	{domain.FieldServiceCategory, []string{"servicecategory"}},
	{domain.FieldProviderName, []string{"providername", "provider", "cloudprovider", "cloud"}},
	{domain.FieldBillingAccountID, []string{"billingaccountid", "payeraccountid", "billpayeraccountid", "billingaccount", "accountid"}},
	{domain.FieldSubAccountID, []string{"subaccountid", "linkedaccountid", "usageaccountid", "lineitemusageaccountid", "projectid", "subscriptionid", "project"}},
	{domain.FieldResourceID, []string{"resourceid", "lineitemresourceid", "resource", "instanceid"}},
	{domain.FieldResourceName, []string{"resourcename"}},
	{domain.FieldRegionID, []string{"regionid", "region", "productregion", "locationregion", "location"}},
	{domain.FieldSkuID, []string{"skuid", "sku", "productsku", "meterid", "skudescription"}},
	{domain.FieldSkuPriceID, []string{"skupriceid", "usagetype", "lineitemusagetype"}},
	{domain.FieldPricingCategory, []string{"pricingcategory"}},
	{domain.FieldConsumedQuantity, []string{"consumedquantity", "usagequantity", "lineitemusageamount", "usageamount", "quantity"}},
	{domain.FieldConsumedUnit, []string{"consumedunit", "pricingunit", "usageunit", "unitofmeasure", "unit"}},
	{domain.FieldChargeCategory, []string{"chargecategory", "chargetype"}},
	{domain.FieldChargeFrequency, []string{"chargefrequency"}},
	{domain.FieldBillingPeriodStart, []string{"billingperiodstart", "billbillingperiodstartdate", "invoicemonth"}},
	{domain.FieldTags, []string{"tags", "resourcetags", "labels"}},
	{domain.FieldLineItemID, []string{"xlineitemid", "lineitemid", "identitylineitemid", "lineid"}},
	{domain.FieldCostKind, []string{"xcostkind", "costkind"}},
	{domain.FieldSourceTimeZone, []string{"xsourcetimezone", "sourcetimezone", "timezone"}},
}

// observationHeaderNames lists the header names of the metrics and the inventory fields, like headerNames.
var observationHeaderNames = map[domain.ImportKind][]headerName{
	domain.KindMetrics: {
		{domain.FieldResourceID, []string{"resourceid", "resource", "instance", "alias"}},
		{domain.FieldTimestamp, []string{"timestamp", "time", "ts", "datetime"}},
		{domain.FieldMetricName, []string{"metricname", "metric", "name"}},
		{domain.FieldValue, []string{"value"}},
		{domain.FieldUnit, []string{"unit"}},
		{domain.FieldLabels, []string{"labels", "tags"}},
	},
	domain.KindInventory: {
		{domain.FieldResourceID, []string{"resourceid", "resource", "alias"}},
		{domain.FieldResourceType, []string{"resourcetype", "type"}},
		{domain.FieldObservedAt, []string{"observedat", "observed", "timestamp", "date"}},
		{domain.FieldState, []string{"state", "status"}},
		{domain.FieldAttachedTo, []string{"attachedto", "attachment"}},
		{domain.FieldSize, []string{"size"}},
		{domain.FieldSizeUnit, []string{"sizeunit"}},
		{domain.FieldInstanceType, []string{"instancetype"}},
		{domain.FieldRetentionDays, []string{"retentiondays", "retention"}},
		{domain.FieldLabels, []string{"labels", "tags"}},
	},
}

// headerNamesOf returns the header names of the fields of a kind.
func headerNamesOf(kind domain.ImportKind) []headerName {
	if names, ok := observationHeaderNames[kind]; ok {
		return names
	}
	return headerNames
}

func normalizeHeader(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// tagPrefixes are the usual prefixes of columns that hold one tag each, for
// example "tag:env" or the "label_env" of a Google Cloud export.
var tagPrefixes = []string{tagColumnPrefix, "label_"}

// tagPrefixIn returns the first tag prefix that starts a column name, or "".
func tagPrefixIn(columns []string) string {
	for _, p := range tagPrefixes {
		for _, c := range columns {
			if len(c) > len(p) && strings.EqualFold(c[:len(p)], p) {
				return p
			}
		}
	}
	return ""
}

// proposeFromHeader matches each field of the kind to a column by its name.
// It uses each column once. The time zone is UTC, the default of the generic profiles.
func proposeFromHeader(columns []string, kind domain.ImportKind) domain.Mapping {
	prefix := ""
	if kind == domain.KindBilling {
		prefix = tagPrefixIn(columns)
	}
	byName := map[string]string{}
	for _, c := range columns {
		if prefix != "" && len(c) > len(prefix) && strings.EqualFold(c[:len(prefix)], prefix) {
			continue
		}
		n := normalizeHeader(c)
		if _, ok := byName[n]; !ok {
			byName[n] = c
		}
	}
	used := map[string]bool{}
	m := domain.Mapping{SourceTimeZone: "UTC", Fields: []domain.FieldMapping{}}
	if kind != domain.KindBilling {
		m.Kind = kind
	}
	for _, h := range headerNamesOf(kind) {
		for _, n := range h.names {
			col, ok := byName[n]
			if ok && !used[col] {
				used[col] = true
				m.Fields = append(m.Fields, domain.FieldMapping{Field: h.field, Columns: []string{col}})
				break
			}
		}
	}
	if prefix != "" && !slices.ContainsFunc(m.Fields, func(f domain.FieldMapping) bool { return f.Field == domain.FieldTags }) {
		m.Fields = append(m.Fields, domain.FieldMapping{Field: domain.FieldTags, ColumnPrefix: prefix})
	}
	return m
}

// FitProfile returns the mapping of a profile without the fields whose
// columns the file does not have. It fails if a required field then has no
// mapping.
func FitProfile(m domain.Mapping, columns []string) (domain.Mapping, bool) {
	have := map[string]bool{}
	for _, c := range columns {
		have[c] = true
	}
	out := domain.Mapping{Kind: m.Kind, SourceTimeZone: m.SourceTimeZone, TagAliases: m.TagAliases, RemoveTagPrefix: m.RemoveTagPrefix,
		DecimalSeparator: m.DecimalSeparator, TaxServiceName: m.TaxServiceName, Fields: []domain.FieldMapping{}}
	for _, f := range m.Fields {
		ok := true
		for _, c := range f.Columns {
			ok = ok && have[c]
		}
		if ok {
			out.Fields = append(out.Fields, f)
		}
	}
	return out, out.Validate() == nil
}

// propose returns the saved profile of the kind that maps the most fields of the file.
// If no profile fits, it returns a mapping from the header names (section 5.1, step 4).
// A user profile wins a tie over a built-in profile only if it reads the file
// in another way. A user name for the same mapping tells the user nothing.
func propose(profiles []storage.MappingProfile, columns []string, kind domain.ImportKind) (domain.Mapping, string) {
	var best domain.Mapping
	bestID, bestBuiltIn := "", true
	for _, p := range profiles {
		if p.Mapping.ImportKind() != kind {
			continue
		}
		m, ok := FitProfile(p.Mapping, columns)
		if !ok {
			continue
		}
		tie := len(m.Fields) == len(best.Fields)
		better := bestID == "" || len(m.Fields) > len(best.Fields) ||
			(tie && bestBuiltIn && !p.BuiltIn && !sameReading(m, best)) ||
			(tie && !bestBuiltIn && p.BuiltIn && sameReading(m, best))
		if better {
			best, bestID, bestBuiltIn = m, p.ID, p.BuiltIn
		}
	}
	if bestID == "" {
		return proposeFromHeader(columns, kind), ""
	}
	for _, p := range profiles {
		if p.ID == bestID {
			best = withHeaderFallback(best, p.Mapping, columns, kind)
		}
	}
	return best, bestID
}

// sameReading reports whether two fitted mappings read a file the same way.
func sameReading(a, b domain.Mapping) bool {
	if a.SourceTimeZone != b.SourceTimeZone || !maps.Equal(a.TagAliases, b.TagAliases) || a.RemoveTagPrefix != b.RemoveTagPrefix || len(a.Fields) != len(b.Fields) ||
		commaSeparator(a) != commaSeparator(b) || a.TaxServiceName != b.TaxServiceName {
		return false
	}
	for _, f := range a.Fields {
		if !slices.ContainsFunc(b.Fields, func(g domain.FieldMapping) bool { return sameField(f, g) }) {
			return false
		}
	}
	return true
}

func commaSeparator(m domain.Mapping) bool { return m.DecimalSeparator == domain.DecimalComma }

func sameField(a, b domain.FieldMapping) bool {
	return a.Field == b.Field && slices.Equal(a.Columns, b.Columns) && a.Separator == b.Separator &&
		a.Constant == b.Constant && a.DateFormat == b.DateFormat && a.ColumnPrefix == b.ColumnPrefix && maps.Equal(a.Values, b.Values)
}

// withHeaderFallback gives the fields that the profile maps to a column
// that the file does not have the column that the header names propose.
// For example, the Google Cloud profile reads the SKU from sku_id, and a
// file with only sku_description gets that column.
func withHeaderFallback(fitted, profile domain.Mapping, columns []string, kind domain.ImportKind) domain.Mapping {
	has := map[domain.BillingField]bool{}
	used := map[string]bool{}
	for _, f := range fitted.Fields {
		has[f.Field] = true
		for _, c := range f.Columns {
			used[c] = true
		}
	}
	for _, h := range proposeFromHeader(columns, kind).Fields {
		if has[h.Field] || len(h.Columns) != 1 || used[h.Columns[0]] {
			continue
		}
		if slices.ContainsFunc(profile.Fields, func(f domain.FieldMapping) bool { return f.Field == h.Field }) {
			fitted.Fields = append(fitted.Fields, h)
			used[h.Columns[0]] = true
		}
	}
	return fitted
}

// commaAmounts reports whether the amounts of the preview rows use a
// decimal comma. A column shows it when each value is a number with a
// decimal comma. At least one value must also have a part after the comma that
// is not exactly three digits. The mapped cost column decides when the mapping
// has one. Else any column decides, because the header names can be in any
// language. The caller checks only files whose delimiter is not a comma,
// because only these can have a decimal comma without quotes.
func commaAmounts(m domain.Mapping, columns []string, preview [][]string) bool {
	amount := map[domain.ImportKind]domain.BillingField{
		domain.KindBilling: domain.FieldBilledCost, domain.KindMetrics: domain.FieldValue, domain.KindInventory: domain.FieldSize,
	}[m.ImportKind()]
	for _, f := range m.Fields {
		if f.Field == amount && len(f.Columns) == 1 {
			return commaColumn(slices.Index(columns, f.Columns[0]), preview)
		}
	}
	for at := range columns {
		if commaColumn(at, preview) {
			return true
		}
	}
	return false
}

func commaColumn(at int, preview [][]string) bool {
	if at < 0 {
		return false
	}
	comma := false
	for _, row := range preview {
		v := strings.TrimSpace(row[at])
		if v == "" {
			continue
		}
		if !commaAmount.MatchString(v) {
			return false
		}
		comma = comma || decimalCommaPart(v)
	}
	return comma
}

// utcDays reports whether each preview row is one day in UTC. Its start is
// 00:00 with the offset 0, and its end, if the mapping has one, is 24 hours
// later. A file like this counts its days in UTC, also when the profile
// gives another time zone. Then daily totals do not split each row over two
// dates. A value with no offset, or a mapping with a date format, gives no
// proof, so the answer is false.
func utcDays(m domain.Mapping, columns []string, preview [][]string) bool {
	start, end := -1, -1
	for _, f := range m.Fields {
		if len(f.Columns) != 1 || f.DateFormat != "" {
			continue
		}
		switch f.Field {
		case domain.FieldChargePeriodStart:
			start = slices.Index(columns, f.Columns[0])
		case domain.FieldChargePeriodEnd:
			end = slices.Index(columns, f.Columns[0])
		}
	}
	if start < 0 || len(preview) == 0 {
		return false
	}
	for _, row := range preview {
		from, ok := utcMidnight(row[start])
		if !ok {
			return false
		}
		if end < 0 {
			continue
		}
		to, ok := utcMidnight(row[end])
		if !ok || to.Sub(from) != 24*time.Hour {
			return false
		}
	}
	return true
}

// utcMidnight reads a date-time with an offset, for example
// "2026-09-01 00:00:00 UTC", and reports whether it is 00:00 with the offset 0.
func utcMidnight(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutSuffix(s, " UTC"); ok {
		s = rest + "Z"
	}
	for _, l := range zonedLayouts {
		t, err := time.Parse(l, s)
		if err != nil {
			continue
		}
		_, offset := t.Zone()
		return t, offset == 0 && t.Equal(t.Truncate(24*time.Hour))
	}
	return time.Time{}, false
}
