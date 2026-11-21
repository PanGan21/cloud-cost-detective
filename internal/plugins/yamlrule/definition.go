// Package yamlrule runs YAML rules (section 5.11.4): a SQL query in a locked in-memory DuckDB database with a copy
// of the settled daily rollup, and a template that makes one finding of each result row.
package yamlrule

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/pluginrule"
)

// Definition is the rule key of a yaml_rule manifest.
type Definition struct {
	pluginrule.Common
	WindowDays int
	Query      string
	Finding    Template
}

// Template is the finding template of a YAML rule.
type Template struct {
	Scope             []string
	Money             []string
	Title             string
	Observation       string
	Why               string
	Evidence          []EvidenceItem
	Impact            Impact
	Confidence        domain.Confidence
	ConfidenceReasons []string
	Risk              domain.Risk
	RiskReasons       []string
	Investigate       []string
	Change            []string
}

// EvidenceItem is one evidence item of the template. Unit is only for a column that is not in money.
type EvidenceItem struct {
	Label  string
	Column string
	Unit   string
}

// Impact names the impact column and how to read it.
type Impact struct {
	Type   ImpactType
	Column string
}

// ImpactType tells how to read the impact column (section 5.11.4, impact types).
type ImpactType string

const (
	ImpactDaily   ImpactType = "daily"
	ImpactMonthly ImpactType = "monthly"
	ImpactOneTime ImpactType = "one_time"
)

// ScopeColumns are the rollup columns that finding.scope can name.
var ScopeColumns = []string{
	"sub_account_id", "service_category", "service_name", "resource_id", "region_id", "sku_id", "charge_category",
	"charge_frequency", "pricing_category", "tag_1", "tag_2", "tag_3", "tag_4", "tag_5", "tag_6", "tag_7", "tag_8",
}

const (
	defaultWindowDays = 30
	maxQueryLength    = 20000
)

// Decode reads and checks the keys of the rule key. It does not run the query: Check does.
func Decode(rule *yaml.Node) (Definition, []plugins.Problem) {
	d := Definition{WindowDays: defaultWindowDays}
	present := map[string]bool{}
	common, problems := pluginrule.Decode(rule, func(key string, value *yaml.Node) ([]plugins.Problem, bool) {
		present[key] = true
		switch key {
		case "window_days":
			return pluginrule.Int(value, "rule.window_days", 1, 400, &d.WindowDays), true
		case "query":
			return decodeQuery(value, &d.Query), true
		case "finding":
			return decodeTemplate(value, &d.Finding), true
		}
		return nil, false
	})
	d.Common = common
	for _, key := range []string{"query", "finding"} {
		if !present[key] && rule.Kind == yaml.MappingNode {
			problems = append(problems, pluginrule.Missing("rule."+key))
		}
	}
	return d, problems
}

func decodeQuery(value *yaml.Node, out *string) []plugins.Problem {
	if value.Kind != yaml.ScalarNode || value.Decode(out) != nil {
		return []plugins.Problem{pluginrule.WrongType("rule.query")}
	}
	if n := utf8.RuneCountInString(*out); strings.TrimSpace(*out) == "" || n > maxQueryLength {
		return []plugins.Problem{{Text: "rule.query in plugin.yaml must have 1 to 20,000 characters.", Fix: "Write one SELECT statement."}}
	}
	return nil
}

func decodeTemplate(node *yaml.Node, t *Template) []plugins.Problem {
	present := map[string]bool{}
	problems := pluginrule.Fields(node, "rule.finding", func(key string, value *yaml.Node) []plugins.Problem {
		present[key] = true
		path := "rule.finding." + key
		switch key {
		case "scope":
			return decodeColumns(value, path, &t.Scope)
		case "money":
			return decodeColumns(value, path, &t.Money)
		case "title":
			return pluginrule.Text(value, path, 200, &t.Title)
		case "observation":
			return pluginrule.Text(value, path, 1000, &t.Observation)
		case "why":
			return pluginrule.Text(value, path, 1000, &t.Why)
		case "evidence":
			return decodeEvidence(value, &t.Evidence)
		case "impact":
			return decodeImpact(value, &t.Impact)
		case "confidence":
			return decodeLevel(value, path, &t.Confidence)
		case "risk":
			return decodeLevel(value, path, &t.Risk)
		case "confidence_reasons":
			return decodeTexts(value, path, 5, &t.ConfidenceReasons)
		case "risk_reasons":
			return decodeTexts(value, path, 5, &t.RiskReasons)
		case "next_steps":
			return decodeSteps(value, t)
		}
		return []plugins.Problem{plugins.UnknownKey(path)}
	})
	if node.Kind != yaml.MappingNode {
		return problems
	}
	for _, key := range []string{"title", "observation", "why", "evidence", "impact", "confidence", "risk", "next_steps"} {
		if !present[key] {
			problems = append(problems, pluginrule.Missing("rule.finding."+key))
		}
	}
	return append(problems, checkScope(t)...)
}

var columnName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func decodeColumns(value *yaml.Node, path string, out *[]string) []plugins.Problem {
	if p := pluginrule.Strings(value, path, out); p != nil {
		return p
	}
	for i, c := range *out {
		if !columnName.MatchString(c) {
			return []plugins.Problem{{Text: path + " in plugin.yaml has a name that is not a column name.", Fix: "Use the names of the result columns."}}
		}
		if slices.Contains((*out)[:i], c) {
			return []plugins.Problem{{Text: path + " in plugin.yaml has the column " + c + " two times.", Fix: "Remove the second one."}}
		}
	}
	return nil
}

func checkScope(t *Template) []plugins.Problem {
	for _, c := range t.Scope {
		if !slices.Contains(ScopeColumns, c) {
			return []plugins.Problem{{
				Text: "rule.finding.scope in plugin.yaml has the column " + c + ", which is not a rollup column.",
				Fix:  "Use one of " + strings.Join(ScopeColumns, ", ") + ".",
			}}
		}
	}
	return nil
}

func decodeEvidence(value *yaml.Node, out *[]EvidenceItem) []plugins.Problem {
	path := "rule.finding.evidence"
	if value.Kind != yaml.SequenceNode {
		return []plugins.Problem{pluginrule.WrongType(path)}
	}
	if n := len(value.Content); n < 1 || n > 10 {
		return []plugins.Problem{{Text: path + " in plugin.yaml must have 1 to 10 items.", Fix: "Give each value of the finding as one item."}}
	}
	var problems []plugins.Problem
	for _, item := range value.Content {
		var e EvidenceItem
		present := map[string]bool{}
		problems = append(problems, pluginrule.Fields(item, path, func(key string, v *yaml.Node) []plugins.Problem {
			present[key] = true
			switch key {
			case "label":
				return pluginrule.Text(v, path+".label", 200, &e.Label)
			case "column":
				return decodeColumn(v, path+".column", &e.Column)
			case "unit":
				return pluginrule.Text(v, path+".unit", 32, &e.Unit)
			}
			return []plugins.Problem{plugins.UnknownKey(path + "." + key)}
		})...)
		for _, key := range []string{"label", "column"} {
			if !present[key] && item.Kind == yaml.MappingNode {
				problems = append(problems, pluginrule.Missing(path+"."+key))
			}
		}
		*out = append(*out, e)
	}
	return problems
}

func decodeColumn(value *yaml.Node, path string, out *string) []plugins.Problem {
	if value.Kind != yaml.ScalarNode || value.Decode(out) != nil {
		return []plugins.Problem{pluginrule.WrongType(path)}
	}
	if !columnName.MatchString(*out) {
		return []plugins.Problem{{Text: path + " in plugin.yaml is not a column name.", Fix: "Use the name of a result column."}}
	}
	return nil
}

func decodeImpact(value *yaml.Node, out *Impact) []plugins.Problem {
	path := "rule.finding.impact"
	present := map[string]bool{}
	problems := pluginrule.Fields(value, path, func(key string, v *yaml.Node) []plugins.Problem {
		present[key] = true
		switch key {
		case "type":
			if v.Kind != yaml.ScalarNode || v.Decode(&out.Type) != nil {
				return []plugins.Problem{pluginrule.WrongType(path + ".type")}
			}
			if !slices.Contains([]ImpactType{ImpactDaily, ImpactMonthly, ImpactOneTime}, out.Type) {
				return []plugins.Problem{{Text: path + ".type in plugin.yaml must be daily, monthly, or one_time.", Fix: "Use type: daily for a cost of each day."}}
			}
			return nil
		case "column":
			return decodeColumn(v, path+".column", &out.Column)
		}
		return []plugins.Problem{plugins.UnknownKey(path + "." + key)}
	})
	for _, key := range []string{"type", "column"} {
		if !present[key] && value.Kind == yaml.MappingNode {
			problems = append(problems, pluginrule.Missing(path+"."+key))
		}
	}
	return problems
}

// decodeLevel reads a confidence or a risk: high, medium, or low.
func decodeLevel[T interface {
	~string
	Valid() bool
}](value *yaml.Node, path string, out *T) []plugins.Problem {
	if value.Kind != yaml.ScalarNode || value.Decode(out) != nil {
		return []plugins.Problem{pluginrule.WrongType(path)}
	}
	if !(*out).Valid() {
		return []plugins.Problem{{Text: path + " in plugin.yaml must be high, medium, or low.", Fix: "Use high, medium, or low."}}
	}
	return nil
}

func decodeTexts(value *yaml.Node, path string, max int, out *[]string) []plugins.Problem {
	if p := pluginrule.Strings(value, path, out); p != nil {
		return p
	}
	if len(*out) > max {
		return []plugins.Problem{{Text: fmt.Sprintf("%s in plugin.yaml has more than %d texts.", path, max), Fix: "Keep the most useful texts."}}
	}
	for _, s := range *out {
		if n := utf8.RuneCountInString(s); n < 1 || n > 1000 {
			return []plugins.Problem{{Text: path + " in plugin.yaml has a text with no characters or more than 1,000 characters.", Fix: "Correct the text."}}
		}
	}
	return nil
}

func decodeSteps(value *yaml.Node, t *Template) []plugins.Problem {
	path := "rule.finding.next_steps"
	problems := pluginrule.Fields(value, path, func(key string, v *yaml.Node) []plugins.Problem {
		switch key {
		case "investigate":
			return decodeTexts(v, path+".investigate", 10, &t.Investigate)
		case "change":
			return decodeTexts(v, path+".change", 10, &t.Change)
		}
		return []plugins.Problem{plugins.UnknownKey(path + "." + key)}
	})
	if len(problems) == 0 && len(t.Investigate)+len(t.Change) == 0 {
		return []plugins.Problem{{Text: path + " in plugin.yaml has no step.", Fix: "Add at least one step to investigate or change."}}
	}
	return problems
}
