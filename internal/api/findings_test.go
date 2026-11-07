package api

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestAnalysisOnAnEmptyWorkspace(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/analysis-runs", "", nil), http.StatusConflict)

	var runs AnalysisRunList
	s.json(t, http.MethodGet, "/api/v1/analysis-runs", nil, http.StatusOK, &runs)
	if len(runs.Runs) != 0 {
		t.Fatalf("got runs %+v", runs)
	}
	var rules RuleList
	s.json(t, http.MethodGet, "/api/v1/rules", nil, http.StatusOK, &rules)
	ids := make([]string, len(rules.Rules))
	for i, r := range rules.Rules {
		ids[i] = r.ID
		family, _, _ := strings.Cut(r.ID, ".")
		if !r.Enabled || r.LastRun != nil || string(r.Type) != family || len(r.Requires) == 0 {
			t.Errorf("rule %s: got %+v", r.ID, r)
		}
	}
	want := []string{"anomaly.new_cost", "anomaly.off_schedule", "anomaly.period_change", "anomaly.spike",
		"anomaly.sustained_growth", "anomaly.unit_rate_change", "anomaly.usage_change", "optimize.gpu_utilization",
		"optimize.idle_compute", "optimize.inference_unit_cost", "optimize.k8s_requests", "optimize.log_retention",
		"optimize.oversized", "optimize.unattached_storage"}
	if !slices.Equal(ids, want) {
		t.Fatalf("got rules %v, want %v", ids, want)
	}

	var upd RuleUpdate
	s.json(t, http.MethodPut, "/api/v1/rules/anomaly.spike/params", RuleSettingsRequest{
		Enabled: true, Params: map[string]domain.Decimal{"min_z": domain.MustDecimal("4")},
	}, http.StatusOK, &upd)
	if upd.Job != nil || upd.Rule.Params[0].Name != "min_z" || upd.Rule.Params[0].Value.String() != "4" ||
		upd.Rule.Params[0].Default.String() != "3.5" {
		t.Fatalf("got %+v", upd)
	}

	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings", nil, http.StatusOK, &list)
	if len(list.Findings) != 0 || list.Total != 0 || list.Counts != (FindingCounts{}) || len(list.Currencies) != 0 {
		t.Fatalf("got %+v", list)
	}
	var sups SuppressionList
	s.json(t, http.MethodGet, "/api/v1/suppressions", nil, http.StatusOK, &sups)
	if len(sups.Suppressions) != 0 {
		t.Fatalf("got %+v", sups)
	}
}

func TestM2InputIsValidated(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	key := "/api/v1/findings/anomaly.spike.0123456789abcdef"
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, "/api/v1/findings?status=closed", "", http.StatusUnprocessableEntity},
		{http.MethodGet, "/api/v1/findings?currency=usd", "", http.StatusUnprocessableEntity},
		{http.MethodGet, "/api/v1/findings/not-a-key", "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/findings/not-a-key/review", `{"action":"resolve"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/findings/not-a-key/review/event-1", "", http.StatusNotFound},
		{http.MethodPost, key + "/review", `{"action":"ignore"}`, http.StatusUnprocessableEntity},
		{http.MethodPost, key + "/review", `{"action":"dismiss","reason":"expected","suppress":"forever"}`, http.StatusUnprocessableEntity},
		{http.MethodPost, key + "/review", `{"action":"dismiss"}`, http.StatusUnprocessableEntity},
		{http.MethodPost, key + "/review", `{"action":"dismiss","reason":"other"}`, http.StatusUnprocessableEntity},
		{http.MethodPost, key + "/review", `{"action":"dismiss","reason":"not_relevant","suppress":"30_days"}`, http.StatusUnprocessableEntity},
		{http.MethodPost, key + "/review", `{"action":"resolve","reason":"expected"}`, http.StatusUnprocessableEntity},
		{http.MethodPut, "/api/v1/rules/Spike/params", `{"enabled":true,"params":{}}`, http.StatusUnprocessableEntity},
		{http.MethodPut, "/api/v1/rules/anomaly.spike/params", `{"enabled":true,"params":{"min_z":"1e3"}}`, http.StatusUnprocessableEntity},
		{http.MethodPut, "/api/v1/rules/anomaly.spike/params", `{"enabled":true,"params":{"min_z":"0.5"}}`, http.StatusUnprocessableEntity},
		{http.MethodPut, "/api/v1/rules/anomaly.spike/params", `{"enabled":true,"params":{"min_history_days":"14.5"}}`, http.StatusUnprocessableEntity},
		{http.MethodPut, "/api/v1/rules/anomaly.spike/params", `{"enabled":true,"params":{"nope":"1"}}`, http.StatusUnprocessableEntity},
		{http.MethodPut, "/api/v1/rules/anomaly.nope/params", `{"enabled":true,"params":{}}`, http.StatusNotFound},
		{http.MethodGet, key, "", http.StatusNotFound},
		{http.MethodPost, key + "/review", `{"action":"resolve"}`, http.StatusNotFound},
		{http.MethodDelete, key + "/review/event-1", "", http.StatusNotFound},
		{http.MethodDelete, "/api/v1/suppressions/sup-1", "", http.StatusNotFound},
	} {
		ct := ""
		if c.body != "" {
			ct = "application/json"
		}
		rec := s.do(t, c.method, c.path, ct, strings.NewReader(c.body))
		if rec.Code != c.status {
			t.Errorf("%s %s %s: got %d, want %d: %s", c.method, c.path, c.body, rec.Code, c.status, rec.Body)
		}
	}
	// A key that names no finding, well formed or not, says so in plain words.
	for _, path := range []string{key, "/api/v1/findings/not-a-key"} {
		if p := decodeProblem(t, s.do(t, http.MethodGet, path, "", nil), http.StatusNotFound); p.Detail != "This finding does not exist." {
			t.Errorf("%s: got %q", path, p.Detail)
		}
	}
}

// analyzeSample imports the sample data and waits for the analysis run that the import starts.
func analyzeSample(t *testing.T, s testServer) {
	t.Helper()
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/imports/sample", nil, http.StatusAccepted, &accepted)
	if j := s.waitJob(t, accepted.Job.ID); j.Status != domain.JobSucceeded {
		t.Fatalf("sample job: %+v", j)
	}
	waitAnalysisJobs(t, s)
}

func waitAnalysisJobs(t *testing.T, s testServer) {
	t.Helper()
	var jobs JobList
	s.json(t, http.MethodGet, "/api/v1/jobs?status=queued,running", nil, http.StatusOK, &jobs)
	for _, j := range jobs.Jobs {
		if j.Kind == domain.JobAnalysisRun {
			if done := s.waitJob(t, j.ID); done.Status != domain.JobSucceeded {
				t.Fatalf("analysis job: %+v", done)
			}
		}
	}
}

func TestSampleImportStartsAnAnalysisRun(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var runs AnalysisRunList
	s.json(t, http.MethodGet, "/api/v1/analysis-runs", nil, http.StatusOK, &runs)
	if len(runs.Runs) != 1 {
		t.Fatalf("got %d runs, want 1", len(runs.Runs))
	}
	r := runs.Runs[0]
	if r.ID != 1 || r.JobID == "" || r.FinishedAt == nil || r.ReferenceDate == nil || r.ReferenceDate.String() != "2026-10-08" ||
		r.Lookback == nil || r.Lookback.From.String() != "2026-07-11" || r.Coverage.DataDays != 120 || len(r.Rules) != 14 {
		t.Fatalf("got run %+v", r)
	}
	for _, rr := range r.Rules {
		want := domain.RuleEvaluated
		if rr.RuleID == "anomaly.off_schedule" {
			want = domain.RuleMissingData
		}
		if rr.Status != want || rr.RunID != 1 {
			t.Errorf("rule %s: got %+v", rr.RuleID, rr)
		}
	}

	var all FindingList
	s.json(t, http.MethodGet, "/api/v1/findings", nil, http.StatusOK, &all)
	if all.Total != 12 || all.Counts.Open != 12 || !slices.Equal(all.Currencies, []domain.Currency{"USD", "EUR"}) {
		t.Fatalf("got %d findings, counts %+v, currencies %v", all.Total, all.Counts, all.Currencies)
	}
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?type=increase", nil, http.StatusOK, &list)
	keyPattern := regexp.MustCompile(domain.FindingKeyPattern)
	for _, f := range all.Findings {
		if !keyPattern.MatchString(f.Key) || f.Status != domain.ReviewOpen || f.DetectionState != domain.DetectionActive {
			t.Errorf("finding %+v", f)
		}
	}
	// Costs that continue come first, by priority. The spike of Aug 26 ended more than 30 days before the reference date.
	var order []string
	for _, f := range list.Findings {
		order = append(order, f.RuleID)
		if f.SavingsRange != nil {
			t.Errorf("the anomaly %s has savings", f.RuleID)
		}
	}
	if want := []string{"anomaly.new_cost", "anomaly.unit_rate_change", "anomaly.sustained_growth", "anomaly.spike"}; !slices.Equal(order, want) {
		t.Errorf("got the order %v, want %v", order, want)
	}
	var top FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?status=open&currency=USD&limit=3", nil, http.StatusOK, &top)
	if len(top.Findings) != 3 || top.Total != 11 || top.Findings[0].Key != all.Findings[0].Key {
		t.Fatalf("top 3: got %d of %d", len(top.Findings), top.Total)
	}
	var saved FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?type=savings", nil, http.StatusOK, &saved)
	if saved.Total != 8 {
		t.Fatalf("got %d optimization findings", saved.Total)
	}
	for _, f := range saved.Findings {
		if f.SavingsRange == nil || f.SavingsRange.Expected == nil || f.ImpactLabel != domain.ImpactPotentialSavings ||
			f.Impact.Amount.CmpTo(f.SavingsRange.Expected.Amount) != 0 {
			t.Errorf("finding %s: got %+v", f.Title, f.SavingsRange)
		}
	}
	// Each resource counts one time, and the currencies stay apart, the main currency first. The USD total has the node
	// finding of i-web-2 and the workload finding of checkout, so they can overlap.
	totals := saved.SavingsTotals
	if len(totals) != 2 || totals[0].Currency != "USD" || totals[0].Low.Rounded().String() != "506.51" ||
		totals[0].High.Rounded().String() != "1258.18" || totals[0].FindingsCounted != 7 || !totals[0].Overlap || totals[1].Overlap ||
		totals[1].Currency != "EUR" ||
		totals[1].Low.Rounded().String() != "76.71" || totals[1].High.Rounded().String() != "153.42" {
		t.Errorf("got totals %+v", totals)
	}
}

// A delete of all imports leaves no data, so the analysis run after the last
// deletion ends all findings.
func TestDeletingAllDataEndsTheFindings(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var imports ImportList
	s.json(t, http.MethodGet, "/api/v1/imports", nil, http.StatusOK, &imports)
	if len(imports.Imports) == 0 {
		t.Fatal("the sample has no imports")
	}
	for _, imp := range imports.Imports {
		var accepted JobAccepted
		s.json(t, http.MethodDelete, "/api/v1/imports/"+imp.ID, nil, http.StatusAccepted, &accepted)
		if j := s.waitJob(t, accepted.Job.ID); j.Status != domain.JobSucceeded {
			t.Fatalf("delete job: %+v", j)
		}
		waitAnalysisJobs(t, s)
	}

	var open, ended FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?status=open", nil, http.StatusOK, &open)
	s.json(t, http.MethodGet, "/api/v1/findings?status=ended", nil, http.StatusOK, &ended)
	if open.Total != 0 || ended.Total != 12 {
		t.Fatalf("got %d open and %d ended findings, want 0 and 12", open.Total, ended.Total)
	}
	for _, f := range ended.Findings {
		if f.DetectionState != domain.DetectionNoLongerDetected {
			t.Errorf("finding %s: got detection state %s", f.Key, f.DetectionState)
		}
	}
	var runs AnalysisRunList
	s.json(t, http.MethodGet, "/api/v1/analysis-runs?limit=1", nil, http.StatusOK, &runs)
	if r := runs.Runs[0]; r.ReferenceDate != nil || r.Lookback != nil || r.Coverage.DataDays != 0 || len(r.Rules) != 0 {
		t.Fatalf("got run %+v", r)
	}
}

func findByRule(t *testing.T, list FindingList, rule string) FindingSummary {
	t.Helper()
	i := slices.IndexFunc(list.Findings, func(f FindingSummary) bool { return f.RuleID == rule })
	if i < 0 {
		t.Fatalf("no finding of rule %s", rule)
	}
	return list.Findings[i]
}

func TestReviewUndoAndSuppressionsOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings", nil, http.StatusOK, &list)
	path := "/api/v1/findings/" + findByRule(t, list, "anomaly.spike").Key

	var detail FindingDetail
	s.json(t, http.MethodGet, path, nil, http.StatusOK, &detail)
	if detail.RuleName != "Spikes" || len(detail.Evidence) != 3 || detail.Evidence[0].ID != "E1" || len(detail.NextSteps.Investigate) == 0 ||
		!detail.NextSteps.Generic || len(detail.History) != 1 || detail.History[0].Run == nil || detail.History[0].Run.Kind != domain.EventFound {
		t.Fatalf("got detail %+v", detail)
	}

	var dismissed ReviewResult
	s.json(t, http.MethodPost, path+"/review", ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected,
		Suppress: domain.Suppress90Days}, http.StatusCreated, &dismissed)
	if dismissed.Event.SuppressionID == "" || dismissed.Finding.Status != domain.ReviewDismissed {
		t.Fatalf("got %+v", dismissed)
	}
	decodeProblem(t, s.do(t, http.MethodPost, path+"/review", "application/json",
		strings.NewReader(`{"action":"dismiss","reason":"not_relevant"}`)), http.StatusConflict)
	var dismissedList FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?status=dismissed", nil, http.StatusOK, &dismissedList)
	if r := findByRule(t, dismissedList, "anomaly.spike").Review; r == nil || r.ID != dismissed.Event.ID || r.Reason != domain.DismissExpected {
		t.Fatalf("the dismissed row must show its review: got %+v", r)
	}

	var sups SuppressionList
	s.json(t, http.MethodGet, "/api/v1/suppressions", nil, http.StatusOK, &sups)
	if len(sups.Suppressions) != 1 || sups.Suppressions[0].SourceFindingTitle != detail.Title ||
		sups.Suppressions[0].RuleName != "Spikes" || sups.Suppressions[0].ExpiresAt == nil {
		t.Fatalf("got %+v", sups)
	}

	var acked ReviewResult
	s.json(t, http.MethodPost, path+"/review", ReviewRequest{Action: domain.ActionAcknowledge}, http.StatusCreated, &acked)
	decodeProblem(t, s.do(t, http.MethodDelete, path+"/review/"+dismissed.Event.ID, "", nil), http.StatusConflict)
	s.json(t, http.MethodDelete, path+"/review/"+acked.Event.ID, nil, http.StatusOK, &detail)
	if detail.Status != domain.ReviewDismissed {
		t.Fatalf("after undo of acknowledge: got %s", detail.Status)
	}
	s.json(t, http.MethodDelete, path+"/review/"+dismissed.Event.ID, nil, http.StatusOK, &detail)
	if detail.Status != domain.ReviewOpen || len(detail.History) != 3 || detail.History[2].Review.UndoneAt == nil {
		t.Fatalf("after undo of dismiss: got %s with history %+v", detail.Status, detail.History)
	}
	s.json(t, http.MethodGet, "/api/v1/suppressions", nil, http.StatusOK, &sups)
	if len(sups.Suppressions) != 0 {
		t.Fatalf("undo must delete the suppression: got %+v", sups)
	}

	s.json(t, http.MethodPost, path+"/review", ReviewRequest{Action: domain.ActionDismiss, Reason: domain.DismissExpected,
		Suppress: domain.SuppressNoExpiry}, http.StatusCreated, &dismissed)
	s.json(t, http.MethodDelete, "/api/v1/suppressions/"+dismissed.Event.SuppressionID, nil, http.StatusNoContent, nil)
	s.json(t, http.MethodGet, path, nil, http.StatusOK, &detail)
	if detail.Status != domain.ReviewDismissed {
		t.Fatalf("the source finding must stay dismissed: got %s", detail.Status)
	}
	var restored Suppression
	s.json(t, http.MethodPost, "/api/v1/suppressions/"+dismissed.Event.SuppressionID+"/restore", nil, http.StatusOK, &restored)
	s.json(t, http.MethodGet, "/api/v1/suppressions", nil, http.StatusOK, &sups)
	if restored.ID != dismissed.Event.SuppressionID || len(sups.Suppressions) != 1 {
		t.Fatalf("got %+v and %+v", restored, sups)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/suppressions/"+restored.ID+"/restore", "", nil), http.StatusConflict)
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/suppressions/no-such-id/restore", "", nil), http.StatusNotFound)
}

func TestRuleChangeStartsAnAnalysisRun(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings", nil, http.StatusOK, &list)
	spike := findByRule(t, list, "anomaly.spike")

	var upd RuleUpdate
	s.json(t, http.MethodPut, "/api/v1/rules/anomaly.spike/params", RuleSettingsRequest{Enabled: false, Params: map[string]domain.Decimal{}},
		http.StatusOK, &upd)
	if upd.Job == nil || upd.Rule.Enabled {
		t.Fatalf("got %+v", upd)
	}
	s.waitJob(t, upd.Job.ID)
	s.json(t, http.MethodGet, "/api/v1/findings?status=ended", nil, http.StatusOK, &list)
	if list.Total != 0 {
		t.Fatalf("a rule that is off checked nothing, so its finding must not end: got %+v", list.Findings)
	}
	s.json(t, http.MethodGet, "/api/v1/findings", nil, http.StatusOK, &list)
	findByRule(t, list, spike.RuleID)
	var rules RuleList
	s.json(t, http.MethodGet, "/api/v1/rules", nil, http.StatusOK, &rules)
	for _, r := range rules.Rules {
		off := r.LastRun != nil && r.LastRun.Status == domain.RuleTurnedOff && r.LastRun.Reason == "Off in Settings."
		if r.LastRun == nil || (r.ID == "anomaly.spike") != off {
			t.Errorf("rule %s: last run %+v", r.ID, r.LastRun)
		}
	}
}

func TestLookbackChangeStartsAnAnalysisRun(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var current Settings
	s.json(t, http.MethodGet, "/api/v1/settings", nil, http.StatusOK, &current)

	theme := current
	theme.Theme = ThemeDark
	var upd SettingsUpdate
	s.json(t, http.MethodPut, "/api/v1/settings", theme, http.StatusOK, &upd)
	if upd.Job != nil || upd.Theme != ThemeDark {
		t.Fatalf("a change that is not a window must not start a run: got %+v", upd)
	}

	shorter := theme
	shorter.LookbackWindowDays = 30
	s.json(t, http.MethodPut, "/api/v1/settings", shorter, http.StatusOK, &upd)
	if upd.Job == nil || upd.LookbackWindowDays != 30 {
		t.Fatalf("got %+v", upd)
	}
	s.waitJob(t, upd.Job.ID)
	var runs AnalysisRunList
	s.json(t, http.MethodGet, "/api/v1/analysis-runs", nil, http.StatusOK, &runs)
	if len(runs.Runs) != 2 || runs.Runs[0].JobID != upd.Job.ID || runs.Runs[0].Lookback.From.String() != "2026-09-09" {
		t.Fatalf("the new run must use the new lookback window: got %+v", runs.Runs)
	}
}
