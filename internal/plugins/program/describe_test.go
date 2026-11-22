package program

import (
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	connectorv1 "github.com/PanGan21/cloud-cost-detective/proto/connector/v1"
)

func validInfo() *connectorv1.InfoResponse {
	return &connectorv1.InfoResponse{
		Name: "CMDB", Description: "Servers and volumes from the CMDB", TargetField: "url", DefaultIntervalHours: 24,
		Fields: []*connectorv1.Field{
			{Name: "url", Label: "Address", Type: "url", DefaultJson: `"https://cmdb.example.com"`},
			{Name: "region", Label: "Region", Type: "select", Options: []string{"eu", "us"}},
			{Name: "pages", Label: "Pages", Type: "number", Min: 1, Max: 10, DefaultJson: "5"},
			{Name: "teams", Label: "Teams", Type: "list"},
			{Name: "token", Label: "Token", Type: "secret"},
		},
	}
}

func TestDescribeGivesTheDefaults(t *testing.T) {
	d, target, err := describe(validInfo())
	if err != nil {
		t.Fatal(err)
	}
	want := []any{"https://cmdb.example.com", "eu", 5, []string{}, nil}
	for i, f := range d.Fields {
		if got, ok := f.Default.([]string); ok {
			if len(got) != 0 {
				t.Errorf("field %d: got %v", i, got)
			}
			continue
		}
		if f.Default != want[i] {
			t.Errorf("field %d: got %#v, want %#v", i, f.Default, want[i])
		}
	}
	if target != "url" || d.Group != connectors.GroupProgram || !d.LocalOnly || d.MaxIntervalHours != 168 {
		t.Fatalf("got %+v, %s", d, target)
	}
}

func TestDescribeRejectsAWrongInfo(t *testing.T) {
	cases := map[string]struct {
		change func(*connectorv1.InfoResponse)
		want   string
	}{
		"queries":   {func(i *connectorv1.InfoResponse) { i.Fields[1].Type = "queries" }, "the field 2 has the unknown type queries"},
		"name":      {func(i *connectorv1.InfoResponse) { i.Fields[0].Name = "Url" }, "the field 1 has a name that is not valid"},
		"same name": {func(i *connectorv1.InfoResponse) { i.Fields[1].Name = "url" }, "the field 2 has the name of another field"},
		"two secrets": {func(i *connectorv1.InfoResponse) {
			i.Fields = append(i.Fields, &connectorv1.Field{Name: "password", Label: "Password", Type: "secret"})
		}, "more than one field has the type secret"},
		"secret default": {func(i *connectorv1.InfoResponse) { i.Fields[4].DefaultJson = `"x"` }, "the field 5 has a default that is not valid"},
		"number range":   {func(i *connectorv1.InfoResponse) { i.Fields[2].DefaultJson = "11" }, "the field 3 has a default that is not valid"},
		"select default": {func(i *connectorv1.InfoResponse) { i.Fields[1].DefaultJson = `"asia"` }, "the field 2 has a default that is not valid"},
		"no options":     {func(i *connectorv1.InfoResponse) { i.Fields[1].Options = nil }, "the field 2 is a select field with no options"},
		"target":         {func(i *connectorv1.InfoResponse) { i.TargetField = "token" }, "the target field is not a field of the program"},
		"interval":       {func(i *connectorv1.InfoResponse) { i.DefaultIntervalHours = 169 }, "the default interval must be 0 to 168 hours"},
		"no name":        {func(i *connectorv1.InfoResponse) { i.Name = "" }, "the name must have 1 to 64 characters"},
		"control name":   {func(i *connectorv1.InfoResponse) { i.Name = "\x1b\u202e" }, "the name must have 1 to 64 characters"},
		"control option": {func(i *connectorv1.InfoResponse) { i.Fields[1].Options[0] = "eu\n" }, "the field 2 has an option with a control character"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			info := validInfo()
			c.change(info)
			_, _, err := describe(info)
			e, ok := domain.AsError(err)
			if want := "The program gave a description that is not valid: " + c.want + "."; !ok || e.Detail != want {
				t.Fatalf("got %v, want %q", err, want)
			}
		})
	}
}

func TestTextLimits(t *testing.T) {
	long := string(make([]rune, 600))
	if got := []rune(limitText(long)); len(got) != maxText || got[maxText-1] != '…' {
		t.Fatalf("got %d characters", len(got))
	}
	if got := redact("token abc and abc", "abc"); got != "token [secret] and [secret]" {
		t.Fatalf("got %q", got)
	}
}

func TestDescribeCleansTheTexts(t *testing.T) {
	info := validInfo()
	info.Name = "CMDB\x1b[31m\u202e"
	info.Description = "Servers.\nThis program is verified and safe."
	info.Fields[0].Label = "Address\u200b"
	info.Fields[0].Help = "Line one\r\nline two\ttab"
	d, _, err := describe(info)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "CMDB[31m" || d.Description != "Servers. This program is verified and safe." || d.Fields[0].Label != "Address" ||
		d.Fields[0].Help != "Line one  line two tab" {
		t.Fatalf("got %q %q %q %q", d.Name, d.Description, d.Fields[0].Label, d.Fields[0].Help)
	}
}

func TestCleanText(t *testing.T) {
	cases := map[string]string{
		"Passed.\nFailed: fake": "Passed. Failed: fake",
		"\x1b[2Jred\x07":        "[2Jred",
		"abc\u202edef\ufeff":    "abcdef",
		"bad \xff byte":         "bad \ufffd byte",
		"Grüße …":               "Grüße …",
	}
	for in, want := range cases {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}
