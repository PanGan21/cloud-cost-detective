package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// FieldMapping gives the value of one billing field: one source column, two
// or more joined columns, a constant, or for tags a column name prefix.
type FieldMapping struct {
	Field        BillingField      `json:"field"`
	Columns      []string          `json:"columns,omitempty" doc:"The source columns. Two or more columns are joined with the separator."`
	Separator    string            `json:"separator,omitempty" doc:"The text between joined columns."`
	Constant     string            `json:"constant,omitempty" doc:"One value for all rows, for example the currency when the file has no currency column."`
	DateFormat   string            `json:"date_format,omitempty" doc:"The strptime format of a date field, for example \"%d/%m/%Y\". Empty reads ISO 8601."`
	ColumnPrefix string            `json:"column_prefix,omitempty" doc:"Only for Tags: each column whose name starts with this prefix holds one tag, for example \"label_team\" with the prefix \"label_\". Without it, columns with the prefix \"tag:\" are tags."`
	Values       map[string]string `json:"values,omitempty" doc:"Only with source columns: changes each source value into another value, for example \"Tax\" into \"tax\". A source value that is not in the list is empty."`
}

// Mapping maps the columns of a source file to the generic billing format
// (section 5.1.3), the metrics format (section 5.1.8), or the inventory format (section 5.1.9).
type Mapping struct {
	Kind             ImportKind        `json:"kind,omitempty" doc:"The format that the mapping reads. Empty is billing."`
	Fields           []FieldMapping    `json:"fields"`
	SourceTimeZone   string            `json:"source_time_zone" doc:"The IANA time zone of the source, for example \"UTC\" or \"America/Los_Angeles\"."`
	TagAliases       map[string]string `json:"tag_aliases,omitempty" doc:"Tag key aliases, for example environment to env."`
	RemoveTagPrefix  string            `json:"remove_tag_prefix,omitempty" doc:"One more prefix that ingestion deletes from tag keys, for example user_."`
	DecimalSeparator string            `json:"decimal_separator,omitempty" enum:"point,comma" doc:"The decimal separator of the amounts. comma reads \"5,41\" as 5.41. Empty is point."`
	TaxServiceName   string            `json:"tax_service_name,omitempty" doc:"The service name of each row with the charge category tax, for example \"Tax\". Empty keeps the service name of the file."`
}

// Decimal separators of a mapping. An empty separator is a point.
const (
	DecimalPoint = "point"
	DecimalComma = "comma"
)

// ImportKind returns the kind of the mapping. An empty kind is billing, so that older profiles stay valid.
func (m Mapping) ImportKind() ImportKind {
	if m.Kind == "" {
		return KindBilling
	}
	return m.Kind
}

// Validate reports the first reason why the mapping cannot read a file.
func (m Mapping) Validate() error {
	kind := m.ImportKind()
	if !kind.Valid() {
		return fmt.Errorf("%q is not a file type: use billing, metrics, or inventory", m.Kind)
	}
	if err := ValidateTimeZone(m.SourceTimeZone); err != nil {
		return err
	}
	if m.DecimalSeparator != "" && m.DecimalSeparator != DecimalPoint && m.DecimalSeparator != DecimalComma {
		return fmt.Errorf("%q is not a decimal separator: use \"point\" or \"comma\"", m.DecimalSeparator)
	}
	mapped := make(map[BillingField]bool, len(m.Fields))
	for _, f := range m.Fields {
		if err := f.validate(kind); err != nil {
			return err
		}
		if mapped[f.Field] {
			return fmt.Errorf("field %s is mapped two times: keep one mapping for it", f.Field)
		}
		mapped[f.Field] = true
	}
	for _, f := range FieldsOf(kind) {
		if f.RequiredIn(kind) && !mapped[f] {
			return fmt.Errorf("field %s has no mapping: choose the column that holds it", f)
		}
	}
	return nil
}

func (f FieldMapping) validate(kind ImportKind) error {
	if !slices.Contains(FieldsOf(kind), f.Field) {
		return fmt.Errorf("%q is not a field of the %s format", f.Field, kind)
	}
	if len(f.Values) > 0 && len(f.Columns) == 0 {
		return fmt.Errorf("field %s has a list of values but no source column: choose the column whose values the list changes", f.Field)
	}
	if f.ColumnPrefix != "" {
		if strings.TrimSpace(f.ColumnPrefix) == "" {
			return fmt.Errorf("field %s has a blank column prefix: type the start of the tag column names, for example label_", f.Field)
		}
		if f.Field != FieldTags {
			return fmt.Errorf("field %s cannot read a column prefix: only Tags can", f.Field)
		}
		if len(f.Columns) > 0 || f.Constant != "" {
			return fmt.Errorf("field %s needs either source columns or a column prefix, not both", f.Field)
		}
		return nil
	}
	if (len(f.Columns) == 0) == (f.Constant == "") {
		return fmt.Errorf("field %s needs either source columns or a constant, not both and not neither", f.Field)
	}
	for _, c := range f.Columns {
		if c == "" {
			return fmt.Errorf("field %s has an empty column name", f.Field)
		}
	}
	return nil
}

// ValidateTimeZone checks that name is an IANA time zone. It rejects the
// empty name and "Local", which time.LoadLocation accepts.
func ValidateTimeZone(name string) error {
	if name != "" && name != "Local" {
		if _, err := time.LoadLocation(name); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%q is not a time zone: use an IANA name, for example \"UTC\" or \"America/Los_Angeles\"", name)
}
