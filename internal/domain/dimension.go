package domain

import (
	"fmt"
	"slices"
	"strings"
)

// Dimension is a field that results can group by and scopes can filter on
// (section 5.3.3 rule 4). A tag key is the dimension "tag:<key>".
type Dimension string

const (
	DimensionProvider        Dimension = "provider"
	DimensionBillingAccount  Dimension = "billing_account"
	DimensionSubAccount      Dimension = "sub_account"
	DimensionServiceCategory Dimension = "service_category"
	DimensionService         Dimension = "service"
	DimensionResource        Dimension = "resource"
	DimensionRegion          Dimension = "region"
	DimensionSKU             Dimension = "sku"
	DimensionChargeCategory  Dimension = "charge_category"
	DimensionChargeFrequency Dimension = "charge_frequency"
	DimensionPricingCategory Dimension = "pricing_category"
)

// TagDimensionPrefix starts each tag dimension, for example "tag:env".
const TagDimensionPrefix = "tag:"

// FixedDimensions returns the dimensions that are not tag keys, in menu order.
func FixedDimensions() []Dimension {
	return []Dimension{
		DimensionProvider, DimensionBillingAccount, DimensionSubAccount,
		DimensionServiceCategory, DimensionService, DimensionResource, DimensionRegion, DimensionSKU,
		DimensionChargeCategory, DimensionChargeFrequency, DimensionPricingCategory,
	}
}

// DimensionPattern matches the form of a dimension. Validate also checks that a tag key is normalized.
const DimensionPattern = `^(provider|billing_account|sub_account|service_category|service|resource|region|sku|charge_category|charge_frequency|pricing_category|tag:.+)$`

// TagDimension returns the dimension for a normalized tag key.
func TagDimension(key string) Dimension { return Dimension(TagDimensionPrefix + key) }

// TagKey returns the tag key of a tag dimension, and false for other dimensions.
func (d Dimension) TagKey() (string, bool) {
	return strings.CutPrefix(string(d), TagDimensionPrefix)
}

// Validate reports why a dimension is not valid.
func (d Dimension) Validate() error {
	key, isTag := d.TagKey()
	if !isTag {
		if slices.Contains(FixedDimensions(), d) {
			return nil
		}
		return fmt.Errorf("%q is not a dimension: use one of %v, or \"tag:<key>\"", d, FixedDimensions())
	}
	if key == "" {
		return fmt.Errorf("dimension %q has no tag key: add the key after \"tag:\", for example \"tag:env\"", d)
	}
	if key != strings.ToLower(strings.TrimSpace(key)) {
		return fmt.Errorf("tag key %q is not normalized: use lowercase with no space at the start or the end", key)
	}
	return nil
}
