package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// pluginServer is a test server with a plugin folder.
type pluginServer struct {
	testServer
	folder string
	// started counts the program starts. startErr is the error of the next start.
	started  int
	startErr error
}

// newPluginServer makes a test server whose plugin rules are pluginTestRule values.
func newPluginServer(t *testing.T, localPaths bool) *pluginServer {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	queue := jobs.New(store, log)
	t.Cleanup(func() {
		queue.Close()
		_ = store.Close()
	})
	config := t.TempDir()
	host := plugins.New(config, nil)
	engine := analytics.New(store.DB())
	f := findings.New(store, engine, rules.All(), "test")
	f.SetPluginRules(func(ctx context.Context) ([]detection.Rule, func() error, error) {
		list, err := host.Rules(ctx, store)
		if err != nil {
			return nil, nil, err
		}
		out := []detection.Rule{}
		for _, st := range list {
			out = append(out, pluginTestRule{st})
		}
		return out, func() error { return nil }, nil
	})
	assistant := ai.New(store, engine, f, queue)
	in := ingest.New(store)
	conns, err := connectors.New(connectors.Options{
		Store: store, Ingest: in, Jobs: queue, Secrets: secrets.New(store.Dir()), Analyze: func(context.Context, *jobs.Run) error { return nil },
		Policies: fstest.MapFS{}, Local: localPaths, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &pluginServer{folder: host.Dir()}
	deps := Deps{
		Store: store, Ingest: in, Analytics: engine, Jobs: queue, Findings: f, Connections: conns,
		Reports: reports.New(store, engine, f, assistant), AI: assistant, Workspace: "test", Version: "test", LocalPathImports: localPaths,
		Plugins: host,
		StartProgram: func(context.Context, plugins.Status) error {
			s.started++
			return s.startErr
		},
	}
	s.testServer = testServer{h: NewHandler(fstest.MapFS{}, deps, Access{Token: testToken, Hosts: LocalHosts("8740", nil)}), store: store, jobs: queue}
	return s
}

// pluginTestRule is a rule plugin that finds nothing.
type pluginTestRule struct{ st plugins.Status }

func (r pluginTestRule) ID() string                  { return r.st.ID() }
func (r pluginTestRule) Version() string             { return r.st.Manifest.Version }
func (r pluginTestRule) Kind() domain.RuleKind       { return domain.RuleContinuous }
func (r pluginTestRule) Name() string                { return "Test rule" }
func (r pluginTestRule) Description() string         { return "A rule for tests." }
func (r pluginTestRule) Requires() []domain.DataNeed { return []domain.DataNeed{domain.NeedCostDaily} }
func (r pluginTestRule) DefaultParams() []detection.Param {
	return []detection.Param{{Name: "min_cost", Label: "Minimum cost", Explanation: "Smaller costs are noise.", Unit: domain.ParamCurrencyUnits, Default: domain.MustDecimal("10")}}
}
func (r pluginTestRule) Evaluate(context.Context, detection.RuleContext) (detection.Result, error) {
	return detection.Result{Status: domain.RuleEvaluated}, nil
}
func (r pluginTestRule) PluginOff() (string, bool) {
	if r.st.State == plugins.StateOn {
		return "", false
	}
	return plugins.RuleReason(r.st), true
}

const ruleManifest = "format: ccd-plugin/1\nname: big_cost\ntype: yaml_rule\nversion: 1.0.0\ndescription: Finds big costs.\nrule:\n  query: SELECT 1\n"

// writePlugin writes a plugin folder with the files.
func (s *pluginServer) writePlugin(t *testing.T, name string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(s.folder, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for file, text := range files {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func (s *pluginServer) plugin(t *testing.T, name string) PluginDetail {
	t.Helper()
	var p PluginDetail
	s.json(t, http.MethodGet, "/api/v1/plugins/"+name, nil, http.StatusOK, &p)
	return p
}

func (s *pluginServer) change(t *testing.T, name string, body PluginChange) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return s.do(t, http.MethodPut, "/api/v1/plugins/"+name, "application/json", bytes.NewReader(data))
}

func TestPluginListShowsEachStateAndTheFolderProblems(t *testing.T) {
	s := newPluginServer(t, true)
	var empty PluginList
	s.json(t, http.MethodGet, "/api/v1/plugins", nil, http.StatusOK, &empty)
	if empty.Folder != s.folder || len(empty.Plugins) != 0 || len(empty.Problems) != 0 {
		t.Fatalf("got %+v", empty)
	}
	s.writePlugin(t, "big_cost", map[string]string{"plugin.yaml": ruleManifest})
	s.writePlugin(t, "broken", map[string]string{"plugin.yaml": "format: ccd-plugin/1\nname: other\n"})
	if err := os.WriteFile(filepath.Join(s.folder, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var list PluginList
	s.json(t, http.MethodGet, "/api/v1/plugins", nil, http.StatusOK, &list)
	if len(list.Plugins) != 2 || list.Plugins[0].Name != "big_cost" || list.Plugins[1].Name != "broken" {
		t.Fatalf("got %+v", list.Plugins)
	}
	rule, broken := list.Plugins[0], list.Plugins[1]
	if rule.State != PluginOff || rule.Type != PluginYAMLRule || rule.RuleID != "custom.big_cost" || len(rule.SHA256) != 64 ||
		rule.TrustText != plugins.TrustTextRule || rule.Reason != "" || len(rule.Problems) != 0 {
		t.Fatalf("got %+v", rule)
	}
	if broken.State != PluginInvalid || broken.SHA256 != "" || len(broken.Problems) == 0 || broken.Reason != broken.Problems[0].Text || broken.TrustText != "" {
		t.Fatalf("got %+v", broken)
	}
	if len(list.Problems) != 1 || list.Problems[0].Path != "notes.txt" || list.Problems[0].Fix == "" {
		t.Fatalf("got %+v", list.Problems)
	}
	d := s.plugin(t, "big_cost")
	if d.Query != "SELECT 1" || len(d.Params) != 1 || d.Params[0].Name != "min_cost" {
		t.Fatalf("got %+v", d)
	}
}

func TestPluginEnableNeedsTheCurrentHash(t *testing.T) {
	s := newPluginServer(t, true)
	s.writePlugin(t, "big_cost", map[string]string{"plugin.yaml": ruleManifest})
	hash := s.plugin(t, "big_cost").SHA256

	p := decodeProblem(t, s.change(t, "big_cost", PluginChange{Enabled: true}), http.StatusUnprocessableEntity)
	if p.Type != ProblemRequestInvalid || len(p.Errors) != 1 || p.Errors[0].Message != "Add the field sha256." {
		t.Fatalf("got %+v", p)
	}
	wrong := strings.Repeat("0", 64)
	p = decodeProblem(t, s.change(t, "big_cost", PluginChange{Enabled: true, SHA256: wrong}), http.StatusConflict)
	if p.Type != "plugin-changed" || p.Detail != "The plugin files changed after you opened this dialog." ||
		p.Fix != "Read the new details, then enable the plugin again." || strings.Contains(p.Detail+p.Fix, wrong) {
		t.Fatalf("got %+v", p)
	}
	if s.plugin(t, "big_cost").State != PluginOff {
		t.Fatal("a wrong hash enabled the plugin")
	}

	var res PluginUpdate
	s.json(t, http.MethodPut, "/api/v1/plugins/big_cost", PluginChange{Enabled: true, SHA256: hash}, http.StatusOK, &res)
	if res.Plugin.State != PluginOn || res.Plugin.EnabledAt == nil || res.Job != nil {
		t.Fatalf("got %+v", res)
	}
	var list RuleList
	s.json(t, http.MethodGet, "/api/v1/rules", nil, http.StatusOK, &list)
	if r := findRule(t, list, "custom.big_cost"); r.Plugin != "big_cost" || r.PluginState != PluginOn {
		t.Fatalf("got %+v", r)
	}

	// A change of one byte disables the plugin, and the rule says why.
	s.writePlugin(t, "big_cost", map[string]string{"plugin.yaml": ruleManifest + "\n"})
	changed := s.plugin(t, "big_cost")
	if changed.State != PluginChanged || changed.Reason != plugins.ReasonChanged || changed.SHA256 == hash {
		t.Fatalf("got %+v", changed)
	}
	s.json(t, http.MethodGet, "/api/v1/rules", nil, http.StatusOK, &list)
	if r := findRule(t, list, "custom.big_cost"); r.PluginState != PluginChanged {
		t.Fatalf("got %+v", r)
	}
	// The limits of a plugin rule change in each state.
	s.json(t, http.MethodPut, "/api/v1/rules/custom.big_cost/params", RuleSettingsRequest{Enabled: true, Params: map[string]domain.Decimal{"min_cost": domain.MustDecimal("20")}}, http.StatusOK, nil)

	s.json(t, http.MethodPut, "/api/v1/plugins/big_cost", PluginChange{Enabled: false}, http.StatusOK, &res)
	if res.Plugin.State != PluginOff || res.Plugin.Reason != "" {
		t.Fatalf("got %+v", res.Plugin)
	}
}

func TestPluginChangeStartsAnAnalysisRunWithData(t *testing.T) {
	s := newPluginServer(t, true)
	analyzeSample(t, s.testServer)
	s.writePlugin(t, "big_cost", map[string]string{"plugin.yaml": ruleManifest})
	var res PluginUpdate
	s.json(t, http.MethodPut, "/api/v1/plugins/big_cost", PluginChange{Enabled: true, SHA256: s.plugin(t, "big_cost").SHA256}, http.StatusOK, &res)
	if res.Job == nil || res.Job.Kind != domain.JobAnalysisRun {
		t.Fatalf("got %+v", res)
	}
	waitAnalysisJobs(t, s.testServer)
	var runs AnalysisRunList
	s.json(t, http.MethodGet, "/api/v1/analysis-runs?limit=1", nil, http.StatusOK, &runs)
	if r := findRuleRun(t, runs.Runs[0], "custom.big_cost"); r.Status != domain.RuleEvaluated {
		t.Fatalf("got %+v", r)
	}
	// An enable of a plugin that is on changes no result, so it starts no run.
	res = PluginUpdate{}
	s.json(t, http.MethodPut, "/api/v1/plugins/big_cost", PluginChange{Enabled: true, SHA256: s.plugin(t, "big_cost").SHA256}, http.StatusOK, &res)
	if res.Job != nil || res.Plugin.State != PluginOn {
		t.Fatalf("got %+v", res)
	}

	s.json(t, http.MethodPut, "/api/v1/plugins/big_cost", PluginChange{Enabled: false}, http.StatusOK, &res)
	if res.Job == nil {
		t.Fatal("the disable started no analysis run")
	}
	waitAnalysisJobs(t, s.testServer)
	s.json(t, http.MethodGet, "/api/v1/analysis-runs?limit=1", nil, http.StatusOK, &runs)
	if r := findRuleRun(t, runs.Runs[0], "custom.big_cost"); r.Status != domain.RuleTurnedOff || r.Reason != plugins.RuleReasonOff {
		t.Fatalf("got %+v", r)
	}

	var removed PluginRemoval
	s.json(t, http.MethodDelete, "/api/v1/plugins/big_cost", nil, http.StatusOK, &removed)
	if removed.Job == nil || removed.DeletedConnections != 0 {
		t.Fatalf("got %+v", removed)
	}
	waitAnalysisJobs(t, s.testServer)
	if _, err := os.Stat(filepath.Join(s.folder, "big_cost")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folder stays: %v", err)
	}
}

func TestPluginErrors(t *testing.T) {
	s := newPluginServer(t, true)
	s.writePlugin(t, "broken", map[string]string{"plugin.yaml": "format: ccd-plugin/1\nname: other\n"})
	s.writePlugin(t, "acme_billing", map[string]string{"plugin.yaml": "format: ccd-plugin/1\nname: acme_billing\ntype: mapping\nversion: 1.0.0\n" +
		"description: Reads the Acme bill.\nprofile:\n  name: Acme billing\n  source_time_zone: UTC\n  fields:\n" +
		"    - field: ChargePeriodStart\n      columns: [d]\n    - field: BilledCost\n      columns: [c]\n" +
		"    - field: BillingCurrency\n      constant: USD\n    - field: ServiceName\n      columns: [s]\n"})

	p := decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/plugins/nosuch", "", nil), http.StatusNotFound)
	if p.Type != "plugin-not-found" || strings.Contains(p.Detail+p.Fix, "nosuch") {
		t.Fatalf("got %+v", p)
	}
	p = decodeProblem(t, s.change(t, "nosuch", PluginChange{Enabled: false}), http.StatusNotFound)
	if p.Type != "plugin-not-found" {
		t.Fatalf("got %+v", p)
	}
	// A name that does not match the pattern is not repeated.
	p = decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/plugins/Bad-Name", "", nil), http.StatusUnprocessableEntity)
	if strings.Contains(p.Detail, "Bad-Name") || p.Detail != "name must have 1 to 48 characters: a lowercase letter, then lowercase letters, digits, or _." {
		t.Fatalf("got %+v", p)
	}
	p = decodeProblem(t, s.change(t, "broken", PluginChange{Enabled: true}), http.StatusUnprocessableEntity)
	if p.Type != "plugin-invalid" {
		t.Fatalf("got %+v", p)
	}
	mapping := s.plugin(t, "acme_billing")
	if mapping.State != PluginOn || mapping.ProfileID != "custom.acme_billing" || mapping.ProfileName != "Acme billing" || mapping.TrustText != "" {
		t.Fatalf("got %+v", mapping)
	}
	p = decodeProblem(t, s.change(t, "acme_billing", PluginChange{Enabled: true, SHA256: mapping.SHA256}), http.StatusUnprocessableEntity)
	if p.Type != "plugin-no-enable" || p.Detail != "A mapping profile is always on." {
		t.Fatalf("got %+v", p)
	}

	// The profile of a mapping plugin shows in the mappings and cannot change.
	var profiles MappingProfileList
	s.json(t, http.MethodGet, "/api/v1/mappings", nil, http.StatusOK, &profiles)
	var found bool
	for _, pr := range profiles.Profiles {
		if pr.ID == "custom.acme_billing" {
			found = pr.Plugin == "acme_billing"
		}
	}
	if !found {
		t.Fatalf("got %+v", profiles)
	}
	p = decodeProblem(t, s.do(t, http.MethodDelete, "/api/v1/mappings/custom.acme_billing", "", nil), http.StatusConflict)
	if p.Type != "profile-from-plugin" || p.Fix != "Change the plugin file, then install it again." {
		t.Fatalf("got %+v", p)
	}
}

const programManifest = "format: ccd-plugin/1\nname: cmdb\ntype: connector_program\nversion: 1.2.0\ndescription: Reads the CMDB.\n" +
	"executable: ccd-cmdb\npermissions: [The server list of the CMDB API]\nproduces: [inventory]\n"

func TestProgramEnableStartsTheProgram(t *testing.T) {
	s := newPluginServer(t, true)
	s.writePlugin(t, "cmdb", map[string]string{"plugin.yaml": programManifest, "ccd-cmdb": "#!/bin/sh\n"})
	prog := s.plugin(t, "cmdb")
	if prog.ConnectorID != "custom.cmdb" || len(prog.Permissions) != 1 || len(prog.Produces) != 1 || prog.TrustText != plugins.TrustTextProgram {
		t.Fatalf("got %+v", prog)
	}

	s.startErr = &domain.Error{Kind: domain.KindInvalid, Type: "plugin-start-failed", Detail: "The program cmdb did not start in 10 seconds.", Fix: "Ask the author."}
	p := decodeProblem(t, s.change(t, "cmdb", PluginChange{Enabled: true, SHA256: prog.SHA256}), http.StatusUnprocessableEntity)
	if p.Type != ProblemPluginStartFailed || p.Detail != "The program cmdb did not start in 10 seconds." || s.started != 1 {
		t.Fatalf("got %+v", p)
	}
	if s.plugin(t, "cmdb").State != PluginOff {
		t.Fatal("a program whose Info failed stays on")
	}

	s.startErr = nil
	var res PluginUpdate
	s.json(t, http.MethodPut, "/api/v1/plugins/cmdb", PluginChange{Enabled: true, SHA256: prog.SHA256}, http.StatusOK, &res)
	if res.Plugin.State != PluginOn || res.Job != nil || s.started != 2 {
		t.Fatalf("got %+v", res)
	}
}

func TestProgramEnableNeedsALocalServer(t *testing.T) {
	s := newPluginServer(t, false)
	s.writePlugin(t, "cmdb", map[string]string{"plugin.yaml": programManifest, "ccd-cmdb": "#!/bin/sh\n"})
	p := decodeProblem(t, s.change(t, "cmdb", PluginChange{Enabled: true, SHA256: s.plugin(t, "cmdb").SHA256}), http.StatusForbidden)
	if p.Type != connectors.ProblemLocalFilesOff || s.started != 0 || s.plugin(t, "cmdb").State != PluginOff {
		t.Fatalf("got %+v", p)
	}
}

func findRule(t *testing.T, list RuleList, id string) Rule {
	t.Helper()
	for _, r := range list.Rules {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no rule %s", id)
	return Rule{}
}

func findRuleRun(t *testing.T, run AnalysisRun, id string) RuleRun {
	t.Helper()
	for _, r := range run.Rules {
		if r.RuleID == id {
			return r
		}
	}
	t.Fatalf("no rule %s in run %d", id, run.ID)
	return RuleRun{}
}
