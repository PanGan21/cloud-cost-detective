// Package mappings holds the built-in mapping profiles and the YAML form that
// users export and import (section 5.1.3).
package mappings

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

//go:embed *.yaml
var files embed.FS

// Profile is a named mapping.
type Profile struct {
	Name    string
	Mapping domain.Mapping
}

type fileField struct {
	Field        domain.BillingField `yaml:"field"`
	Columns      []string            `yaml:"columns,omitempty,flow"`
	Separator    string              `yaml:"separator,omitempty"`
	Constant     string              `yaml:"constant,omitempty"`
	DateFormat   string              `yaml:"date_format,omitempty"`
	ColumnPrefix string              `yaml:"column_prefix,omitempty"`
	Values       map[string]string   `yaml:"values,omitempty"`
}

type file struct {
	Name             string            `yaml:"name"`
	Kind             domain.ImportKind `yaml:"kind,omitempty"`
	SourceTimeZone   string            `yaml:"source_time_zone"`
	Fields           []fileField       `yaml:"fields"`
	TagAliases       map[string]string `yaml:"tag_aliases,omitempty"`
	RemoveTagPrefix  string            `yaml:"remove_tag_prefix,omitempty"`
	DecimalSeparator string            `yaml:"decimal_separator,omitempty"`
	TaxServiceName   string            `yaml:"tax_service_name,omitempty"`
}

// Parse reads a profile in YAML form and checks it.
func Parse(data []byte) (Profile, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f file
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return Profile{}, errors.New("the mapping profile is empty")
		}
		return Profile{}, fmt.Errorf("read mapping profile: %w", err)
	}
	p := Profile{Name: strings.TrimSpace(f.Name), Mapping: domain.Mapping{
		Kind:             f.Kind,
		SourceTimeZone:   f.SourceTimeZone,
		TagAliases:       f.TagAliases,
		RemoveTagPrefix:  f.RemoveTagPrefix,
		DecimalSeparator: f.DecimalSeparator,
		TaxServiceName:   f.TaxServiceName,
		Fields:           make([]domain.FieldMapping, len(f.Fields)),
	}}
	for i, ff := range f.Fields {
		p.Mapping.Fields[i] = domain.FieldMapping(ff)
	}
	if p.Name == "" {
		return Profile{}, errors.New("the mapping profile has no name: add a line \"name: <name>\"")
	}
	if err := p.Mapping.Validate(); err != nil {
		return Profile{}, err
	}
	return p, nil
}

// Format writes a profile in YAML form.
func Format(p Profile) ([]byte, error) {
	f := file{
		Name:             p.Name,
		Kind:             p.Mapping.Kind,
		SourceTimeZone:   p.Mapping.SourceTimeZone,
		TagAliases:       p.Mapping.TagAliases,
		RemoveTagPrefix:  p.Mapping.RemoveTagPrefix,
		DecimalSeparator: p.Mapping.DecimalSeparator,
		TaxServiceName:   p.Mapping.TaxServiceName,
		Fields:           make([]fileField, len(p.Mapping.Fields)),
	}
	for i, ff := range p.Mapping.Fields {
		f.Fields[i] = fileField(ff)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, fmt.Errorf("write mapping profile %q: %w", p.Name, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("write mapping profile %q: %w", p.Name, err)
	}
	return buf.Bytes(), nil
}

// BuiltIn is a built-in profile with a fixed ID.
type BuiltIn struct {
	ID         string
	Profile    Profile
	Definition string
}

// IDs of built-in profiles.
const (
	// IDSample is the ID of the profile of the sample data set.
	IDSample           = "sample"
	IDGeneric          = "generic"
	IDGenericMetrics   = "generic-metrics"
	IDGenericInventory = "generic-inventory"
	IDAWSCUR           = "aws-cur"
	IDAWSCUR2          = "aws-cur-2"
	IDGoogleCloud      = "google-cloud"
)

// BuiltIns returns the built-in profiles, sorted by ID.
func BuiltIns() ([]BuiltIn, error) {
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("read built-in mapping profiles: %w", err)
	}
	out := make([]BuiltIn, 0, len(entries))
	for _, e := range entries {
		data, err := files.ReadFile(e.Name())
		if err != nil {
			return nil, fmt.Errorf("read built-in mapping profile %s: %w", e.Name(), err)
		}
		p, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("built-in mapping profile %s: %w", e.Name(), err)
		}
		out = append(out, BuiltIn{ID: strings.TrimSuffix(e.Name(), path.Ext(e.Name())), Profile: p, Definition: string(data)})
	}
	return out, nil
}
