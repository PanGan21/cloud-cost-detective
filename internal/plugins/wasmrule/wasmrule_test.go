package wasmrule_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/wasmrule"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

const (
	examplePkg   = "github.com/PanGan21/cloud-cost-detective/examples/plugins/weekend_cost"
	escapePkg    = "github.com/PanGan21/cloud-cost-detective/internal/plugins/wasmrule/testdata/escape"
	badImportPkg = "github.com/PanGan21/cloud-cost-detective/internal/plugins/wasmrule/testdata/badimport"
)

var built sync.Map

// build compiles a Go package to a WASM module in a test folder (section 10.4, item 15).
func build(t *testing.T, pkg string) []byte {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("The Go toolchain is not installed, so the test cannot build the WASM module. Install Go to run this test.")
	}
	if b, ok := built.Load(pkg); ok {
		return b.([]byte)
	}
	out := filepath.Join(t.TempDir(), "rule.wasm")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", out, pkg)
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, msg)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	built.Store(pkg, b)
	return b
}

// install writes the plugin into a test plugin folder, scans it, and returns it with the state on.
func install(t *testing.T, name string, manifest, module []byte) plugins.Status {
	t.Helper()
	config := t.TempDir()
	dir := filepath.Join(config, storage.PluginFolder, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, b := range map[string][]byte{plugins.ManifestFile: manifest, "rule.wasm": module} {
		if err := os.WriteFile(filepath.Join(dir, file), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	folder, err := plugins.New(config, map[plugins.Type]plugins.Check{plugins.TypeWASMRule: wasmrule.Check}).Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(folder.Plugins) != 1 {
		t.Fatalf("scan found %d plugins, want 1", len(folder.Plugins))
	}
	p := folder.Plugins[0]
	if !p.Valid() {
		t.Fatalf("plugin %s is not valid: %+v", name, p.Problems)
	}
	return plugins.Status{Plugin: p, State: plugins.StateOn}
}

func newHost(t *testing.T) *wasmrule.Host {
	t.Helper()
	h, err := wasmrule.NewHost(context.Background(), api.CheckQuery)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return h
}

func newRule(t *testing.T, h *wasmrule.Host, s plugins.Status) *wasmrule.Rule {
	t.Helper()
	r, err := h.Rule(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// workspace imports the golden data set into a new workspace. It returns the analytics engine and the folder.
func workspace(t *testing.T) (*analytics.Engine, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storage.OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	data, err := os.ReadFile("../testdata/weekend_cost.csv")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := store.GetProfile(ctx, mappings.IDGeneric)
	if err != nil {
		t.Fatal(err)
	}
	in := ingest.New(store)
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "billing.csv", map[string][]byte{"billing.csv": data})
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	for _, c := range got.Import.Columns {
		columns = append(columns, c.Name)
	}
	mapping, ok := ingest.FitProfile(profile.Mapping, columns)
	if !ok {
		t.Fatal("the generic profile does not fit the golden data")
	}
	none := func(int, string) {}
	if _, err := in.SetMapping(ctx, got.Import.ID, mapping, mappings.IDGeneric, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, none); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, got.Import.ID, "", none); err != nil {
		t.Fatal(err)
	}
	return analytics.New(store.DB()), dir
}

func ruleContext(t *testing.T, e *analytics.Engine, params detection.Params) detection.RuleContext {
	t.Helper()
	dates, err := e.AccountDates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return detection.RuleContext{
		Accounts: detection.Accounts(dates), LookbackDays: domain.DefaultLookbackDays, Params: params, Analytics: e,
		Available: []domain.DataNeed{domain.NeedCostDaily},
	}
}

func TestExampleFindsTheFlatAccount(t *testing.T) {
	module := build(t, examplePkg)
	manifest, err := os.ReadFile("../../../examples/plugins/weekend_cost/plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	h := newHost(t)
	r := newRule(t, h, install(t, "weekend_cost", manifest, module))
	if r.ID() != "custom.weekend_cost" || !strings.HasPrefix(r.Version(), "0.2.0+") || len(r.Version()) != len("0.2.0+")+12 {
		t.Fatalf("ID %s and version %s, want custom.weekend_cost and 0.2.0+<12 hex characters>", r.ID(), r.Version())
	}
	e, _ := workspace(t)
	rc := ruleContext(t, e, detection.Values(r, detection.Setting{}))
	first := evaluate(t, r, rc)
	if first.Status != domain.RuleEvaluated || len(first.Findings) != 1 {
		t.Fatalf("got status %s with %d findings (%s), want 1 finding", first.Status, len(first.Findings), first.Reason)
	}
	f := first.Findings[0]
	if f.Title != "Weekend cost of acct-flat is 100.0 % of the weekday cost" {
		t.Errorf("title %q", f.Title)
	}
	// The possible saving: the weekend cost above 80 % of the weekday cost, (10.00 - 8.00) × 30.44 × 2 / 7.
	if f.Impact.Amount.String() != "17.39" || f.Impact.Currency != "USD" || f.ImpactLabel != domain.ImpactEachMonth {
		t.Errorf("impact %s %s %s, want 17.39 USD each_month", f.Impact.Amount, f.Impact.Currency, f.ImpactLabel)
	}
	if !strings.HasPrefix(f.Observation.Summary, "In the 4 weeks to ") || !regexp.MustCompile(`to [A-Z][a-z]{2} \d{1,2}, \d{4},`).MatchString(f.Observation.Summary) {
		t.Errorf("summary %q has no date in the form of the UI", f.Observation.Summary)
	}
	if a, ok := detection.AccountOf(f.Scope); !ok || a.ID != "acct-flat" {
		t.Errorf("scope %+v, want the account acct-flat", f.Scope)
	}
	// A second run with the same data gives the same result.
	if second := evaluate(t, r, rc); !reflect.DeepEqual(first, second) {
		t.Errorf("the second run differs:\n%+v\n%+v", first, second)
	}
}

func TestRunnerRunsThePluginRule(t *testing.T) {
	module := build(t, examplePkg)
	manifest, err := os.ReadFile("../../../examples/plugins/weekend_cost/plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	h := newHost(t)
	on := install(t, "weekend_cost", manifest, module)
	off := on
	off.State = plugins.StateChanged
	e, _ := workspace(t)
	for _, s := range []plugins.Status{on, off} {
		r := newRule(t, h, s)
		settings := map[string]detection.Setting{r.ID(): {Enabled: true}}
		out, err := detection.Run(context.Background(), []detection.Rule{r}, settings, ruleContext(t, e, nil), func(int, int, string) {})
		if err != nil {
			t.Fatal(err)
		}
		want := domain.RuleEvaluated
		if s.State != plugins.StateOn {
			want = domain.RuleTurnedOff
		}
		if got := out[0].Result.Status; got != want {
			t.Errorf("state %s: status %s, want %s", s.State, got, want)
		}
	}
}

func evaluate(t *testing.T, r *wasmrule.Rule, rc detection.RuleContext) detection.Result {
	t.Helper()
	res, err := r.Evaluate(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

const escapeManifest = `format: ccd-plugin/1
name: escape
type: wasm_rule
version: 1.0.0
description: Tries to leave the sandbox.
module: rule.wasm
rule:
  name: Escape
  description: Tries to leave the sandbox.
  kind: continuous
  requires: [cost_daily]
  params:
    - name: mode
      label: Mode
      explanation: The action to try.
      unit: number
      default: 0
`

// escapeRule returns the test rule, the context of a run in the mode, and the workspace folder.
func escapeRule(t *testing.T) (*wasmrule.Rule, func(mode string) detection.RuleContext, string) {
	t.Helper()
	r := newRule(t, newHost(t), install(t, "escape", []byte(escapeManifest), build(t, escapePkg)))
	e, dir := workspace(t)
	return r, func(mode string) detection.RuleContext {
		return ruleContext(t, e, detection.Params{"mode": domain.MustDecimal(mode)})
	}, dir
}

func TestEscapeFiles(t *testing.T) {
	r, rc, dir := escapeRule(t)
	secret := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := rc("1")
	// The module reads each path of the list of available data.
	c.Available = []domain.DataNeed{domain.DataNeed(secret), domain.DataNeed(filepath.Join(dir, "ccd.duckdb"))}
	res := evaluate(t, r, c)
	if res.Status != domain.RuleEvaluated || len(res.Notes) != 5 {
		t.Fatalf("got %s %q, want 5 notes", res.Status, res.Notes)
	}
	for _, n := range res.Notes {
		if strings.HasSuffix(n, "<nil>") {
			t.Errorf("the module could read a file: %s", n)
		}
	}
}

func TestEscapeEnvironment(t *testing.T) {
	r, rc, _ := escapeRule(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CCD_SECRET_AI_API_KEY", "sk-test-key")
	res := evaluate(t, r, rc("2"))
	want := []string{"HOME=", "CCD_SECRET_AI_API_KEY=", "environment=0"}
	if !reflect.DeepEqual(res.Notes, want) {
		t.Errorf("notes %q, want %q", res.Notes, want)
	}
}

func TestEscapeClock(t *testing.T) {
	r, rc, _ := escapeRule(t)
	first := evaluate(t, r, rc("3"))
	second := evaluate(t, r, rc("3"))
	if len(first.Notes) != 2 || !reflect.DeepEqual(first.Notes, second.Notes) {
		t.Errorf("the clock or the random source changed between two runs: %q and %q", first.Notes, second.Notes)
	}
}

func TestEscapeLimits(t *testing.T) {
	r, rc, _ := escapeRule(t)
	for _, tc := range []struct{ name, mode, reason string }{
		{"endless loop", "4", "The rule took more than 10 seconds."},
		{"memory", "5", "The rule stopped with an error."},
		{"too many analytics calls", "11", "The rule made more than 1,000 analytics calls."},
		{"no currency", "6", "The rule gave a result that is not valid: finding 1 has no currency."},
		{"1,001 findings", "7", "The rule gave a result that is not valid: the result has more than 1,000 findings."},
		{"unknown query function", "8", "The rule gave a result that is not valid: finding 1 has evidence with a query that is not valid."},
		{"error", "10", "The rule stopped with an error: the rule found no data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := evaluate(t, r, rc(tc.mode))
			if res.Status != domain.RuleFailed || res.Reason != tc.reason {
				t.Errorf("got %s %q, want failed %q", res.Status, res.Reason, tc.reason)
			}
			// The host stays healthy: the next evaluation works.
			if res := evaluate(t, r, rc("12")); res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
				t.Errorf("after the failure: got %s %q with %d findings, want 1 finding", res.Status, res.Reason, len(res.Findings))
			}
		})
	}
}

// A failed evaluation writes the standard error of the module to the server log with the level warn.
func TestFailureLogsTheStandardError(t *testing.T) {
	r, rc, _ := escapeRule(t)
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(old) })
	if res := evaluate(t, r, rc("13")); res.Status != domain.RuleFailed {
		t.Fatalf("got %s, want failed", res.Status)
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "the rule wrote this line") {
		t.Errorf("log %q has no standard error of the module", log.String())
	}
}

func TestAnalyticsCalls(t *testing.T) {
	r, rc, _ := escapeRule(t)
	res := evaluate(t, r, rc("9"))
	want := []string{
		"no_such_function: The function is not an analytics function. Use one of breakdown, compare, contributors, coverage, inventory_records, metric_daily, metric_samples, metric_summary, records, summary, trend, unit_cost.",
		"summary: period.to must not be before period.from.",
		"summary: measure must be effective, billed, or list.",
		"summary: <nil>",
		"coverage: <nil>",
	}
	if !reflect.DeepEqual(res.Notes, want) {
		t.Errorf("notes\n%q\nwant\n%q", res.Notes, want)
	}
}

func TestModuleImports(t *testing.T) {
	problems := wasmrule.CheckModule(context.Background(), "rule.wasm", build(t, badImportPkg))
	want := "rule.wasm imports env.http_get. A WASM rule can import only the functions of ccd-rule/1 and WASI."
	if len(problems) != 1 || problems[0].Text != want {
		t.Errorf("problems %+v, want %q", problems, want)
	}
	if problems := wasmrule.CheckModule(context.Background(), "rule.wasm", []byte("not wasm")); len(problems) != 1 {
		t.Errorf("a file that is not WebAssembly gives %+v", problems)
	}
}
