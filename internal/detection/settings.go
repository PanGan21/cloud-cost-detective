package detection

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Setting is the user setting of one rule. Params holds only the values that
// the user set. Each other parameter uses its default.
type Setting struct {
	Enabled bool   `json:"enabled"`
	Params  Params `json:"params"`
}

// SettingKey returns the key of the setting table that holds the setting of a rule.
func SettingKey(ruleID string) string { return "rule." + ruleID }

// LoadSettings reads the setting of each rule from the stored settings. A
// rule with no stored setting is on and uses its defaults. LoadSettings omits
// a stored value that is no longer valid, for example below a new minimum, so
// that the parameter uses its default.
func LoadSettings(rules []Rule, stored map[string]json.RawMessage) (map[string]Setting, error) {
	out := make(map[string]Setting, len(rules))
	for _, r := range rules {
		s := Setting{Enabled: true, Params: Params{}}
		if raw, ok := stored[SettingKey(r.ID())]; ok {
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, fmt.Errorf("read the settings of rule %s: %w", r.ID(), err)
			}
		}
		if s.Params == nil {
			s.Params = Params{}
		}
		maps.DeleteFunc(s.Params, func(name string, v domain.Decimal) bool {
			return ValidateParams(r, Params{name: v}) != nil
		})
		out[r.ID()] = s
	}
	return out, nil
}

// Values returns the value of each parameter of the rule: the user value or
// the default. Values omits a stored value of a parameter that the rule no longer has.
func Values(r Rule, s Setting) Params {
	out := Params{}
	for _, p := range r.DefaultParams() {
		out[p.Name] = p.Default
		if v, ok := s.Params[p.Name]; ok {
			out[p.Name] = v
		}
	}
	return out
}

// ValidateParams checks that each value belongs to a parameter of the rule and is inside its range.
func ValidateParams(r Rule, params Params) error {
	defs := r.DefaultParams()
	for _, name := range slices.Sorted(maps.Keys(params)) {
		i := slices.IndexFunc(defs, func(p Param) bool { return p.Name == name })
		if i < 0 {
			names := make([]string, len(defs))
			for j, p := range defs {
				names[j] = p.Name
			}
			return domain.Errorf(domain.KindInvalid, "Use one of these parameters: "+strings.Join(names, ", ")+".",
				"Rule %s has no parameter %q.", r.ID(), name)
		}
		p, v := defs[i], params[name]
		if _, err := v.Int64(); err != nil && (p.Unit == domain.ParamDays || p.Unit == domain.ParamWeeks) {
			return domain.Errorf(domain.KindInvalid, "Use a whole number.", "%s of rule %s is not a whole number.", p.Label, r.ID())
		}
		if (p.Min != nil && v.CmpTo(*p.Min) < 0) || (p.Max != nil && v.CmpTo(*p.Max) > 0) {
			return domain.Errorf(domain.KindInvalid, rangeFix(p), "%s of rule %s is out of range.", p.Label, r.ID())
		}
	}
	return nil
}

func rangeFix(p Param) string {
	switch {
	case p.Min != nil && p.Max != nil:
		return fmt.Sprintf("Use a value from %s to %s.", p.Min, p.Max)
	case p.Min != nil:
		return fmt.Sprintf("Use a value of %s or more.", p.Min)
	}
	return fmt.Sprintf("Use a value of %s or less.", p.Max)
}
