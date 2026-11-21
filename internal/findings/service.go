// Package findings stores the findings of the rules and gives them a stable
// identity. It follows their lifecycle, sorts them by priority, and keeps the
// review actions and suppressions of the user (section 5.6).
package findings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Service runs the analysis and keeps the findings of one workspace.
type Service struct {
	store  *storage.Store
	engine *analytics.Engine
	rules  []detection.Rule
	// pluginRules gives the rules of the plugins at each analysis run. Nil means none.
	pluginRules PluginRules
	// pluginRuleList gives the rules of the plugins at each read of the rules. Nil means pluginRules.
	pluginRuleList func(ctx context.Context) ([]detection.Rule, error)
	version        string
	now            func() time.Time
	// mu makes the save of an analysis run and the review actions take turns,
	// so that neither writes over a change of the other.
	mu sync.Mutex
}

// New returns the findings service of a workspace. version is the engine
// version that each analysis run records.
func New(store *storage.Store, engine *analytics.Engine, rules []detection.Rule, version string) *Service {
	return &Service{store: store, engine: engine, rules: rules, version: version, now: func() time.Time { return time.Now().UTC() }}
}

// PluginRules returns the rules of all valid rule plugins, also of the plugins that are off (section 5.11.4).
// release frees what the rules opened for their evaluation, for example the sandbox of the YAML rules.
type PluginRules func(ctx context.Context) (rules []detection.Rule, release func() error, err error)

// SetPluginRules makes each analysis run and each read of the rules use the rules of the plugins too. The plugin
// folder can change at each moment, so the service reads them each time.
func (s *Service) SetPluginRules(fn PluginRules) { s.pluginRules = fn }

// SetPluginRuleList gives the rules of the plugins for the reads of the rules, for example the rule names of the
// findings. It can skip the checks of the files that a run needs, so that each read stays fast.
func (s *Service) SetPluginRuleList(fn func(ctx context.Context) ([]detection.Rule, error)) {
	s.pluginRuleList = fn
}

// allRules returns the built-in rules and the rules of the plugins. The caller calls release after the evaluation.
func (s *Service) allRules(ctx context.Context) (rules []detection.Rule, release func() error, err error) {
	if s.pluginRules == nil {
		return s.rules, func() error { return nil }, nil
	}
	extra, release, err := s.pluginRules(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("read the plugin rules: %w", err)
	}
	return append(slices.Clip(s.rules), extra...), release, nil
}

// ruleList returns the built-in rules and the rules of the plugins, for a read of their descriptions.
func (s *Service) ruleList(ctx context.Context) ([]detection.Rule, error) {
	if s.pluginRuleList != nil {
		extra, err := s.pluginRuleList(ctx)
		if err != nil {
			return nil, fmt.Errorf("read the plugin rules: %w", err)
		}
		return append(slices.Clip(s.rules), extra...), nil
	}
	rules, release, err := s.allRules(ctx)
	if err != nil {
		return nil, err
	}
	return rules, release()
}

// ErrNoData is the error of a request to analyze a workspace with no cost data.
var ErrNoData = domain.Errorf(domain.KindConflict, "Import a billing file or the sample data first.",
	"The workspace has no cost data to analyze.")

// HasData reports whether the workspace has cost data that an analysis run can read.
func (s *Service) HasData(ctx context.Context) (bool, error) { return s.engine.HasData(ctx) }

// HasNewRules reports whether the latest analysis run had data and did not know a rule or a rule version of this version.
// A new version can add or change rules, and one run then shows their results, their next steps and their data needs (section 5.6).
func (s *Service) HasNewRules(ctx context.Context) (bool, error) {
	runs, err := s.store.AnalysisRuns(ctx, 1)
	if err != nil || len(runs) == 0 || runs[0].ReferenceDate == nil {
		return false, err
	}
	all, err := s.ruleList(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range all {
		if !slices.ContainsFunc(runs[0].Rules, func(x storage.RuleRun) bool { return x.RuleID == r.ID() && x.Version == r.Version() }) {
			return true, nil
		}
	}
	return false, nil
}

// Analyze runs all enabled rules and saves the run and the findings.
// On a workspace with no cost data, no rule runs, and the run ends all
// active findings. progress receives the percent done and the current step.
func (s *Service) Analyze(ctx context.Context, jobID string, progress func(int, string)) (storage.AnalysisRun, error) {
	started := s.now()
	progress(5, "Reading the data coverage")
	cov, err := s.engine.Coverage(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	stored, err := s.store.Settings(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	lookback, err := lookbackDays(stored)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	if cov.Empty {
		progress(90, "Saving the findings")
		return s.save(ctx, storage.AnalysisRun{JobID: jobID, StartedAt: started, LookbackDays: lookback, EngineVersion: s.version}, nil)
	}
	available, err := s.available(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	accounts, err := s.accounts(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	ref := *cov.ReferenceDate
	shared, err := s.engine.SharedNames(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	all, release, err := s.allRules(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	settings, err := detection.LoadSettings(all, stored)
	if err != nil {
		return storage.AnalysisRun{}, errors.Join(err, release())
	}
	rc := detection.RuleContext{Accounts: accounts, LookbackDays: lookback, Analytics: s.engine, Available: available, SharedNames: shared}
	outcomes, err := detection.Run(ctx, all, settings, rc, func(done, total int, name string) {
		progress(10+80*done/max(total, 1), "Running the rule "+name)
	})
	if err := errors.Join(err, release()); err != nil {
		return storage.AnalysisRun{}, err
	}
	if err := s.applyOverrides(ctx, outcomes, shared); err != nil {
		return storage.AnalysisRun{}, err
	}
	progress(90, "Saving the findings")
	return s.save(ctx, storage.AnalysisRun{
		JobID: jobID, StartedAt: started, ReferenceDate: &ref, LookbackDays: lookback, EngineVersion: s.version,
		Coverage: storage.RunCoverage{
			FirstDate: cov.FirstDate, DataEndDate: cov.DataEndDate,
			DataDays: cov.FirstDate.DaysUntil(*cov.DataEndDate) + 1 - len(cov.MissingDays),
			Accounts: runAccounts(accounts),
		},
	}, outcomes)
}

// resourceNames returns the short names of the resources of the optimization findings, so that the rule notes about
// them use the same names as the other notes (section 5.4.3, rule 6).
func (s *Service) resourceNames(ctx context.Context, current []storage.Finding) (map[string]string, error) {
	var ids []string
	for _, f := range current {
		t, _ := domain.FindingTypeOf(f.RuleID)
		if id := scopeValue(f.Scope, domain.DimensionResource); t == domain.FindingOptimize && id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	shared, err := s.engine.SharedNames(ctx)
	if err != nil {
		return nil, err
	}
	return s.engine.DisplayNames(ctx, ids, shared)
}

// accounts returns the coverage of each account and currency that the rules read.
func (s *Service) accounts(ctx context.Context) ([]detection.AccountCoverage, error) {
	dates, err := s.engine.AccountDates(ctx)
	if err != nil {
		return nil, err
	}
	return detection.Accounts(dates), nil
}

func runAccounts(accounts []detection.AccountCoverage) []storage.RunAccount {
	out := make([]storage.RunAccount, len(accounts))
	for i, a := range accounts {
		out[i] = storage.RunAccount{
			Provider: a.Provider, BillingAccountID: a.ID, Currency: a.Currency, FirstDate: a.FirstDate, ReferenceDate: a.ReferenceDate,
		}
	}
	return out
}

// save gives the run its ID and writes it with the findings of its outcomes
// and the measured savings of the resolved findings.
func (s *Service) save(ctx context.Context, run storage.AnalysisRun, outcomes []detection.Outcome) (storage.AnalysisRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if run.ID, err = s.store.NextRunID(ctx); err != nil {
		return storage.AnalysisRun{}, err
	}
	current, err := s.store.Findings(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	sups, err := s.store.Suppressions(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	reviewed, err := s.store.ReviewedKeys(ctx)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	run.FinishedAt = s.now()
	names, err := s.resourceNames(ctx, current)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	changes, err := reconcile(run, outcomes, current, sups, reviewed, names)
	if err != nil {
		return storage.AnalysisRun{}, err
	}
	if err := s.addMeasurements(ctx, &changes, current); err != nil {
		return storage.AnalysisRun{}, err
	}
	if err := s.store.SaveAnalysis(ctx, changes); err != nil {
		return storage.AnalysisRun{}, err
	}
	return changes.Run, nil
}

// available returns the data needs that the workspace has. Hourly costs and schedules do not exist yet.
func (s *Service) available(ctx context.Context) ([]domain.DataNeed, error) {
	out := []domain.DataNeed{domain.NeedCostDaily}
	quantity, err := s.engine.HasQuantity(ctx)
	if err != nil {
		return nil, err
	}
	if quantity {
		out = append(out, domain.NeedConsumedQuantity)
	}
	n, err := s.engine.Needs(ctx)
	if err != nil {
		return nil, err
	}
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(m string) bool { return slices.Contains(n.Metrics, m) })
	}
	for need, ok := range map[domain.DataNeed]bool{
		domain.NeedResourceID: n.ResourceIDs, domain.NeedInventory: n.Inventory, domain.NeedMetricCPU: has(domain.MetricCPU),
		domain.NeedMetricStorage: has(domain.MetricStorageUsed), domain.NeedMetricGPU: has(domain.MetricGPU),
		domain.NeedMetricInference: has(domain.MetricInferenceReqs, domain.MetricInferenceToks),
		domain.NeedIdentityLinks:   len(n.LinkedMetrics) > 0 || n.LinkedInventory,
		domain.NeedKubernetes:      has(domain.MetricK8sCPURequest) && has(domain.MetricK8sCPUUsage) && n.Allocated,
	} {
		if ok {
			out = append(out, need)
		}
	}
	slices.Sort(out)
	return out, nil
}

func lookbackDays(stored map[string]json.RawMessage) (int, error) {
	raw, ok := stored[domain.LookbackSetting]
	if !ok {
		return domain.DefaultLookbackDays, nil
	}
	var days int
	if err := json.Unmarshal(raw, &days); err != nil {
		return 0, fmt.Errorf("read setting %s: %w", domain.LookbackSetting, err)
	}
	return days, nil
}

// Runs returns up to limit analysis runs, newest first.
func (s *Service) Runs(ctx context.Context, limit int) ([]storage.AnalysisRun, error) {
	return s.store.AnalysisRuns(ctx, limit)
}
