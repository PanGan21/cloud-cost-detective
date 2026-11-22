package program

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	connectorv1 "github.com/PanGan21/cloud-cost-detective/proto/connector/v1"
)

// maxIntervalHours is the largest interval of a program connection (section 5.11.6).
const maxIntervalHours = 168

var fieldName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// fieldTypes are the field types that a program can use. The type queries is not available.
var fieldTypes = []connectors.FieldType{
	connectors.FieldText, connectors.FieldURL, connectors.FieldPath, connectors.FieldSelect,
	connectors.FieldNumber, connectors.FieldList, connectors.FieldSecret,
}

// describe checks the Info answer of a program and gives the description and the target field (section 5.11.6).
func describe(info *connectorv1.InfoResponse) (connectors.Description, string, error) {
	fail := func(format string, args ...any) (connectors.Description, string, error) {
		return connectors.Description{}, "", domain.Errorf(domain.KindInvalid, "Ask the author of the program.",
			"The program gave a description that is not valid: "+format+".", args...)
	}
	name, description := clean(info.Name), clean(info.Description)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return fail("the name must have 1 to 64 characters")
	}
	if n := utf8.RuneCountInString(description); n < 1 || n > 200 {
		return fail("the description must have 1 to 200 characters")
	}
	if info.DefaultIntervalHours < 0 || info.DefaultIntervalHours > maxIntervalHours {
		return fail("the default interval must be 0 to 168 hours")
	}
	d := connectors.Description{
		Name: name, Description: description, DefaultIntervalHours: int(info.DefaultIntervalHours),
		MaxIntervalHours: maxIntervalHours, LocalOnly: true, Group: connectors.GroupProgram,
	}
	secrets := 0
	for i, f := range info.Fields {
		field, problem := convertField(f)
		if problem == "" && slices.ContainsFunc(d.Fields, func(o connectors.Field) bool { return o.Name == f.Name }) {
			problem = "has the name of another field"
		}
		if problem != "" {
			return fail("the field %d %s", i+1, problem)
		}
		if field.Type == connectors.FieldSecret {
			if secrets++; secrets > 1 {
				return fail("more than one field has the type secret")
			}
		}
		d.Fields = append(d.Fields, field)
	}
	if t := info.TargetField; t != "" && !slices.ContainsFunc(d.Fields, func(f connectors.Field) bool {
		return f.Name == t && f.Type != connectors.FieldSecret
	}) {
		return fail("the target field is not a field of the program")
	}
	return d, info.TargetField, nil
}

// convertField gives the field of the core, or the problem of the field, for example "has the unknown type queries".
func convertField(f *connectorv1.Field) (connectors.Field, string) {
	t := connectors.FieldType(f.Type)
	if !slices.Contains(fieldTypes, t) {
		return connectors.Field{}, "has the unknown type " + limitText(clean(f.Type))
	}
	if !fieldName.MatchString(f.Name) || len(f.Name) > 64 {
		return connectors.Field{}, "has a name that is not valid"
	}
	label := clean(f.Label)
	if label == "" {
		return connectors.Field{}, "has no label"
	}
	if slices.ContainsFunc(f.Options, func(o string) bool { return clean(o) != o }) {
		return connectors.Field{}, "has an option with a control character"
	}
	field := connectors.Field{
		Name: f.Name, Label: label, Type: t, Help: clean(f.Help), Required: f.Required, Options: f.Options,
		Min: int(f.Min), Max: int(f.Max),
	}
	if t == connectors.FieldSelect && len(f.Options) == 0 {
		return connectors.Field{}, "is a select field with no options"
	}
	if t == connectors.FieldNumber && f.Min > f.Max {
		return connectors.Field{}, "has a range that is not valid"
	}
	def, ok := fieldDefault(field, f.DefaultJson)
	if !ok {
		return connectors.Field{}, "has a default that is not valid"
	}
	field.Default = def
	return field, ""
}

// fieldDefault decodes the default of a field. An empty default gives the empty value of the type: the first
// option of a select field, and the minimum of a number field. A secret field has no default.
func fieldDefault(f connectors.Field, raw string) (any, bool) {
	if f.Type == connectors.FieldSecret {
		return nil, raw == ""
	}
	switch f.Type {
	case connectors.FieldList:
		list := []string{}
		if raw != "" && (json.Unmarshal([]byte(raw), &list) != nil || list == nil) {
			return nil, false
		}
		return list, true
	case connectors.FieldNumber:
		if raw == "" {
			return f.Min, true
		}
		var n int
		if err := json.Unmarshal([]byte(raw), &n); err != nil || n < f.Min || n > f.Max {
			return nil, false
		}
		return n, true
	}
	var s string
	switch {
	case raw == "" && f.Type == connectors.FieldSelect:
		s = f.Options[0]
	case raw != "" && json.Unmarshal([]byte(raw), &s) != nil:
		return nil, false
	}
	if f.Type == connectors.FieldSelect && !slices.Contains(f.Options, s) {
		return nil, false
	}
	return s, true
}

// target is the value of the target field of a config as text, or the plugin name for a program with no target field.
func target(config json.RawMessage, field, name string) string {
	if field == "" {
		return name
	}
	var values map[string]any
	if json.Unmarshal(config, &values) != nil {
		return name
	}
	switch v := values[field].(type) {
	case nil:
		return name
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}
