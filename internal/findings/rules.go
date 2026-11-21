package findings

import (
	"context"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// RuleInfo is one rule with its setting and its result in the latest analysis run.
type RuleInfo struct {
	Rule    detection.Rule
	Setting detection.Setting
	// Values are the parameter values: the user values or the defaults.
	Values detection.Params
	// LastRun is the result of the rule in the latest run, with the run ID.
	LastRun   *storage.RuleRun
	LastRunID int64
}

// Rules returns all rules in rule ID order.
func (s *Service) Rules(ctx context.Context) ([]RuleInfo, error) {
	stored, err := s.store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.ruleList(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := detection.LoadSettings(all, stored)
	if err != nil {
		return nil, err
	}
	runs, err := s.store.AnalysisRuns(ctx, 1)
	if err != nil {
		return nil, err
	}
	out := make([]RuleInfo, 0, len(all))
	for _, r := range all {
		info := RuleInfo{Rule: r, Setting: settings[r.ID()], Values: detection.Values(r, settings[r.ID()])}
		if len(runs) == 1 {
			i := slices.IndexFunc(runs[0].Rules, func(rr storage.RuleRun) bool { return rr.RuleID == r.ID() })
			if i >= 0 {
				info.LastRun, info.LastRunID = &runs[0].Rules[i], runs[0].ID
			}
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b RuleInfo) int { return strings.Compare(a.Rule.ID(), b.Rule.ID()) })
	return out, nil
}

// UpdateRule replaces the setting of a rule. A parameter that is not in the
// setting uses its default.
func (s *Service) UpdateRule(ctx context.Context, id string, set detection.Setting) (RuleInfo, error) {
	rules, err := s.ruleList(ctx)
	if err != nil {
		return RuleInfo{}, err
	}
	i := slices.IndexFunc(rules, func(r detection.Rule) bool { return r.ID() == id })
	if i < 0 {
		return RuleInfo{}, domain.Errorf(domain.KindNotFound, "List the rules to see their IDs.", "There is no rule %s.", id)
	}
	if err := detection.ValidateParams(rules[i], set.Params); err != nil {
		return RuleInfo{}, err
	}
	if set.Params == nil {
		set.Params = detection.Params{}
	}
	if err := s.store.PutSettings(ctx, map[string]any{detection.SettingKey(id): set}); err != nil {
		return RuleInfo{}, err
	}
	all, err := s.Rules(ctx)
	if err != nil {
		return RuleInfo{}, err
	}
	return all[slices.IndexFunc(all, func(r RuleInfo) bool { return r.Rule.ID() == id })], nil
}
