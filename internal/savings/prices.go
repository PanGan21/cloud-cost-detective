package savings

import (
	"fmt"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Price is a unit price that the user entered (section 5.5, user prices).
type Price struct {
	ID        string
	Provider  string
	SKUOrType string
	// Region is empty for a price that applies to all regions.
	Region    string
	Unit      string
	Amount    domain.Money
	Note      string
	CreatedAt time.Time
}

// PriceQuery is what a price must match: the resource of a finding and the type that the user named.
type PriceQuery struct {
	Provider  string
	SKUOrType string
	Region    string
	Unit      string
	Currency  domain.Currency
}

// sameUnit compares units after it removes the spaces at the ends and changes both to lowercase.
func sameUnit(a, b string) bool {
	return strings.ToLower(strings.TrimSpace(a)) == strings.ToLower(strings.TrimSpace(b))
}

// MatchPrice returns the user price that applies to the query. A price with
// the region wins over a price with no region. With no match, note says why
// in plain words when a price in another currency exists.
func MatchPrice(prices []Price, q PriceQuery) (match Price, ok bool, note string) {
	for _, p := range prices {
		if p.Provider != q.Provider || p.SKUOrType != q.SKUOrType || !sameUnit(p.Unit, q.Unit) {
			continue
		}
		if p.Region != "" && p.Region != q.Region {
			continue
		}
		if p.Amount.Currency != q.Currency {
			note = fmt.Sprintf("Your price for %s is in %s. This cost is in %s.", q.SKUOrType, p.Amount.Currency, q.Currency)
			continue
		}
		if !ok || (match.Region == "" && p.Region != "") {
			match, ok = p, true
		}
	}
	if ok {
		note = ""
	}
	return match, ok, note
}

// SameKey reports whether two prices have the same provider, SKU or type,
// region, unit, and currency. Two such prices are not allowed.
func SameKey(a, b Price) bool {
	return a.Provider == b.Provider && a.SKUOrType == b.SKUOrType && a.Region == b.Region && sameUnit(a.Unit, b.Unit) &&
		a.Amount.Currency == b.Amount.Currency
}

// ValidatePrice checks the fields of a price.
func ValidatePrice(p Price) error {
	for _, f := range []struct{ name, value string }{{"provider", p.Provider}, {"sku_or_type", p.SKUOrType}, {"unit", p.Unit}} {
		if strings.TrimSpace(f.value) == "" {
			return domain.Errorf(domain.KindInvalid, "Type a value for "+f.name+".", "A price needs a %s.", f.name)
		}
	}
	if !p.Amount.Currency.Known() {
		return domain.Errorf(domain.KindInvalid, "Use an ISO 4217 code, for example USD.", "The currency is not an ISO 4217 code.")
	}
	if p.Amount.Amount.Sign() <= 0 {
		return domain.Errorf(domain.KindInvalid, "Use an amount more than 0.", "The amount of a price must be more than 0.")
	}
	return nil
}
