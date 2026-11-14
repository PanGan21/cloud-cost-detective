package azurecostapi

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// header is the header of a file of the generic billing format (section 5.12.11, "Data of a quick start").
var header = []string{
	"ChargePeriodStart", "ChargePeriodEnd", "BilledCost", "EffectiveCost", "BillingCurrency", "ServiceName",
	"SubAccountId", "ProviderName", "BillingAccountId", "ChargeCategory", "BillingPeriodStart", "x_CostKind",
}

// providerName is the ProviderName of the Azure FOCUS export.
const providerName = "Microsoft"

// total is one day, service, and subscription with the amounts of the two query types. An amount that a type does
// not have is empty.
type total struct {
	row
	billed, effective string
}

// join joins the rows of the two query types on the day, the service, the subscription, and the currency. It fails
// when one type has the same key two times, because the connector adds no amounts.
func join(actual, amortized []row) ([]*total, error) {
	byKey := map[string]*total{}
	var out []*total
	add := func(r row, amount func(*total) *string) error {
		k := strings.Join([]string{r.day.Format("20060102"), r.service, r.subscription, r.money}, "\x00")
		t, ok := byKey[k]
		if !ok {
			t = &total{row: r}
			byKey[k] = t
			out = append(out, t)
		}
		if p := amount(t); *p == "" {
			*p = r.amount
			return nil
		}
		return errNotQuery
	}
	for _, r := range actual {
		if err := add(r, func(t *total) *string { return &t.billed }); err != nil {
			return nil, err
		}
	}
	for _, r := range amortized {
		if err := add(r, func(t *total) *string { return &t.effective }); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b *total) int {
		return cmp.Or(a.day.Compare(b.day), cmp.Compare(a.subscription, b.subscription), cmp.Compare(a.service, b.service), cmp.Compare(a.money, b.money))
	})
	return out, nil
}

// record is the CSV row of a total. account is the BillingAccountId.
func (t *total) record(account string) []string {
	billed, effective := or0(t.billed), or0(t.effective)
	category := "usage"
	if negative(billed) || (zero(billed) && negative(effective)) {
		category = "credit"
	}
	day := t.day.Format("2006-01-02")
	return []string{
		day, t.day.AddDate(0, 0, 1).Format("2006-01-02"), billed, effective, t.money, t.service, t.subscription,
		providerName, account, category, t.day.AddDate(0, 0, 1-t.day.Day()).Format("2006-01-02"), "actual",
	}
}

func or0(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

func negative(s string) bool {
	var d domain.Decimal
	_, _, err := d.SetString(s)
	return err == nil && d.Sign() < 0
}

func zero(s string) bool {
	var d domain.Decimal
	_, _, err := d.SetString(s)
	return err == nil && d.IsZero()
}

// plain is the text of a JSON number with no exponent. A number with no exponent keeps its digits.
func plain(n json.Number) (string, error) {
	s := n.String()
	if !strings.ContainsAny(s, "eE") {
		return s, nil
	}
	var d domain.Decimal
	if _, _, err := d.SetString(s); err != nil {
		return "", errNotQuery
	}
	return d.Text('f'), nil
}
