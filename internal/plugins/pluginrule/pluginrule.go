// Package pluginrule holds the parts that YAML rules and WASM rules share (sections 5.11.4 and 5.11.5): the common
// keys of the rule definition and the base of the adapter into the rule runner of internal/detection.
package pluginrule

import (
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
)

// Common is the part of the rule definition that YAML rules and WASM rules share.
type Common struct {
	Name           string
	Description    string
	Kind           domain.RuleKind
	Requires       []domain.DataNeed
	MinHistoryDays int
	Params         []detection.Param
}

// Needs are the data needs that a plugin rule can have.
var Needs = []domain.DataNeed{
	domain.NeedCostDaily, domain.NeedConsumedQuantity, domain.NeedResourceID, domain.NeedMetricCPU, domain.NeedMetricStorage,
	domain.NeedMetricGPU, domain.NeedMetricInference, domain.NeedIdentityLinks, domain.NeedKubernetes,
}

// ReservedParams are the names of the parameters that the host gives. A parameter of params cannot have them.
var ReservedParams = []string{"reference_date", "period_start", "window_days"}

var paramName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// Extra decodes a key of the rule that only one rule type has. It returns false for a key that the type does not have.
type Extra func(key string, value *yaml.Node) ([]plugins.Problem, bool)

// Decode reads the rule key of a manifest. extra decodes the keys of the rule type.
func Decode(rule *yaml.Node, extra Extra) (Common, []plugins.Problem) {
	var c Common
	present := map[string]bool{}
	problems := Fields(rule, "rule", func(key string, value *yaml.Node) []plugins.Problem {
		present[key] = true
		switch key {
		case "name":
			return decodeName(value, &c.Name)
		case "description":
			return Text(value, "rule.description", 200, &c.Description)
		case "kind":
			return decodeKind(value, &c.Kind)
		case "requires":
			return decodeRequires(value, &c.Requires)
		case "min_history_days":
			return Int(value, "rule.min_history_days", 0, 400, &c.MinHistoryDays)
		case "params":
			return decodeParams(value, &c.Params)
		}
		if extra != nil {
			if p, ok := extra(key, value); ok {
				return p
			}
		}
		return []plugins.Problem{plugins.UnknownKey("rule." + key)}
	})
	for _, key := range []string{"name", "description", "kind", "requires"} {
		if !present[key] && rule.Kind == yaml.MappingNode {
			problems = append(problems, Missing("rule."+key))
		}
	}
	return c, problems
}

// Fields calls fn for each key of a mapping node. path is the key path of the node, for example rule.finding.
func Fields(node *yaml.Node, path string, fn func(key string, value *yaml.Node) []plugins.Problem) []plugins.Problem {
	if node.Kind != yaml.MappingNode {
		return []plugins.Problem{WrongType(path)}
	}
	var problems []plugins.Problem
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if seen[key.Value] {
			return []plugins.Problem{{Text: fmt.Sprintf("plugin.yaml is not valid YAML (line %d).", key.Line), Fix: "Correct the YAML at that line."}}
		}
		seen[key.Value] = true
		problems = append(problems, fn(key.Value, value)...)
	}
	return problems
}

// WrongType is the problem of a key whose value has the wrong type.
func WrongType(path string) plugins.Problem {
	return plugins.Problem{Text: "The key " + path + " in plugin.yaml has a value of the wrong type.", Fix: "Correct the value of the key."}
}

// Missing is the problem of a key that the rule needs.
func Missing(path string) plugins.Problem {
	return plugins.Problem{Text: "plugin.yaml has no " + path + ".", Fix: "Add " + path + " to plugin.yaml."}
}

// Text decodes a text of 1 to max characters.
func Text(value *yaml.Node, path string, max int, out *string) []plugins.Problem {
	if value.Kind != yaml.ScalarNode || value.Decode(out) != nil {
		return []plugins.Problem{WrongType(path)}
	}
	*out = strings.TrimSpace(*out)
	if n := utf8.RuneCountInString(*out); n < 1 || n > max {
		return []plugins.Problem{{Text: fmt.Sprintf("%s in plugin.yaml must have 1 to %d characters.", path, max), Fix: "Correct the text."}}
	}
	return nil
}

// Int decodes a whole number from min to max.
func Int(value *yaml.Node, path string, min, max int, out *int) []plugins.Problem {
	if value.Kind != yaml.ScalarNode || value.Tag != "!!int" || value.Decode(out) != nil {
		return []plugins.Problem{{Text: path + " in plugin.yaml must be a whole number.", Fix: fmt.Sprintf("Use a whole number from %d to %d.", min, max)}}
	}
	if *out < min || *out > max {
		return []plugins.Problem{{Text: fmt.Sprintf("%s in plugin.yaml must be from %d to %d.", path, min, max), Fix: "Correct the number."}}
	}
	return nil
}

// Strings decodes a list of texts.
func Strings(value *yaml.Node, path string, out *[]string) []plugins.Problem {
	if value.Kind != yaml.SequenceNode || value.Decode(out) != nil {
		return []plugins.Problem{WrongType(path)}
	}
	for i, s := range *out {
		(*out)[i] = strings.TrimSpace(s)
	}
	return nil
}

func decodeName(value *yaml.Node, out *string) []plugins.Problem {
	if p := Text(value, "rule.name", 48, out); p != nil {
		return p
	}
	if first, _ := utf8.DecodeRuneInString(*out); !unicode.IsUpper(first) {
		return []plugins.Problem{{Text: "rule.name in plugin.yaml must be in sentence case.", Fix: "Start the name with a capital letter, for example NAT gateway cost."}}
	}
	return nil
}

func decodeKind(value *yaml.Node, out *domain.RuleKind) []plugins.Problem {
	if value.Kind != yaml.ScalarNode || value.Decode(out) != nil {
		return []plugins.Problem{WrongType("rule.kind")}
	}
	if !out.Valid() {
		return []plugins.Problem{{Text: "rule.kind in plugin.yaml must be event or continuous.", Fix: "Use kind: event or kind: continuous."}}
	}
	return nil
}

func decodeRequires(value *yaml.Node, out *[]domain.DataNeed) []plugins.Problem {
	var names []string
	if p := Strings(value, "rule.requires", &names); p != nil {
		return p
	}
	words := make([]string, len(Needs))
	for i, n := range Needs {
		words[i] = string(n)
	}
	fix := "Use one or more of " + strings.Join(words, ", ") + "."
	if len(names) == 0 {
		return []plugins.Problem{{Text: "rule.requires in plugin.yaml has no data need.", Fix: fix}}
	}
	for _, name := range names {
		n := domain.DataNeed(name)
		if !slices.Contains(Needs, n) {
			return []plugins.Problem{{Text: "rule.requires in plugin.yaml has an unknown data need.", Fix: fix}}
		}
		if !slices.Contains(*out, n) {
			*out = append(*out, n)
		}
	}
	return nil
}

func decodeParams(value *yaml.Node, out *[]detection.Param) []plugins.Problem {
	if value.Kind != yaml.SequenceNode {
		return []plugins.Problem{WrongType("rule.params")}
	}
	if len(value.Content) > 10 {
		return []plugins.Problem{{Text: "rule.params in plugin.yaml has more than 10 parameters.", Fix: "Remove the parameters that the rule does not need."}}
	}
	var problems []plugins.Problem
	for _, item := range value.Content {
		p, ps := decodeParam(item)
		problems = append(problems, ps...)
		if len(ps) > 0 {
			continue
		}
		if slices.ContainsFunc(*out, func(o detection.Param) bool { return o.Name == p.Name }) {
			problems = append(problems, plugins.Problem{Text: "rule.params in plugin.yaml has two parameters with the name " + p.Name + ".", Fix: "Give each parameter its own name."})
			continue
		}
		*out = append(*out, p)
	}
	return problems
}

func decodeParam(item *yaml.Node) (detection.Param, []plugins.Problem) {
	var p detection.Param
	present := map[string]bool{}
	var def *domain.Decimal
	problems := Fields(item, "rule.params", func(key string, value *yaml.Node) []plugins.Problem {
		present[key] = true
		path := "rule.params." + key
		switch key {
		case "name":
			if value.Kind != yaml.ScalarNode || value.Decode(&p.Name) != nil {
				return []plugins.Problem{WrongType(path)}
			}
			if !paramName.MatchString(p.Name) {
				return []plugins.Problem{{Text: "The name of a parameter in plugin.yaml must have 1 to 48 characters: a lowercase letter, then lowercase letters, digits, or _.", Fix: "Correct the name, for example name: min_daily_cost."}}
			}
			if slices.Contains(ReservedParams, p.Name) {
				return []plugins.Problem{{Text: "A parameter in plugin.yaml cannot have the name " + p.Name + ". The host uses this name.", Fix: "Use another name."}}
			}
		case "label":
			return Text(value, path, 200, &p.Label)
		case "explanation":
			return Text(value, path, 200, &p.Explanation)
		case "unit":
			if value.Kind != yaml.ScalarNode || value.Decode(&p.Unit) != nil {
				return []plugins.Problem{WrongType(path)}
			}
			if !p.Unit.Valid() {
				units := make([]string, 0, len(p.Unit.Values()))
				for _, u := range p.Unit.Values() {
					units = append(units, string(u))
				}
				name := "a parameter"
				if p.Name != "" {
					name = "the parameter " + p.Name
				}
				return []plugins.Problem{{Text: "The unit of " + name + " in plugin.yaml is not a known unit.", Fix: "Use one of " + strings.Join(units, ", ") + "."}}
			}
		case "default":
			d, ps := Number(value, path)
			def = d
			return ps
		case "min":
			d, ps := Number(value, path)
			p.Min = d
			return ps
		case "max":
			d, ps := Number(value, path)
			p.Max = d
			return ps
		default:
			return []plugins.Problem{plugins.UnknownKey(path)}
		}
		return nil
	})
	for _, key := range []string{"name", "label", "explanation", "unit", "default"} {
		if !present[key] && item.Kind == yaml.MappingNode {
			problems = append(problems, Missing("rule.params."+key))
		}
	}
	if len(problems) > 0 {
		return p, problems
	}
	p.Default = *def
	return p, checkRange(p)
}

// Number decodes a decimal number, for example 10 or 2.5.
func Number(value *yaml.Node, path string) (*domain.Decimal, []plugins.Problem) {
	bad := []plugins.Problem{{Text: path + " in plugin.yaml must be a number.", Fix: "Use a number, for example 10 or 2.5."}}
	if value.Kind != yaml.ScalarNode || (value.Tag != "!!int" && value.Tag != "!!float") {
		return nil, bad
	}
	d, err := domain.ParseDecimal(value.Value)
	if err != nil {
		return nil, bad
	}
	return &d, nil
}

func checkRange(p detection.Param) []plugins.Problem {
	if p.Unit == domain.ParamDays || p.Unit == domain.ParamWeeks {
		for _, v := range []*domain.Decimal{&p.Default, p.Min, p.Max} {
			if v != nil {
				if _, err := v.Int64(); err != nil {
					return []plugins.Problem{{Text: "The parameter " + p.Name + " in plugin.yaml has the unit " + string(p.Unit) + ", so its values must be whole numbers.", Fix: "Use whole numbers for default, min, and max."}}
				}
			}
		}
	}
	if (p.Min != nil && p.Default.CmpTo(*p.Min) < 0) || (p.Max != nil && p.Default.CmpTo(*p.Max) > 0) {
		return []plugins.Problem{{Text: "The default of the parameter " + p.Name + " in plugin.yaml is not inside its range.", Fix: "Use a default from min to max."}}
	}
	return nil
}

// Base is the part of a rule adapter that YAML rules and WASM rules share. It implements each method of
// detection.Rule except Evaluate, and detection.PluginRule.
type Base struct {
	Plugin plugins.Status
	Def    Common
}

func (b Base) ID() string { return b.Plugin.ID() }

// Version is <version>+<the first 12 hex characters of the plugin hash>, so each change of the files changes the
// version, and the finding history shows "Rule updated" (section 5.11.4).
func (b Base) Version() string {
	return b.Plugin.Manifest.Version + "+" + b.Plugin.Hash[:min(12, len(b.Plugin.Hash))]
}

func (b Base) Kind() domain.RuleKind            { return b.Def.Kind }
func (b Base) Name() string                     { return b.Def.Name }
func (b Base) Description() string              { return b.Def.Description }
func (b Base) Requires() []domain.DataNeed      { return b.Def.Requires }
func (b Base) DefaultParams() []detection.Param { return b.Def.Params }
func (b Base) PluginOff() (string, bool) {
	if b.Plugin.State == plugins.StateOn {
		return "", false
	}
	return plugins.RuleReason(b.Plugin), true
}

// HistoryCheck returns the result not_enough_history when the workspace has fewer days than min_history_days.
func (b Base) HistoryCheck(rc detection.RuleContext) (detection.Result, bool) {
	need := max(b.Def.MinHistoryDays, 1)
	if have := rc.HistoryDays(); have < need {
		return detection.NotEnoughHistory(have, need), true
	}
	return detection.Result{}, false
}

// Failed is the result failed with the reason (section 5.11.7). It writes the full error to the server log with the level warn.
func (b Base) Failed(reason string, err error) detection.Result {
	slog.Warn("plugin rule failed", "rule", b.ID(), "version", b.Version(), "error", err)
	return detection.Result{Status: domain.RuleFailed, Reason: reason}
}

// maxText is the largest number of characters of a text of a plugin rule result (sections 5.11.4 and 5.11.5): a text
// of a WASM result, a text cell of a YAML query, or a filled text of a YAML template.
const maxText = 500

// TooLong reports whether a text has more than maxText characters.
func TooLong(s string) bool { return utf8.RuneCountInString(s) > maxText }

// CleanScope deletes the control and format characters (Unicode Cc and Cf) of each value of a scope. Such a
// character can change the output of a terminal or the direction of the text in the UI.
func CleanScope(s domain.Scope) domain.Scope {
	filters := make([]domain.Filter, len(s.Filters))
	for i, f := range s.Filters {
		f.Values = slices.Clone(f.Values)
		for j, v := range f.Values {
			f.Values[j] = redact.Clean(v)
		}
		filters[i] = f
	}
	s.Filters = filters
	return s
}

// RoundValue rounds a number that is not money as the UI shows it (section 10.3): a percent with 1 decimal place,
// another number with 2 decimal places, the same as a number of a template text. Money keeps its value.
func RoundValue(v domain.ObservedValue) domain.ObservedValue {
	if v.Number == nil {
		return v
	}
	places := 2
	if slices.Contains([]string{"%", "pct", "percent"}, strings.ToLower(strings.TrimSpace(v.Unit))) {
		places = 1
	}
	n := v.Number.Round(places)
	v.Number = &n
	return v
}
