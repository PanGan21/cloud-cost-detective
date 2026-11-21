package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// AnalysisRun is one run of the rules (section 5.6). It keeps what each rule
// used, so that each result is reproducible.
type AnalysisRun struct {
	ID            int64          `json:"id" minimum:"1" doc:"The run number. The first run is 1."`
	JobID         string         `json:"job_id,omitempty" doc:"The job that ran the analysis."`
	StartedAt     time.Time      `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at,omitempty" doc:"Absent while the run is in progress."`
	ReferenceDate *domain.Date   `json:"reference_date,omitempty" doc:"The last settled day. The lookback window ends on it. Absent when the workspace had no cost data."`
	Lookback      *domain.Period `json:"lookback,omitempty" doc:"The days that the event rules examined. Each day uses the days before it as its baseline. Absent when the workspace had no cost data."`
	EngineVersion string         `json:"engine_version" doc:"The version of the executable that ran the rules."`
	Coverage      RunCoverage    `json:"coverage"`
	Rules         []RuleRun      `json:"rules" doc:"Each rule that the run examined, in rule ID order. A rule that is off is not in the list. Empty when the workspace had no cost data: then the run only ends the findings."`
	NewFindings   int            `json:"new_findings" required:"false" minimum:"0" doc:"The findings that the run found for the first time, for the text \"3 new findings\" after an import."`
	FindingsBack  int            `json:"findings_back" required:"false" minimum:"0" doc:"The findings that the run detected again after they ended. They are open or acknowledged now. The UI uses the count for the text \"2 findings are back\" after an import."`
}

// RunCoverage is the data that an analysis run read.
type RunCoverage struct {
	FirstDate   *domain.Date `json:"first_date,omitempty" doc:"The first charge date with data. Absent when the workspace had no cost data."`
	DataEndDate *domain.Date `json:"data_end_date,omitempty" doc:"The last charge date with data. Absent when the workspace had no cost data."`
	DataDays    int          `json:"data_days" minimum:"0" doc:"The number of days with data, for the text \"on 120 days of data\"."`
}

// RuleRun is the result of one rule in one analysis run.
type RuleRun struct {
	RunID               int64                     `json:"run_id" minimum:"1"`
	RuleID              string                    `json:"rule_id"`
	Version             string                    `json:"version"`
	Status              domain.RuleStatus         `json:"status"`
	Reason              string                    `json:"reason,omitempty" doc:"Why the rule did not run, in plain words, for example \"Needs 14 days of history. You have 9.\" Absent when the status is evaluated."`
	Notes               []string                  `json:"notes,omitempty" doc:"What the rule did not examine, in plain words, for example \"Omitted 2 SKUs with more than one unit: A in acct-1, B in acct-1.\" Absent when the rule examined all data."`
	Needs               []domain.DataNeed         `json:"needs" doc:"The data that would let the rule run. The UI shows an action for each one. Empty when the status is evaluated."`
	HistoryDays         *int                      `json:"history_days,omitempty" minimum:"0" doc:"The days of history that the data has. Set when the status is not_enough_history."`
	RequiredHistoryDays *int                      `json:"required_history_days,omitempty" minimum:"1" doc:"The days of history that the rule needs. Set when the status is not_enough_history."`
	Params              map[string]domain.Decimal `json:"params" doc:"The parameter values that the run used, by parameter name."`
	FindingCount        int                       `json:"finding_count" minimum:"0" doc:"The findings that the rule made or reproduced in this run."`
}

// AnalysisRunList is the list of analysis runs, newest first.
type AnalysisRunList struct {
	Runs []AnalysisRun `json:"runs"`
}

// Rule is one rule with its settings and its result in the latest run.
type Rule struct {
	ID          string             `json:"id" doc:"For example \"anomaly.spike\"."`
	Version     string             `json:"version" doc:"Changes when the logic of the rule changes."`
	Kind        domain.RuleKind    `json:"kind" doc:"event: each event is a new finding. continuous: a new run updates the same finding."`
	Type        domain.FindingType `json:"type"`
	Name        string             `json:"name" doc:"A short name in sentence case, for example \"Spikes\"."`
	Description string             `json:"description" doc:"One line that says what the rule detects."`
	Enabled     bool               `json:"enabled" doc:"False when the user disabled the rule. Analysis runs skip it."`
	Requires    []domain.DataNeed  `json:"requires" doc:"The data that the rule needs."`
	Params      []RuleParam        `json:"params" doc:"The limits of the rule, in the order that the settings show them."`
	LastRun     *RuleRun           `json:"last_run,omitempty" doc:"The result of the rule in the latest analysis run. Absent when no run examined the rule."`
	Plugin      string             `json:"plugin,omitempty" doc:"The name of the plugin of a plugin rule. Absent for a built-in rule."`
	PluginState PluginState        `json:"plugin_state,omitempty" doc:"The state of the plugin of a plugin rule. Only a rule whose plugin is on runs."`
}

// RuleParam is one limit of a rule.
type RuleParam struct {
	Name        string           `json:"name" doc:"The parameter name, for example \"min_increase_percent\"."`
	Label       string           `json:"label" doc:"A short label in sentence case, for example \"Minimum increase\"."`
	Explanation string           `json:"explanation" doc:"One line that explains the limit, for example \"Smaller changes are normal noise.\""`
	Unit        domain.ParamUnit `json:"unit"`
	Default     domain.Decimal   `json:"default"`
	Value       domain.Decimal   `json:"value" doc:"The current value: the user value, or the default."`
	Min         *domain.Decimal  `json:"min,omitempty" doc:"The smallest allowed value."`
	Max         *domain.Decimal  `json:"max,omitempty" doc:"The largest allowed value."`
}

// RuleList is the list of all rules, in rule ID order.
type RuleList struct {
	Rules []Rule `json:"rules"`
}

// RuleSettingsRequest replaces the settings of one rule.
type RuleSettingsRequest struct {
	Enabled bool                      `json:"enabled"`
	Params  map[string]domain.Decimal `json:"params" doc:"The values that the user sets, by parameter name. A parameter that is not in the map uses its default, so an empty map resets all limits."`
}

// RuleUpdate is the answer to a change of rule settings.
type RuleUpdate struct {
	Rule Rule `json:"rule"`
	Job  *Job `json:"job,omitempty" doc:"The analysis run job that the change started. Absent when the workspace has no data."`
}

type listAnalysisRunsInput struct {
	Limit int `query:"limit" default:"20" minimum:"1" maximum:"500"`
}

type updateRuleInput struct {
	ID   string `path:"id" pattern:"^[a-z][a-z0-9_]*(\\.[a-z][a-z0-9_]*)+$" doc:"The rule ID, for example \"anomaly.spike\"."`
	Body RuleSettingsRequest
}

type analysisRunListOutput struct{ Body AnalysisRunList }
type ruleListOutput struct{ Body RuleList }
type ruleUpdateOutput struct{ Body RuleUpdate }

func registerAnalysis(api huma.API, s *server) {
	huma.Register(api, accepted(operation(http.MethodPost, "/analysis-runs", "start-analysis-run", "Analysis",
		"Start an analysis run",
		"Starts a job that runs all rules that are on. The job is a write job, so it waits for other write jobs.", []int{http.StatusConflict})),
		s.startAnalysisRun)
	huma.Register(api, operation(http.MethodGet, "/analysis-runs", "list-analysis-runs", "Analysis",
		"List analysis runs",
		"Analysis runs, newest first, with the rule versions, parameters, statuses, and data coverage of each run.", []int{http.StatusUnprocessableEntity}),
		s.listAnalysisRuns)
	huma.Register(api, operation(http.MethodGet, "/rules", "list-rules", "Analysis",
		"List rules",
		"All rules with their limits, defaults, and their result in the latest analysis run. A rule that did not run says what data would let it run.", nil),
		s.listRules)
	huma.Register(api, operation(http.MethodPut, "/rules/{id}/params", "update-rule", "Analysis",
		"Change rule settings",
		"Enables or disables a rule and replaces its limits. Each value must be inside its range. The change starts an analysis run.", []int{http.StatusNotFound, http.StatusUnprocessableEntity}),
		s.updateRule)
}

func (s *server) startAnalysisRun(ctx context.Context, _ *struct{}) (*jobAcceptedOutput, error) {
	has, err := s.Findings.HasData(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	if !has {
		return nil, problemOf(findings.ErrNoData)
	}
	j, err := s.submitAnalysis(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return accepted202(j), nil
}

// submitAnalysis starts an analysis run job, or returns the analysis run that
// waits in the queue and has not started. That run reads the new data too.
func (s *server) submitAnalysis(ctx context.Context) (storage.Job, error) {
	return s.Jobs.SubmitOrJoin(ctx, domain.JobAnalysisRun, func(ctx context.Context, r *jobs.Run) error {
		_, err := s.Findings.Analyze(ctx, r.ID(), r.Progress)
		return err
	})
}

// analyzeIfData starts an analysis run when the workspace has cost data. It
// returns nil when the workspace is empty.
func (s *server) analyzeIfData(ctx context.Context) (*storage.Job, error) {
	has, err := s.Findings.HasData(ctx)
	if err != nil || !has {
		return nil, err
	}
	j, err := s.submitAnalysis(ctx)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// thenAnalyze runs the work of a job that changes the data, then starts an
// analysis run (section 5.6, analysis runs). The run starts also when no data
// remains, so that it ends the findings of the deleted data. The new job waits
// in the queue before this job ends, so a client that sees this job end finds it.
func (s *server) thenAnalyze(fn jobs.Func) jobs.Func {
	return func(ctx context.Context, r *jobs.Run) error {
		if err := fn(ctx, r); err != nil {
			return err
		}
		next, err := s.submitAnalysis(ctx)
		if err != nil {
			return fmt.Errorf("the data changed, but the analysis did not start: %w. Start an analysis run again", err)
		}
		r.SetNext(next.ID)
		return nil
	}
}

func (s *server) listAnalysisRuns(ctx context.Context, in *listAnalysisRunsInput) (*analysisRunListOutput, error) {
	runs, err := s.Findings.Runs(ctx, in.Limit)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &analysisRunListOutput{Body: AnalysisRunList{Runs: make([]AnalysisRun, len(runs))}}
	for i, r := range runs {
		out.Body.Runs[i] = analysisRunOf(r)
	}
	return out, nil
}

func analysisRunOf(r storage.AnalysisRun) AnalysisRun {
	finished := r.FinishedAt
	out := AnalysisRun{
		ID: r.ID, JobID: r.JobID, StartedAt: r.StartedAt, FinishedAt: &finished, ReferenceDate: r.ReferenceDate,
		EngineVersion: r.EngineVersion,
		Coverage:      RunCoverage{FirstDate: r.Coverage.FirstDate, DataEndDate: r.Coverage.DataEndDate, DataDays: r.Coverage.DataDays},
		Rules:         make([]RuleRun, len(r.Rules)),
		NewFindings:   r.NewFindings,
		FindingsBack:  r.FindingsBack,
	}
	if ref := r.ReferenceDate; ref != nil {
		out.Lookback = &domain.Period{From: ref.AddDays(1 - r.LookbackDays), To: *ref}
	}
	for i, rr := range r.Rules {
		out.Rules[i] = ruleRunOf(r.ID, rr)
	}
	return out
}

func ruleRunOf(runID int64, r storage.RuleRun) RuleRun {
	out := RuleRun{
		RunID: runID, RuleID: r.RuleID, Version: r.Version, Status: r.Status, Reason: r.Reason, Notes: r.Notes, Needs: r.Needs,
		HistoryDays: r.HistoryDays, RequiredHistoryDays: r.RequiredHistoryDays, Params: r.Params, FindingCount: r.FindingCount,
	}
	if out.Needs == nil {
		out.Needs = []domain.DataNeed{}
	}
	if out.Params == nil {
		out.Params = map[string]domain.Decimal{}
	}
	return out
}

func (s *server) listRules(ctx context.Context, _ *struct{}) (*ruleListOutput, error) {
	infos, err := s.Findings.Rules(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	states, err := s.pluginRuleStates(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &ruleListOutput{Body: RuleList{Rules: make([]Rule, len(infos))}}
	for i, info := range infos {
		if out.Body.Rules[i], err = ruleOf(info); err != nil {
			return nil, problemOf(err)
		}
		withPlugin(&out.Body.Rules[i], states)
	}
	return out, nil
}

// pluginRuleStates returns the state of each valid rule plugin by its rule ID.
func (s *server) pluginRuleStates(ctx context.Context) (map[string]plugins.Status, error) {
	out := map[string]plugins.Status{}
	if s.Plugins == nil {
		return out, nil
	}
	list, err := s.Plugins.Rules(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	for _, st := range list {
		out[st.ID()] = st
	}
	return out, nil
}

// withPlugin adds the plugin and its state to a plugin rule.
func withPlugin(r *Rule, states map[string]plugins.Status) {
	if st, ok := states[r.ID]; ok {
		r.Plugin, r.PluginState = st.Name, PluginState(st.State)
	}
}

func ruleOf(info findings.RuleInfo) (Rule, error) {
	r := info.Rule
	t, err := domain.FindingTypeOf(r.ID())
	if err != nil {
		return Rule{}, err
	}
	out := Rule{
		ID: r.ID(), Version: r.Version(), Kind: r.Kind(), Type: t, Name: r.Name(), Description: r.Description(),
		Enabled: info.Setting.Enabled, Requires: r.Requires(), Params: []RuleParam{},
	}
	for _, p := range r.DefaultParams() {
		out.Params = append(out.Params, RuleParam{
			Name: p.Name, Label: p.Label, Explanation: p.Explanation, Unit: p.Unit, Default: p.Default,
			Value: info.Values[p.Name], Min: p.Min, Max: p.Max,
		})
	}
	if info.LastRun != nil {
		last := ruleRunOf(info.LastRunID, *info.LastRun)
		out.LastRun = &last
	}
	return out, nil
}

func (s *server) updateRule(ctx context.Context, in *updateRuleInput) (*ruleUpdateOutput, error) {
	info, err := s.Findings.UpdateRule(ctx, in.ID, detection.Setting{Enabled: in.Body.Enabled, Params: in.Body.Params})
	if err != nil {
		return nil, problemOf(err)
	}
	rule, err := ruleOf(info)
	if err != nil {
		return nil, problemOf(err)
	}
	states, err := s.pluginRuleStates(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	withPlugin(&rule, states)
	out := &ruleUpdateOutput{Body: RuleUpdate{Rule: rule}}
	j, err := s.analyzeIfData(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	if j != nil {
		job := jobOf(*j)
		out.Body.Job = &job
	}
	return out, nil
}
