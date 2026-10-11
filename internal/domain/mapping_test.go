package domain

import "testing"

func validMapping() Mapping {
	return Mapping{
		SourceTimeZone: "America/Los_Angeles",
		Fields: []FieldMapping{
			{Field: FieldChargePeriodStart, Columns: []string{"usage_date"}, DateFormat: "%Y-%m-%d"},
			{Field: FieldBilledCost, Columns: []string{"cost"}},
			{Field: FieldBillingCurrency, Constant: "USD"},
			{Field: FieldServiceName, Columns: []string{"product", "family"}, Separator: " "},
		},
	}
}

func TestMappingValidate(t *testing.T) {
	if err := validMapping().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Mapping){
		"no time zone":      func(m *Mapping) { m.SourceTimeZone = "" },
		"local time zone":   func(m *Mapping) { m.SourceTimeZone = "Local" },
		"unknown time zone": func(m *Mapping) { m.SourceTimeZone = "Mars/Olympus" },
		"required missing":  func(m *Mapping) { m.Fields = m.Fields[1:] },
		"field two times": func(m *Mapping) {
			m.Fields = append(m.Fields, FieldMapping{Field: FieldBilledCost, Columns: []string{"x"}})
		},
		"unknown field":       func(m *Mapping) { m.Fields = append(m.Fields, FieldMapping{Field: "Cost", Columns: []string{"x"}}) },
		"column and constant": func(m *Mapping) { m.Fields[1].Constant = "1" },
		"no source":           func(m *Mapping) { m.Fields[1].Columns = nil },
		"empty column name":   func(m *Mapping) { m.Fields[1].Columns = []string{""} },
	}
	for name, change := range cases {
		m := validMapping()
		change(&m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: got no error", name)
		}
	}
}
