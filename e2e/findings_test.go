//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// expectedFindings is the part of internal/sample/testdata/expected_findings.yaml that the e2e checks use.
type expectedFindings struct {
	DataSet struct {
		ReferenceDate string `yaml:"reference_date"`
		LastDate      string `yaml:"last_date"`
	} `yaml:"data_set"`
	Expected []struct {
		Scenario  string            `yaml:"scenario"`
		Rule      string            `yaml:"rule"`
		Scope     map[string]string `yaml:"scope"`
		Currency  string            `yaml:"currency"`
		Needs     []string          `yaml:"needs"`
		Event     *period           `yaml:"event"`
		Impact    string            `yaml:"impact"`
		FirstDate string            `yaml:"first_date"`
	} `yaml:"expected"`
	NotExpected []struct {
		Scenario string         `yaml:"scenario"`
		Date     string         `yaml:"date"`
		Dates    []string       `yaml:"dates"`
		Scope    map[string]any `yaml:"scope"`
	} `yaml:"not_expected"`
}

func readExpectedFindings(t *testing.T) expectedFindings {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "internal", "sample", "testdata", "expected_findings.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var e expectedFindings
	if err := yaml.Unmarshal(data, &e); err != nil {
		t.Fatalf("expected_findings.yaml: %v", err)
	}
	return e
}

// waitAnalysis waits for each analysis run job that is queued or running.
func (s *server) waitAnalysis() {
	s.t.Helper()
	for _, j := range s.call(http.MethodGet, "/jobs?status=queued,running&limit=50", nil, http.StatusOK).list("jobs") {
		if j.str("kind") == "analysis_run" {
			s.waitJob(j.str("id"))
		}
	}
}

// latestRun returns the newest analysis run.
func (s *server) latestRun() obj {
	s.t.Helper()
	runs := s.call(http.MethodGet, "/analysis-runs?limit=1", nil, http.StatusOK).list("runs")
	if len(runs) == 0 {
		s.t.Fatal("GET /analysis-runs has no run")
	}
	return runs[0]
}

func (s *server) findings(tab string) obj {
	s.t.Helper()
	return s.call(http.MethodGet, "/findings?limit=500&status="+tab, nil, http.StatusOK)
}

// allFindings returns the findings of all lists by key.
func (s *server) allFindings() map[string]obj {
	s.t.Helper()
	out := map[string]obj{}
	for _, tab := range []string{"open", "acknowledged", "dismissed", "resolved", "ended"} {
		for _, f := range s.findings(tab).list("findings") {
			if _, dup := out[f.str("key")]; dup {
				s.t.Errorf("finding %s is in more than one list", f.str("key"))
			}
			out[f.str("key")] = f
		}
	}
	return out
}

// scopeValue returns the only value of a scope filter, or "" when the scope has no such filter.
func scopeValue(f obj, dimension string) string {
	for _, filter := range f.obj("scope").list("filters") {
		if filter.str("dimension") != dimension {
			continue
		}
		values, _ := filter["values"].([]any)
		if len(values) == 1 {
			return values[0].(string)
		}
		return fmt.Sprint(values)
	}
	return ""
}

func optString(f obj, key string) string {
	if !f.has(key) {
		return ""
	}
	return f.str(key)
}

func (s *server) review(key string, body map[string]any, wantStatus int) obj {
	s.t.Helper()
	return s.call(http.MethodPost, "/findings/"+key+"/review", body, wantStatus)
}

func (s *server) undo(key, event string) obj {
	s.t.Helper()
	return s.call(http.MethodDelete, "/findings/"+key+"/review/"+event, nil, http.StatusOK)
}

func checkProblem(t *testing.T, where string, r response, wantStatus int) {
	t.Helper()
	if r.status != wantStatus {
		t.Errorf("%s: status %d, want %d; answer %s", where, r.status, wantStatus, r.body)
		return
	}
	p := obj(decode(t, r.body).(map[string]any))
	if !p.has("title") || !p.has("detail") || optString(p, "fix") == "" {
		t.Errorf("%s: the problem has no title, detail, or fix: %s", where, r.body)
	}
}

// findingKeyOf returns the key of the only open finding of a rule.
func findingKeyOf(t *testing.T, open []obj, rule string) string {
	t.Helper()
	var keys []string
	for _, f := range open {
		if f.str("rule_id") == rule {
			keys = append(keys, f.str("key"))
		}
	}
	if len(keys) != 1 {
		t.Fatalf("open findings of %s: %v, want exactly 1", rule, keys)
	}
	return keys[0]
}

func TestSampleFindings(t *testing.T) {
	s := startServer(t)
	importSample(t, s)
	s.waitAnalysis()
	exp := readExpectedFindings(t)
	run := s.latestRun()
	if optString(run, "reference_date") != exp.DataSet.ReferenceDate {
		t.Errorf("the analysis run after the sample import has the reference date %q, want %s", optString(run, "reference_date"), exp.DataSet.ReferenceDate)
	}

	open := s.findings("open")
	t.Run("expected anomalies", func(t *testing.T) { checkExpectedAnomalies(t, exp, open) })
	t.Run("rules", func(t *testing.T) { checkRules(t, s, open) })
	t.Run("detail", func(t *testing.T) { checkDetail(t, s, open.list("findings")) })
	t.Run("review and undo", func(t *testing.T) { checkReviews(t, s, open.list("findings")) })
	t.Run("suppressed finding", func(t *testing.T) { checkSuppressedFinding(t, s) })
	t.Run("re-run keeps identity and review", func(t *testing.T) { checkRerun(t, s) })
	t.Run("lookback window", func(t *testing.T) { checkLookback(t, s) })
	t.Run("cli", func(t *testing.T) { checkFindingsCLI(t, s) })
	t.Run("deleted import ends the findings", func(t *testing.T) { checkDeleteEndsFindings(t, s) })
}

func checkExpectedAnomalies(t *testing.T, exp expectedFindings, open obj) {
	list := open.list("findings")
	checkMoney(t, "GET /findings", map[string]any(open))
	matched := map[string]bool{}
	for _, e := range exp.Expected {
		if len(e.Needs) > 0 {
			continue
		}
		var found []obj
		for _, f := range list {
			if f.str("rule_id") != e.Rule {
				continue
			}
			ok := true
			for dim, v := range e.Scope {
				if scopeValue(f, dim) != v {
					ok = false
				}
			}
			if ok {
				found = append(found, f)
			}
		}
		if len(found) != 1 {
			t.Errorf("%s: %d open findings of %s with the scope %v, want 1", e.Scenario, len(found), e.Rule, e.Scope)
			continue
		}
		f := found[0]
		matched[f.str("key")] = true
		where := e.Scenario + " (" + f.str("key") + ")"
		if c := f.obj("impact").str("currency"); c != e.Currency {
			t.Errorf("%s: impact currency %s, want %s", where, c, e.Currency)
		}
		if got := scopeValue(f, "currency"); got != "" {
			t.Errorf("%s: unexpected currency filter %s", where, got)
		}
		if cs, _ := f.obj("scope")["currencies"].([]any); len(cs) != 1 || cs[0] != e.Currency {
			t.Errorf("%s: scope currencies %v, want [%s]", where, cs, e.Currency)
		}
		if e.Event != nil && (optString(f, "event_start") != e.Event.From || optString(f, "event_end") != e.Event.To) {
			t.Errorf("%s: event %s to %s, want %s to %s", where, optString(f, "event_start"), optString(f, "event_end"), e.Event.From, e.Event.To)
		}
		if e.FirstDate != "" && optString(f, "event_start") != e.FirstDate {
			t.Errorf("%s: event start %s, want %s", where, optString(f, "event_start"), e.FirstDate)
		}
		if e.Impact != "" && f.str("impact_label") != e.Impact {
			t.Errorf("%s: impact label %s, want %s", where, f.str("impact_label"), e.Impact)
		}
		if amount(t, f.obj("impact")).Sign() <= 0 {
			t.Errorf("%s: impact %s is not positive", where, f.obj("impact").str("amount"))
		}
		if f.str("status") != "open" || f.str("detection_state") != "active" {
			t.Errorf("%s: status %s and detection state %s, want open and active", where, f.str("status"), f.str("detection_state"))
		}
	}
	for _, f := range list {
		if !matched[f.str("key")] {
			t.Errorf("unexpected open finding: %s %q scope %s event %s to %s", f.str("key"), f.str("title"), mustJSON(f["scope"]), optString(f, "event_start"), optString(f, "event_end"))
		}
	}
	if n := open.obj("counts").int("open"); int(n) != len(list) || open.int("total") != n {
		t.Errorf("counts.open %d and total %d, but the list has %d findings", n, open.int("total"), len(list))
	}
	checkNotExpected(t, exp, list)
}

func checkNotExpected(t *testing.T, exp expectedFindings, list []obj) {
	starts := map[string]bool{}
	for _, f := range list {
		where := f.str("key")
		if f.str("rule_id") == "anomaly.usage_change" {
			t.Errorf("%s: a usage change finding, want none (the spike explains the same event)", where)
		}
		id := f.str("rule_id") + mustJSON(f["scope"]) + optString(f, "event_start")
		if starts[id] {
			t.Errorf("%s: two findings with the same rule, scope, and event start", where)
		}
		starts[id] = true
		if end := optString(f, "event_end"); end > exp.DataSet.ReferenceDate {
			t.Errorf("%s: the event ends on %s, after the reference date %s (provisional days)", where, end, exp.DataSet.ReferenceDate)
		}
		for _, n := range exp.NotExpected {
			if svc, ok := n.Scope["service"]; ok {
				var services []string
				switch v := svc.(type) {
				case string:
					services = []string{v}
				case []any:
					for _, x := range v {
						services = append(services, x.(string))
					}
				}
				if slices.Contains(services, scopeValue(f, "service")) && !(scopeValue(f, "service") == "Data Transfer" && optString(f, "event_start") == "2026-08-26") {
					t.Errorf("%s: %s: a finding for %s", where, n.Scenario, scopeValue(f, "service"))
				}
			}
			if n.Date != "" && optString(f, "event_start") != "" && optString(f, "event_start") <= n.Date && n.Date <= optString(f, "event_end") {
				t.Errorf("%s: %s: an event on %s", where, n.Scenario, n.Date)
			}
			for _, d := range n.Dates {
				if optString(f, "event_start") == d || optString(f, "event_end") == d {
					t.Errorf("%s: %s: an event on %s", where, n.Scenario, d)
				}
			}
		}
	}
}

func checkRules(t *testing.T, s *server, open obj) {
	counts := map[string]int{}
	for _, f := range open.list("findings") {
		counts[f.str("rule_id")]++
	}
	rules := s.call(http.MethodGet, "/rules", nil, http.StatusOK).list("rules")
	if len(rules) == 0 {
		t.Fatal("GET /rules has no rules")
	}
	seen := map[string]bool{}
	for _, r := range rules {
		id := r.str("id")
		seen[id] = true
		if !r.has("last_run") {
			t.Errorf("rule %s has no last_run after the analysis run", id)
			continue
		}
		last := r.obj("last_run")
		if len(r.list("params")) == 0 && strings.HasPrefix(id, "anomaly.") && id != "anomaly.off_schedule" {
			t.Errorf("rule %s has no params", id)
		}
		needs, _ := last["needs"].([]any)
		switch id {
		case "anomaly.off_schedule":
			if last.str("status") != "missing_data" || optString(last, "reason") == "" {
				t.Errorf("off_schedule: status %s reason %q, want missing_data with a reason", last.str("status"), optString(last, "reason"))
			}
			if !slices.Contains(needs, any("hourly_cost")) || !slices.Contains(needs, any("schedule")) {
				t.Errorf("off_schedule needs %v, want hourly_cost and schedule", needs)
			}
		case "optimize.k8s_requests":
			if last.str("status") != "missing_data" || !slices.Contains(needs, any("kubernetes")) {
				t.Errorf("k8s_requests: last run %s, want missing_data with the need kubernetes", mustJSON(last))
			}
		default:
			if last.str("status") != "evaluated" || len(needs) != 0 || last.has("reason") {
				t.Errorf("rule %s: last run %s, want evaluated with no reason and no needs", id, mustJSON(last))
			}
		}
		// The sample has one metrics alias with no link (section 7.1), so the CPU rules say that they could not use it.
		if notes, _ := last["notes"].([]any); last.has("notes") && !(len(notes) == 1 && strings.Contains(fmt.Sprint(notes[0]), "no link to the bill")) {
			t.Errorf("rule %s has notes on the sample, want none: %v", id, last["notes"])
		}
		if int(last.int("finding_count")) != counts[id] {
			t.Errorf("rule %s: finding_count %d, but %d open findings", id, last.int("finding_count"), counts[id])
		}
	}
	for _, id := range []string{"anomaly.spike", "anomaly.new_cost", "anomaly.sustained_growth", "anomaly.period_change", "anomaly.usage_change", "anomaly.unit_rate_change", "anomaly.off_schedule"} {
		if !seen[id] {
			t.Errorf("GET /rules has no rule %s", id)
		}
	}
}

func checkDetail(t *testing.T, s *server, open []obj) {
	for _, f := range open {
		d := s.call(http.MethodGet, "/findings/"+f.str("key"), nil, http.StatusOK)
		where := "GET /findings/" + f.str("key")
		checkMoney(t, where, map[string]any(d))
		ev := d.list("evidence")
		if len(ev) == 0 || d.str("why_it_matters") == "" || d.obj("observation").str("summary") == "" {
			t.Errorf("%s: no evidence, why_it_matters, or observation summary", where)
		}
		for i, e := range ev {
			if e.str("id") != fmt.Sprintf("E%d", i+1) || !e.has("query_ref") {
				t.Errorf("%s: evidence %d is %s with query_ref %v", where, i, e.str("id"), e.has("query_ref"))
			}
		}
		hist := d.list("history")
		if len(hist) == 0 || !hist[0].has("run") || hist[0].obj("run").str("kind") != "found" {
			t.Errorf("%s: history %s, want a found entry first", where, mustJSON(hist))
		}
	}
	r := s.api(http.MethodGet, "/findings/anomaly.spike.0000000000000000", nil)
	checkProblem(t, "GET of an unknown finding", r, http.StatusNotFound)
}

func checkReviews(t *testing.T, s *server, open []obj) {
	newCost := findingKeyOf(t, open, "anomaly.new_cost")
	rate := findingKeyOf(t, open, "anomaly.unit_rate_change")
	spike := findingKeyOf(t, open, "anomaly.spike")

	for _, c := range []struct{ key, action, status, tab string }{
		{newCost, "acknowledge", "acknowledged", "acknowledged"},
		{rate, "resolve", "resolved", "resolved"},
	} {
		res := s.review(c.key, map[string]any{"action": c.action}, http.StatusCreated)
		if res.obj("finding").str("status") != c.status || res.obj("event").str("action") != c.action {
			t.Errorf("%s %s: %s", c.action, c.key, mustJSON(res))
		}
		list := s.findings(c.tab)
		if !slices.ContainsFunc(list.list("findings"), func(f obj) bool { return f.str("key") == c.key }) {
			t.Errorf("after %s, %s is not in the %s list", c.action, c.key, c.tab)
		}
		if slices.ContainsFunc(s.findings("open").list("findings"), func(f obj) bool { return f.str("key") == c.key }) {
			t.Errorf("after %s, %s is still in the open list", c.action, c.key)
		}
		checkProblem(t, c.action+" twice", s.api(http.MethodPost, "/findings/"+c.key+"/review", map[string]any{"action": c.action}), http.StatusConflict)
		undone := s.undo(c.key, res.obj("event").str("id"))
		if undone.str("status") != "open" {
			t.Errorf("undo of %s on %s: status %s, want open", c.action, c.key, undone.str("status"))
		}
		hist := undone.list("history")
		if last := hist[len(hist)-1]; !last.has("review") || !last.obj("review").has("undone_at") {
			t.Errorf("undo of %s: the history does not show the undone action: %s", c.action, mustJSON(hist))
		}
		r := s.api(http.MethodDelete, "/findings/"+c.key+"/review/"+res.obj("event").str("id"), nil)
		checkProblem(t, "undo twice", r, http.StatusConflict)
	}

	checkProblem(t, "dismiss with no reason", s.api(http.MethodPost, "/findings/"+spike+"/review", map[string]any{"action": "dismiss"}), http.StatusUnprocessableEntity)
	checkProblem(t, "dismiss other with no note", s.api(http.MethodPost, "/findings/"+spike+"/review", map[string]any{"action": "dismiss", "reason": "other"}), http.StatusUnprocessableEntity)
	checkProblem(t, "suppression with not_relevant", s.api(http.MethodPost, "/findings/"+spike+"/review", map[string]any{"action": "dismiss", "reason": "not_relevant", "suppress": "90_days"}), http.StatusUnprocessableEntity)

	before := time.Now()
	res := s.review(spike, map[string]any{"action": "dismiss", "reason": "expected", "suppress": "90_days"}, http.StatusCreated)
	checkSuppression(t, s, spike, res.obj("event"), before)
	if res.obj("finding").str("status") != "dismissed" {
		t.Errorf("dismiss: status %s", res.obj("finding").str("status"))
	}
	if !slices.ContainsFunc(s.findings("dismissed").list("findings"), func(f obj) bool { return f.str("key") == spike }) {
		t.Errorf("the dismissed spike is not in the dismissed list")
	}
	undone := s.undo(spike, res.obj("event").str("id"))
	if undone.str("status") != "open" {
		t.Errorf("undo of the dismissal: status %s", undone.str("status"))
	}
	if n := len(s.call(http.MethodGet, "/suppressions", nil, http.StatusOK).list("suppressions")); n != 0 {
		t.Errorf("after the undo of the dismissal, %d suppressions, want 0", n)
	}
	res = s.review(spike, map[string]any{"action": "dismiss", "reason": "expected", "suppress": "90_days"}, http.StatusCreated)
	checkSuppression(t, s, spike, res.obj("event"), before)
}

// checkSuppression checks the one suppression that a dismissal with the reason expected made.
func checkSuppression(t *testing.T, s *server, key string, event obj, before time.Time) {
	t.Helper()
	sups := s.call(http.MethodGet, "/suppressions", nil, http.StatusOK).list("suppressions")
	if len(sups) != 1 {
		t.Fatalf("GET /suppressions has %d suppressions, want 1", len(sups))
	}
	sup := sups[0]
	if sup.str("id") != optString(event, "suppression_id") || sup.str("source_finding_key") != key || sup.str("reason") != "expected" || sup.str("rule_id") != "anomaly.spike" {
		t.Errorf("suppression %s does not match the dismissal %s", mustJSON(sup), mustJSON(event))
	}
	expires, err := time.Parse(time.RFC3339Nano, optString(sup, "expires_at"))
	if err != nil {
		t.Fatalf("suppression expires_at: %v", err)
	}
	if d := expires.Sub(before); d < 90*24*time.Hour || d > 90*24*time.Hour+5*time.Minute {
		t.Errorf("the suppression expires %v after the dismissal, want 90 days", d)
	}
}

// checkSuppressedFinding lowers the spike limits so that the same scope gets
// new events. The suppression of the spike hides them.
func checkSuppressedFinding(t *testing.T, s *server) {
	sups := s.call(http.MethodGet, "/suppressions", nil, http.StatusOK).list("suppressions")
	if len(sups) != 1 {
		t.Fatalf("%d suppressions, want the one of the spike", len(sups))
	}
	supID := sups[0].str("id")
	low := map[string]any{"enabled": true, "params": map[string]any{"min_z": "1", "min_increase_percent": "1", "min_share_of_monthly_percent": "0", "min_amount": "0"}}
	upd := s.call(http.MethodPut, "/rules/anomaly.spike/params", low, http.StatusOK)
	if !upd.has("job") {
		t.Fatalf("a change of rule settings started no analysis run: %s", mustJSON(upd))
	}
	s.waitJob(upd.obj("job").str("id"))
	s.waitAnalysis()
	var hidden []obj
	for _, f := range s.findings("dismissed").list("findings") {
		if f.has("suppression") {
			hidden = append(hidden, f)
		}
	}
	if len(hidden) == 0 {
		t.Fatal("lower spike limits made no finding that the suppression hid")
	}
	for _, f := range s.findings("open").list("findings") {
		if f.str("rule_id") == "anomaly.spike" && scopeValue(f, "service") == "Data Transfer" && scopeValue(f, "billing_account") == "prod-main" && f.obj("impact").str("currency") == "USD" {
			t.Errorf("%s is open, but the suppression of its scope should hide it", f.str("key"))
		}
	}
	key := hidden[0].str("key")
	d := s.call(http.MethodGet, "/findings/"+key, nil, http.StatusOK)
	if d.obj("suppression").str("id") != supID || !slices.ContainsFunc(d.list("history"), func(h obj) bool {
		return h.has("run") && h.obj("run").str("kind") == "suppressed"
	}) {
		t.Errorf("the hidden finding %s has no suppression %s or no suppressed history entry: %s", key, supID, mustJSON(d))
	}
	if n := sups[0].int("hidden_count"); n != 0 {
		t.Logf("hidden_count before the run: %d", n)
	}
	if n := s.call(http.MethodGet, "/suppressions", nil, http.StatusOK).list("suppressions")[0].int("hidden_count"); int(n) != len(hidden) {
		t.Errorf("hidden_count %d, want %d", n, len(hidden))
	}

	if r := s.api(http.MethodDelete, "/suppressions/"+supID, nil); r.status != http.StatusNoContent {
		t.Fatalf("DELETE /suppressions/%s: status %d; answer %s", supID, r.status, r.body)
	}
	if st := s.call(http.MethodGet, "/findings/"+key, nil, http.StatusOK).str("status"); st != "open" {
		t.Errorf("after the delete of the suppression, the hidden finding is %s, want open", st)
	}
	restored := s.call(http.MethodPost, "/suppressions/"+supID+"/restore", nil, http.StatusOK)
	if restored.str("id") != supID || int(restored.int("hidden_count")) != len(hidden) {
		t.Errorf("the restore of the suppression answered %s, want %d hidden findings", mustJSON(restored), len(hidden))
	}
	if st := s.call(http.MethodGet, "/findings/"+key, nil, http.StatusOK).str("status"); st != "dismissed" {
		t.Errorf("after the restore of the suppression, the finding is %s, want dismissed", st)
	}

	res := s.review(key, map[string]any{"action": "acknowledge"}, http.StatusCreated)
	if res.obj("finding").str("status") != "acknowledged" || res.obj("finding").has("suppression") {
		t.Errorf("acknowledge of a hidden finding: %s", mustJSON(res.obj("finding")))
	}
	undone := s.undo(key, res.obj("event").str("id"))
	if undone.str("status") != "dismissed" || !undone.has("suppression") || undone.obj("suppression").str("id") != supID {
		t.Errorf("undo of the acknowledgement of a hidden finding: status %s suppression %s, want dismissed with suppression %s", undone.str("status"), mustJSON(undone["suppression"]), supID)
	}

	reset := s.call(http.MethodPut, "/rules/anomaly.spike/params", map[string]any{"enabled": true, "params": map[string]any{}}, http.StatusOK)
	s.waitJob(reset.obj("job").str("id"))
	s.waitAnalysis()
	for _, r := range s.call(http.MethodGet, "/rules", nil, http.StatusOK).list("rules") {
		if r.str("id") != "anomaly.spike" {
			continue
		}
		for _, p := range r.list("params") {
			if p.str("value") != p.str("default") {
				t.Errorf("after the reset, spike %s is %s, want the default %s", p.str("name"), p.str("value"), p.str("default"))
			}
		}
	}
	if n := s.findings("open").obj("counts").int("open"); n != 10 {
		t.Errorf("after the reset of the spike limits, %d open findings, want 10 (the spike stays dismissed)", n)
	}
}

func checkRerun(t *testing.T, s *server) {
	before := s.allFindings()
	runBefore := s.latestRun().int("id")
	s.startJob(http.MethodPost, "/analysis-runs", nil)
	if id := s.latestRun().int("id"); id != runBefore+1 {
		t.Errorf("the new run has the ID %d, want %d", id, runBefore+1)
	}
	after := s.allFindings()
	if len(after) != len(before) {
		t.Errorf("a re-run changed the number of findings from %d to %d", len(before), len(after))
	}
	for key, f := range before {
		g, ok := after[key]
		if !ok {
			t.Errorf("a re-run lost the finding %s", key)
			continue
		}
		for _, field := range []string{"status", "detection_state", "first_seen_at", "title"} {
			if mustJSON(f[field]) != mustJSON(g[field]) {
				t.Errorf("a re-run changed %s of %s from %s to %s", field, key, mustJSON(f[field]), mustJSON(g[field]))
			}
		}
	}
}

func checkLookback(t *testing.T, s *server) {
	settings := s.call(http.MethodGet, "/settings", nil, http.StatusOK)
	if settings.int("lookback_window_days") != 90 {
		t.Errorf("the default lookback window is %d days, want 90", settings.int("lookback_window_days"))
	}
	runBefore := s.latestRun().int("id")
	settings["lookback_window_days"] = 60
	upd := s.call(http.MethodPut, "/settings", map[string]any(settings), http.StatusOK)
	if !upd.has("job") {
		t.Fatalf("a new lookback window started no analysis run: %s", mustJSON(upd))
	}
	s.waitJob(upd.obj("job").str("id"))
	run := s.latestRun()
	if run.int("id") <= runBefore {
		t.Errorf("no new analysis run after the lookback change")
	}
	if lb := run.obj("lookback"); lb.str("from") != "2026-08-10" || lb.str("to") != "2026-10-08" {
		t.Errorf("lookback after the change to 60 days: %s, want 2026-08-10 to 2026-10-08", mustJSON(lb))
	}
	same := s.call(http.MethodPut, "/settings", map[string]any(settings), http.StatusOK)
	if same.has("job") {
		t.Errorf("the same settings started an analysis run: %s", mustJSON(same))
	}
	settings["lookback_window_days"] = 90
	upd = s.call(http.MethodPut, "/settings", map[string]any(settings), http.StatusOK)
	s.waitJob(upd.obj("job").str("id"))
}

func checkFindingsCLI(t *testing.T, s *server) {
	ws := func(args ...string) []string { return append(args, "--workspace", s.dir) }
	out := cliOK(t, ws("findings", "--json")...)
	cliList := obj(decode(t, []byte(out)).(map[string]any))
	api := s.findings("open")
	if mustJSON(cliList["findings"]) != mustJSON(api["findings"]) || mustJSON(cliList["counts"]) != mustJSON(api["counts"]) {
		t.Errorf("ccd findings --json and GET /findings differ:\nCLI %s\nAPI %s", out, mustJSON(api))
	}
	if _, stderr, code := cli(t, ws("findings", "--fail-on", "impact>=100")...); code != 10 || !strings.Contains(stderr, "match --fail-on") {
		t.Errorf("ccd findings --fail-on impact>=100 exited with %d, want 10; stderr:\n%s", code, stderr)
	}
	if _, stderr, code := cli(t, ws("findings", "--fail-on", "confidence>=high and impact>=100000")...); code != 0 {
		t.Errorf("ccd findings --fail-on with no match exited with %d, want 0; stderr:\n%s", code, stderr)
	}
	if _, _, code := cli(t, ws("findings", "--fail-on", "colour>=red")...); code != 1 {
		t.Errorf("ccd findings with a bad --fail-on exited with %d, want 1", code)
	}

	key := findingKeyOf(t, api.list("findings"), "anomaly.new_cost")
	if out := cliOK(t, ws("review", key, "ack")...); !strings.Contains(out, "Acknowledged") {
		t.Errorf("ccd review ack printed:\n%s", out)
	}
	if st := s.call(http.MethodGet, "/findings/"+key, nil, http.StatusOK).str("status"); st != "acknowledged" {
		t.Errorf("after ccd review ack, the status is %s", st)
	}
	if out := cliOK(t, ws("review", key, "undo")...); !strings.Contains(out, "open") {
		t.Errorf("ccd review undo printed:\n%s", out)
	}
	if out := cliOK(t, ws("review", key, "dismiss", "other", "--note", "Planned migration")...); !strings.Contains(out, "Dismissed") {
		t.Errorf("ccd review dismiss printed:\n%s", out)
	}
	cliOK(t, ws("review", key, "undo")...)
	if _, _, code := cli(t, ws("review", key, "dismiss")...); code != 1 {
		t.Errorf("ccd review dismiss with no reason exited with %d, want 1", code)
	}
	if st := s.call(http.MethodGet, "/findings/"+key, nil, http.StatusOK).str("status"); st != "open" {
		t.Errorf("after ccd review undo, the status is %s", st)
	}

	runBefore := s.latestRun().int("id")
	if out := cliOK(t, ws("rules", "set", "anomaly.new_cost", "enabled", "false")...); !strings.Contains(out, "Changed") {
		t.Errorf("ccd rules set printed:\n%s", out)
	}
	if s.latestRun().int("id") <= runBefore {
		t.Errorf("ccd rules set started no analysis run")
	}
	if st := s.call(http.MethodGet, "/findings/"+key, nil, http.StatusOK).str("detection_state"); st != "active" {
		t.Errorf("after the new cost rule is off, its finding is %s, want active: a rule that is off checks nothing", st)
	}
	if out := cliOK(t, ws("analyze")...); !strings.Contains(out, "Did not run: New costs. Off in Settings.") {
		t.Errorf("ccd analyze does not show the rule that is off:\n%s", out)
	}
	cliOK(t, ws("rules", "set", "anomaly.new_cost", "enabled", "true")...)
	if st := s.call(http.MethodGet, "/findings/"+key, nil, http.StatusOK).str("detection_state"); st != "active" {
		t.Errorf("after the new cost rule is on again, its finding is %s, want active", st)
	}
	cliOK(t, ws("rules", "set", "anomaly.spike", "min_z", "4")...)
	for _, r := range s.call(http.MethodGet, "/rules", nil, http.StatusOK).list("rules") {
		if r.str("id") == "anomaly.spike" && r.list("params")[0].str("value") != "4" {
			t.Errorf("after ccd rules set anomaly.spike min_z 4: %s", mustJSON(r.list("params")[0]))
		}
	}
	cliOK(t, ws("rules", "set", "anomaly.spike", "min_z", "default")...)
	if _, _, code := cli(t, ws("rules", "set", "anomaly.spike", "min_z", "-5")...); code == 0 {
		t.Errorf("ccd rules set with a value out of range exited with 0")
	}
	out = cliOK(t, ws("rules")...)
	if !strings.Contains(out, "anomaly.off_schedule") || !strings.Contains(out, "missing_data") {
		t.Errorf("ccd rules does not show the missing data of off_schedule:\n%s", out)
	}
	out = cliOK(t, ws("analyze")...)
	if !strings.Contains(out, "Analysis run") || !strings.Contains(out, "Did not run:") {
		t.Errorf("ccd analyze printed:\n%s", out)
	}
}

func checkDeleteEndsFindings(t *testing.T, s *server) {
	before := s.allFindings()
	for _, imp := range committedImports(t, s) {
		s.startJob(http.MethodDelete, "/imports/"+imp.str("id"), nil)
	}
	s.waitAnalysis()
	if run := s.latestRun(); run.has("reference_date") {
		t.Errorf("the run after the deletion of all data has a reference date: %s", mustJSON(run))
	}
	after := s.allFindings()
	openBefore := 0
	for key, f := range before {
		if f.str("status") == "open" {
			openBefore++
		}
		g, ok := after[key]
		if !ok {
			t.Errorf("the deletion lost the finding %s", key)
			continue
		}
		if g.str("detection_state") != "no_longer_detected" || !g.has("no_longer_detected_at") {
			t.Errorf("after the deletion, %s is %s, want no_longer_detected with a date", key, g.str("detection_state"))
		}
		if g.str("status") != f.str("status") {
			t.Errorf("the deletion changed the review status of %s from %s to %s", key, f.str("status"), g.str("status"))
		}
	}
	counts := s.findings("open").obj("counts")
	if counts.int("open") != 0 || int(counts.int("ended")) != openBefore {
		t.Errorf("after the deletion: counts %s, want open 0 and ended %d", mustJSON(counts), openBefore)
	}
}

// TestRuleNotes imports a SKU with two units. The usage and unit rate rules
// do not include it and say so in a note.
func TestRuleNotes(t *testing.T) {
	s := startServer(t)
	path := filepath.Join(t.TempDir(), "two-units.csv")
	var b strings.Builder
	b.WriteString("ChargePeriodStart,ChargePeriodEnd,BilledCost,EffectiveCost,ListCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,SubAccountId,ResourceId,ResourceName,RegionId,SkuId,SkuPriceId,PricingCategory,ConsumedQuantity,ConsumedUnit,ChargeCategory,ChargeFrequency,BillingPeriodStart,Tags,x_LineItemId\n")
	start := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	for i := range 60 {
		day := start.AddDate(0, 0, i)
		for j, unit := range []string{"Hours", "GB"} {
			fmt.Fprintf(&b, "%s,%s,10.0000,10.0000,10.0000,USD,Compute,Sample Cloud,notes-acct,notes-sub,i-1,i-1,us-east-1,multi-sku,multi-sku-%d,standard,24.000,%s,usage,usage_based,%s,,li-%d-%d\n",
				day.Format("2006-01-02T15:04:05Z"), day.AddDate(0, 0, 1).Format("2006-01-02T15:04:05Z"), j, unit,
				time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC).Format(dateLayout), i, j)
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := []string{"--workspace", s.dir}
	cliOK(t, append([]string{"import", path, "--mapping", "sample"}, ws...)...)
	s.waitAnalysis()
	for _, r := range s.call(http.MethodGet, "/rules", nil, http.StatusOK).list("rules") {
		if r.str("id") != "anomaly.usage_change" && r.str("id") != "anomaly.unit_rate_change" {
			continue
		}
		last := r.obj("last_run")
		if last.str("status") != "evaluated" || !strings.Contains(mustJSON(last["notes"]), "multi-sku") {
			t.Errorf("rule %s: last run %s, want evaluated with a note about multi-sku", r.str("id"), mustJSON(last))
		}
	}
	out := cliOK(t, append([]string{"analyze"}, ws...)...)
	if strings.Count(out, "more than one unit") != 2 || !strings.Contains(out, "multi-sku") {
		t.Errorf("ccd analyze does not print the two notes about multi-sku:\n%s", out)
	}
	if out := cliOK(t, append([]string{"rules"}, ws...)...); !strings.Contains(out, "multi-sku") {
		t.Errorf("ccd rules does not print the notes:\n%s", out)
	}
}
