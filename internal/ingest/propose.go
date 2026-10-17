package ingest

import (
	"slices"
	"strings"
	"unicode"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// headerNames lists, for each field, the normalized column names that hold
// it, best first. A normalized name has only lowercase letters and digits.
var headerNames = []struct {
	field domain.BillingField
	names []string
}{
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
	{domain.FieldRegionID, []string{"regionid", "region", "productregion", "location"}},
	{domain.FieldSkuID, []string{"skuid", "sku", "productsku", "meterid"}},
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

func normalizeHeader(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// proposeFromHeader matches each field to a column by its name. Each column
// is used once. The time zone is UTC, the default of the generic profile.
func proposeFromHeader(columns []string) domain.Mapping {
	byName := map[string]string{}
	tagColumns := false
	for _, c := range columns {
		if strings.HasPrefix(strings.ToLower(c), tagColumnPrefix) {
			tagColumns = true
			continue
		}
		n := normalizeHeader(c)
		if _, ok := byName[n]; !ok {
			byName[n] = c
		}
	}
	used := map[string]bool{}
	m := domain.Mapping{SourceTimeZone: "UTC", Fields: []domain.FieldMapping{}}
	for _, h := range headerNames {
		for _, n := range h.names {
			col, ok := byName[n]
			if ok && !used[col] {
				used[col] = true
				m.Fields = append(m.Fields, domain.FieldMapping{Field: h.field, Columns: []string{col}})
				break
			}
		}
	}
	if tagColumns && !slices.ContainsFunc(m.Fields, func(f domain.FieldMapping) bool { return f.Field == domain.FieldTags }) {
		m.Fields = append(m.Fields, domain.FieldMapping{Field: domain.FieldTags, ColumnPrefix: tagColumnPrefix})
	}
	return m
}

// fitProfile returns the mapping of a profile without the fields whose
// columns the file does not have. It fails if a required field then has no
// mapping.
func fitProfile(m domain.Mapping, columns []string) (domain.Mapping, bool) {
	have := map[string]bool{}
	for _, c := range columns {
		have[c] = true
	}
	out := domain.Mapping{SourceTimeZone: m.SourceTimeZone, TagAliases: m.TagAliases, Fields: []domain.FieldMapping{}}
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

// propose returns the saved profile that maps the most fields of the file,
// or a mapping from the header names if no profile fits (section 5.1, step 4).
// Saved user profiles win a tie over built-in profiles.
func propose(profiles []storage.MappingProfile, columns []string) (domain.Mapping, string) {
	var best domain.Mapping
	bestID, bestBuiltIn := "", true
	for _, p := range profiles {
		m, ok := fitProfile(p.Mapping, columns)
		if !ok {
			continue
		}
		better := bestID == "" || len(m.Fields) > len(best.Fields) ||
			(len(m.Fields) == len(best.Fields) && bestBuiltIn && !p.BuiltIn)
		if better {
			best, bestID, bestBuiltIn = m, p.ID, p.BuiltIn
		}
	}
	if bestID == "" {
		return proposeFromHeader(columns), ""
	}
	return best, bestID
}
