package mappings

import (
	"strings"
	"testing"
)

func TestBuiltInsParse(t *testing.T) {
	all, err := BuiltIns()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, b := range all {
		ids[b.ID] = true
		if b.Profile.Mapping.SourceTimeZone != "UTC" {
			t.Errorf("%s: got time zone %q, want UTC", b.ID, b.Profile.Mapping.SourceTimeZone)
		}
	}
	if !ids["generic"] || !ids[IDSample] {
		t.Fatalf("got %v", ids)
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
		if back.Name != b.Profile.Name || len(back.Mapping.Fields) != len(b.Profile.Mapping.Fields) ||
			len(back.Mapping.TagAliases) != len(b.Profile.Mapping.TagAliases) {
			t.Fatalf("%s: got %+v", b.ID, back)
		}
	}
}

func TestParseRejectsBadProfiles(t *testing.T) {
	for name, text := range map[string]string{
		"empty":          "",
		"no name":        "source_time_zone: UTC\nfields: []\n",
		"unknown key":    "name: x\nsource_time_zone: UTC\ncolour: red\n",
		"bad time zone":  "name: x\nsource_time_zone: Mars/Base\nfields: []\n",
		"no cost column": "name: x\nsource_time_zone: UTC\nfields:\n  - field: ChargePeriodStart\n    columns: [d]\n",
	} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := Parse([]byte("name: x\nsource_time_zone: UTC\nfields: [")); err == nil || !strings.Contains(err.Error(), "read mapping profile") {
		t.Errorf("got %v", err)
	}
}
