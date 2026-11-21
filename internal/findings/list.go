package findings

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Filter selects one list of findings.
type Filter struct {
	Tab  domain.FindingTab
	Type domain.FindingType
	// MinConfidence keeps findings with this confidence or higher. Empty keeps all.
	MinConfidence domain.Confidence
	Currency      domain.Currency
	Limit         int
	// Offset skips this many findings of the list, for the next page.
	Offset int
}

// List is one list of findings with the counts of all lists.
type List struct {
	Findings []storage.Finding
	// Total is the number of findings in the list before the limit.
	Total int
	// Counts ignores the tab but applies the other filters.
	Counts     map[domain.FindingTab]int
	Currencies []domain.Currency
	// Suppressions holds the suppressions that hid findings of the list, by ID.
	Suppressions map[string]SuppressionInfo
	// Reviews holds the latest review action that is not undone of the findings of the list, by finding key.
	Reviews map[string]storage.ReviewEvent
	// SavingsTotals are the potential savings totals of the open, active optimization findings in each currency (section 5.5).
	SavingsTotals []savings.Total
	// HasSavings is true when the workspace has optimization findings in some list, with no filter.
	HasSavings bool
}

// SuppressionInfo is a suppression with the names that the UI shows.
type SuppressionInfo struct {
	storage.Suppression
	RuleName    string
	SourceTitle string
	HiddenCount int
}

// Detail is one finding with its rule name, its suppression, and its history.
type Detail struct {
	Finding     storage.Finding
	RuleName    string
	Suppression *SuppressionInfo
	Runs        []storage.FindingEvent
	Reviews     []storage.ReviewEvent
}

// TabOf returns the list that a finding is in. An open finding that the
// latest run did not reproduce is in the ended list.
func TabOf(f storage.Finding) domain.FindingTab {
	if f.Status == domain.ReviewOpen && f.DetectionState == domain.DetectionNoLongerDetected {
		return domain.TabEnded
	}
	return domain.FindingTab(f.Status)
}

// atLeast reports whether confidence c is min or higher.
func atLeast(c, min domain.Confidence) bool {
	levels := domain.Confidence("").Values()
	return min == "" || slices.Index(levels, c) <= slices.Index(levels, min)
}

// List returns the findings of one list, sorted by currency and then by
// priority, highest first (section 5.6).
func (s *Service) List(ctx context.Context, f Filter) (List, error) {
	all, err := s.store.Findings(ctx)
	if err != nil {
		return List{}, err
	}
	out := List{Counts: map[domain.FindingTab]int{}, Currencies: []domain.Currency{}, Findings: []storage.Finding{}}
	// The savings total uses the same filters as the list, so that it matches the shown findings.
	var matched []storage.Finding
	for _, x := range all {
		if !slices.Contains(out.Currencies, x.Impact.Currency) {
			out.Currencies = append(out.Currencies, x.Impact.Currency)
		}
		t, err := domain.FindingTypeOf(x.RuleID)
		if err != nil {
			return List{}, err
		}
		out.HasSavings = out.HasSavings || t == domain.FindingOptimize
		if (f.Type != "" && t != f.Type) || !atLeast(x.Confidence, f.MinConfidence) || (f.Currency != "" && x.Impact.Currency != f.Currency) {
			continue
		}
		matched = append(matched, x)
		tab := TabOf(x)
		out.Counts[tab]++
		if tab == f.Tab {
			out.Findings = append(out.Findings, x)
		}
	}
	byCurrency, err := s.currencyOrder(ctx, all)
	if err != nil {
		return List{}, err
	}
	slices.SortFunc(out.Currencies, byCurrency)
	out.SavingsTotals = Totals(matched)
	slices.SortStableFunc(out.SavingsTotals, func(a, b savings.Total) int { return byCurrency(a.Currency, b.Currency) })
	order, err := s.ranking(ctx, byCurrency)
	if err != nil {
		return List{}, err
	}
	slices.SortFunc(out.Findings, order)
	out.Total = len(out.Findings)
	out.Findings = out.Findings[min(f.Offset, len(out.Findings)):]
	if f.Limit > 0 && len(out.Findings) > f.Limit {
		out.Findings = out.Findings[:f.Limit]
	}
	infos, err := s.suppressionInfos(ctx, all)
	if err != nil {
		return List{}, err
	}
	reviews, err := s.store.LatestReviews(ctx)
	if err != nil {
		return List{}, err
	}
	out.Suppressions, out.Reviews = map[string]SuppressionInfo{}, map[string]storage.ReviewEvent{}
	for _, x := range out.Findings {
		if info, ok := infos[x.SuppressionID]; ok {
			out.Suppressions[x.SuppressionID] = info
		}
		if r, ok := reviews[x.Key]; ok {
			out.Reviews[x.Key] = r
		}
	}
	return out, nil
}

// currencyOrder sorts currencies like the coverage of the workspace: the main
// currency, the one with the most cost, first. A currency with no cost data
// comes last, in alphabetical order. Findings in at most one currency need no
// order, so it reads the coverage only for more currencies.
func (s *Service) currencyOrder(ctx context.Context, all []storage.Finding) (func(a, b domain.Currency) int, error) {
	if len(all) == 0 || !slices.ContainsFunc(all[1:], func(f storage.Finding) bool { return f.Impact.Currency != all[0].Impact.Currency }) {
		return cmp.Compare[domain.Currency], nil
	}
	cov, err := s.engine.Coverage(ctx)
	if err != nil {
		return nil, err
	}
	return cov.CurrencyOrder(), nil
}

// ranking returns the order of the findings (section 5.6):
//  1. by currency, the main currency first
//  2. the findings whose cost continues before the events that ended more than
//     30 days before the reference date of their account in the latest run
//  3. by priority and impact, highest first
func (s *Service) ranking(ctx context.Context, byCurrency func(a, b domain.Currency) int) (func(a, b storage.Finding) int, error) {
	runs, err := s.store.AnalysisRuns(ctx, 1)
	if err != nil {
		return nil, err
	}
	var run storage.AnalysisRun
	if len(runs) > 0 {
		run = runs[0]
	}
	return func(a, b storage.Finding) int {
		if c := byCurrency(a.Impact.Currency, b.Impact.Currency); c != 0 {
			return c
		}
		if pa, pb := pastEvent(run, a), pastEvent(run, b); pa != pb {
			if pa {
				return 1
			}
			return -1
		}
		return byPriority(a, b)
	}, nil
}

// byPriority sorts by priority and impact, highest first.
func byPriority(a, b storage.Finding) int {
	if c := b.Priority.CmpTo(a.Priority); c != 0 {
		return c
	}
	if c := b.Impact.Amount.CmpTo(a.Impact.Amount); c != 0 {
		return c
	}
	return strings.Compare(a.Key, b.Key)
}

// ByStatus returns the findings with one of the review statuses, in the order
// of the Findings screen. Each finding has its evidence, its rule name, and its
// latest review action that is not undone. It waits for a running save, so
// that it reads the findings of one analysis run.
func (s *Service) ByStatus(ctx context.Context, statuses []domain.ReviewStatus) ([]Detail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.store.Findings(ctx)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(f storage.Finding) bool { return !slices.Contains(statuses, f.Status) })
	byCurrency, err := s.currencyOrder(ctx, all)
	if err != nil {
		return nil, err
	}
	order, err := s.ranking(ctx, byCurrency)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(all, order)
	reviews, err := s.store.LatestReviews(ctx)
	if err != nil {
		return nil, err
	}
	names, err := s.ruleNames(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Detail, len(all))
	for i, f := range all {
		full, err := s.store.GetFinding(ctx, f.Key)
		if err != nil {
			return nil, err
		}
		out[i] = Detail{Finding: full, RuleName: nameOf(names, f.RuleID)}
		if r, ok := reviews[f.Key]; ok {
			out[i].Reviews = []storage.ReviewEvent{r}
		}
	}
	return out, nil
}

// Get returns one finding with its evidence and its history.
func (s *Service) Get(ctx context.Context, key string) (Detail, error) {
	f, err := s.finding(ctx, key)
	if err != nil {
		return Detail{}, err
	}
	names, err := s.ruleNames(ctx)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Finding: f, RuleName: nameOf(names, f.RuleID)}
	if d.Runs, err = s.store.FindingEvents(ctx, key); err != nil {
		return Detail{}, err
	}
	if d.Reviews, err = s.store.ReviewEvents(ctx, key); err != nil {
		return Detail{}, err
	}
	if f.SuppressionID == "" {
		return d, nil
	}
	all, err := s.store.Findings(ctx)
	if err != nil {
		return Detail{}, err
	}
	infos, err := s.suppressionInfos(ctx, all)
	if err != nil {
		return Detail{}, err
	}
	if info, ok := infos[f.SuppressionID]; ok {
		d.Suppression = &info
	}
	return d, nil
}

// Suppressions returns the suppressions that hide new findings now, newest first.
func (s *Service) Suppressions(ctx context.Context) ([]SuppressionInfo, error) {
	all, err := s.store.Findings(ctx)
	if err != nil {
		return nil, err
	}
	infos, err := s.suppressionInfos(ctx, all)
	if err != nil {
		return nil, err
	}
	sups, err := s.store.Suppressions(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := []SuppressionInfo{}
	for _, sup := range sups {
		if sup.Active(now) {
			out = append(out, infos[sup.ID])
		}
	}
	return out, nil
}

func (s *Service) suppressionInfos(ctx context.Context, all []storage.Finding) (map[string]SuppressionInfo, error) {
	sups, err := s.store.Suppressions(ctx)
	if err != nil {
		return nil, err
	}
	titles := make(map[string]string, len(all))
	hidden := map[string]int{}
	for _, f := range all {
		titles[f.Key] = f.Title
		if f.SuppressionID != "" {
			hidden[f.SuppressionID]++
		}
	}
	names, err := s.ruleNames(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]SuppressionInfo, len(sups))
	for _, sup := range sups {
		out[sup.ID] = SuppressionInfo{
			Suppression: sup, RuleName: nameOf(names, sup.RuleID), SourceTitle: titles[sup.SourceFindingKey], HiddenCount: hidden[sup.ID],
		}
	}
	return out, nil
}

// ruleNames returns the name of each rule, also of each installed rule plugin, by rule ID.
func (s *Service) ruleNames(ctx context.Context) (map[string]string, error) {
	rules, err := s.ruleList(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rules))
	for _, r := range rules {
		out[r.ID()] = r.Name()
	}
	return out, nil
}

// nameOf returns the name of a rule, or its ID when the rule no longer exists, for example a removed plugin rule.
func nameOf(names map[string]string, id string) string {
	if name, ok := names[id]; ok {
		return name
	}
	return id
}

// errNoFinding is the error of a key that names no finding. It does not show
// the key, because a user follows a link and does not type the key.
var errNoFinding = domain.Errorf(domain.KindNotFound, "Check the key in the list of findings.",
	"This finding does not exist.")

// finding returns one finding with its evidence, or errNoFinding.
func (s *Service) finding(ctx context.Context, key string) (storage.Finding, error) {
	f, err := s.store.GetFinding(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return storage.Finding{}, errNoFinding
	}
	return f, err
}
