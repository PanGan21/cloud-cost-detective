package mappings

import (
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestBuiltInsParse(t *testing.T) {
	all, err := BuiltIns()
	if err != nil {
		t.Fatal(err)
	}
	// Section 5.1.4: the Google Cloud profile uses America/Los_Angeles, the others UTC (also section 5.1.8).
	want := map[string]string{
		"generic": "UTC", IDSample: "UTC", "aws-cur": "UTC", IDAWSCUR2: "UTC", "google-cloud": "America/Los_Angeles",
		IDGenericMetrics: "UTC", IDGenericInventory: "UTC",
	}
	for _, b := range all {
		if got := b.Profile.Mapping.SourceTimeZone; got != want[b.ID] {
			t.Errorf("%s: got time zone %q, want %q", b.ID, got, want[b.ID])
		}
		delete(want, b.ID)
	}
	if len(want) > 0 {
		t.Fatalf("missing built-in profiles %v", want)
	}
}

func TestFormatThenParseKeepsTheProfile(t *testing.T) {
	all, err := BuiltIns()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		text, err := Format(b.Profile)
		if err != nil {
			t.Fatal(err)
		}
		back, err := Parse(text)
		if err != nil {
			t.Fatalf("%s: %v\n%s", b.ID, err, text)
		}
		if back.Name != b.Profile.Name || back.Mapping.Kind != b.Profile.Mapping.Kind || len(back.Mapping.Fields) != len(b.Profile.Mapping.Fields) ||
			len(back.Mapping.TagAliases) != len(b.Profile.Mapping.TagAliases) || back.Mapping.RemoveTagPrefix != b.Profile.Mapping.RemoveTagPrefix {
			t.Fatalf("%s: got %+v", b.ID, back)
		}
	}
}

func TestBuiltInKinds(t *testing.T) {
	all, err := BuiltIns()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		want := domain.KindBilling
		switch b.ID {
		case IDGenericMetrics:
			want = domain.KindMetrics
		case IDGenericInventory:
			want = domain.KindInventory
		}
		if got := b.Profile.Mapping.ImportKind(); got != want {
			t.Errorf("%s: got kind %s, want %s", b.ID, got, want)
		}
	}
}

func TestParseRejectsBadProfiles(t *testing.T) {
	for name, text := range map[string]string{
		"empty":                    "",
		"no name":                  "source_time_zone: UTC\nfields: []\n",
		"unknown key":              "name: x\nsource_time_zone: UTC\ncolour: red\n",
		"bad time zone":            "name: x\nsource_time_zone: Mars/Base\nfields: []\n",
		"no cost column":           "name: x\nsource_time_zone: UTC\nfields:\n  - field: ChargePeriodStart\n    columns: [d]\n",
		"bad kind":                 "name: x\nkind: logs\nsource_time_zone: UTC\nfields: []\n",
		"billing field in metrics": "name: x\nkind: metrics\nsource_time_zone: UTC\nfields:\n  - field: BilledCost\n    columns: [c]\n",
	} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := Parse([]byte("name: x\nsource_time_zone: UTC\nfields: [")); err == nil || !strings.Contains(err.Error(), "read mapping profile") {
		t.Errorf("got %v", err)
	}
}

func TestTagColumnPrefixSurvivesYAML(t *testing.T) {
	text := "name: x\nsource_time_zone: UTC\nfields:\n" +
		"  - field: ChargePeriodStart\n    columns: [d]\n  - field: BilledCost\n    columns: [c]\n" +
		"  - field: BillingCurrency\n    constant: USD\n  - field: ServiceName\n    columns: [s]\n" +
		"  - field: Tags\n    column_prefix: label_\n"
	p, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Format(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Mapping.Fields[4].ColumnPrefix; got != "label_" {
		t.Fatalf("got prefix %q\n%s", got, out)
	}
}

func TestDecimalSeparatorSurvivesYAML(t *testing.T) {
	text := "name: x\nsource_time_zone: UTC\ndecimal_separator: comma\nfields:\n" +
		"  - field: ChargePeriodStart\n    columns: [d]\n  - field: BilledCost\n    columns: [c]\n" +
		"  - field: BillingCurrency\n    constant: EUR\n  - field: ServiceName\n    columns: [s]\n"
	p, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Format(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if back.Mapping.DecimalSeparator != "comma" {
		t.Fatalf("got %q\n%s", back.Mapping.DecimalSeparator, out)
	}
	if _, err := Parse([]byte(strings.Replace(text, "comma", "dot", 1))); err == nil || !strings.Contains(err.Error(), "decimal separator") {
		t.Fatalf("got %v, want an error about the decimal separator", err)
	}
}

func TestValuesAndTaxServiceSurviveYAML(t *testing.T) {
	text := "name: x\nsource_time_zone: UTC\ntax_service_name: Tax\nfields:\n" +
		"  - field: ChargePeriodStart\n    columns: [d]\n  - field: BilledCost\n    columns: [c]\n" +
		"  - field: BillingCurrency\n    constant: EUR\n  - field: ServiceName\n    columns: [s]\n" +
		"  - field: ChargeCategory\n    columns: [type]\n    values:\n      Tax: tax\n      Usage: usage\n"
	p, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Format(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if back.Mapping.TaxServiceName != "Tax" || back.Mapping.Fields[4].Values["Tax"] != "tax" || len(back.Mapping.Fields[4].Values) != 2 {
		t.Fatalf("got %+v\n%s", back.Mapping, out)
	}
	if _, err := Parse([]byte(strings.Replace(text, "    columns: [type]\n", "    constant: usage\n", 1))); err == nil {
		t.Error("a list of values with a constant must fail")
	}
}
