package yamlrule_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/yamlrule"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

func example(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../examples/plugins/nat_gateway_cost/plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var queryBlock = regexp.MustCompile(`(?s)  query: \|\n.*?\n  finding:`)

// withQuery returns the example manifest with another query.
func withQuery(t *testing.T, query string) string {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(query), "\n")
	for i, l := range lines {
		lines[i] = "    " + l
	}
	m := example(t)
	out := queryBlock.ReplaceAllLiteralString(m, "  query: |\n"+strings.Join(lines, "\n")+"\n  finding:")
	if out == m && !strings.Contains(m, query) {
		t.Fatal("the example has no query block")
	}
	return out
}

// scan installs the manifest by hand in a new plugin folder and scans it with the check of YAML rules.
func scan(t *testing.T, manifest string) plugins.Plugin {
	t.Helper()
	config := t.TempDir()
	dir := filepath.Join(config, storage.PluginFolder, "nat_gateway_cost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, plugins.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	folder, err := plugins.New(config, map[plugins.Type]plugins.Check{plugins.TypeYAMLRule: yamlrule.Check}).Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(folder.Plugins) != 1 {
		t.Fatalf("scan found %d plugins, want 1", len(folder.Plugins))
	}
	return folder.Plugins[0]
}

func valid(t *testing.T, manifest string, state plugins.State) plugins.Status {
	t.Helper()
	p := scan(t, manifest)
	if !p.Valid() {
		t.Fatalf("the plugin is not valid: %+v", p.Problems)
	}
	return plugins.Status{Plugin: p, State: state}
}

// problem returns the first problem of the manifest. It fails when the manifest is valid.
func problem(t *testing.T, manifest string) plugins.Problem {
	t.Helper()
	p := scan(t, manifest)
	if p.Valid() {
		t.Fatal("the plugin is valid, want a problem")
	}
	return p.Problems[0]
}

type workspace struct {
	store  *storage.Store
	engine *analytics.Engine
	dir    string
}

// newWorkspace imports the golden data set into a new workspace.
func newWorkspace(t *testing.T) workspace {
	t.Helper()
	return newWorkspaceWith(t, "")
}

// newWorkspaceWith imports the golden data set and the extra CSV rows into a new workspace.
func newWorkspaceWith(t *testing.T, extra string) workspace {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storage.OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	data, err := os.ReadFile("../testdata/nat_gateway_cost.csv")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, extra...)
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
	return workspace{store: store, engine: analytics.New(store.DB()), dir: dir}
}

func (w workspace) context(t *testing.T) detection.RuleContext {
	t.Helper()
	dates, err := w.engine.AccountDates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return detection.RuleContext{
		Accounts: detection.Accounts(dates), LookbackDays: domain.DefaultLookbackDays, Analytics: w.engine,
		Available: []domain.DataNeed{domain.NeedCostDaily, domain.NeedResourceID},
	}
}

func rulesOf(t *testing.T, w workspace, statuses ...plugins.Status) []detection.Rule {
	t.Helper()
	s := yamlrule.NewSession(w.store)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	rules, err := s.Rules(statuses)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func evaluate(t *testing.T, r detection.Rule, rc detection.RuleContext, params detection.Params) detection.Result {
	t.Helper()
	if params == nil {
		params = detection.Values(r, detection.Setting{})
	}
	rc.Params = params
	res, err := r.Evaluate(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestExampleFindsTheBusyGateway(t *testing.T) {
	w := newWorkspace(t)
	st := valid(t, example(t), plugins.StateOn)
	r := rulesOf(t, w, st)[0]
	if r.ID() != "custom.nat_gateway_cost" || r.Version() != "1.0.0+"+st.Hash[:12] || r.Kind() != domain.RuleContinuous {
		t.Fatalf("got %s %s %s", r.ID(), r.Version(), r.Kind())
	}
	if p := r.DefaultParams(); len(p) != 1 || p[0].Name != "min_daily_cost" || p[0].Default.String() != "10" {
		t.Fatalf("params %+v", p)
	}
	rc := w.context(t)
	res := evaluate(t, r, rc, nil)
	if res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
		t.Fatalf("got %s %q with %d findings", res.Status, res.Reason, len(res.Findings))
	}
	f := res.Findings[0]
	span, _ := rc.Span()
	days := span.From.DaysUntil(span.To) + 1
	daily := domain.DecimalOf(int64(15 * min(days, 30))).Quo(domain.DecimalOf(30)).Round(10)
	if f.Evidence[0].Value.Money == nil || f.Evidence[0].Value.Money.Amount.CmpTo(daily) != 0 {
		t.Fatalf("evidence %+v, want %s USD", f.Evidence[0].Value, daily)
	}
	shown := domain.Money{Amount: daily, Currency: "USD"}.Rounded().String()
	if want := "NAT gateway nat-busy costs " + shown + " USD each day"; f.Title != want {
		t.Fatalf("title %q, want %q", f.Title, want)
	}
	if f.Impact.Amount.CmpTo(daily.Mul(domain.MustDecimal("30.44")).Round(10)) != 0 || f.ImpactLabel != domain.ImpactIfItContinues {
		t.Fatalf("impact %s %s", f.Impact, f.ImpactLabel)
	}
	if f.Observation.Method != "Custom rule from the plugin nat_gateway_cost" || f.Observation.Period.To != span.To ||
		f.Observation.Period.From != span.To.AddDays(-29) || f.Observation.Chart == nil || f.Observation.Chart.Function != domain.QueryTrend {
		t.Fatalf("observation %+v", f.Observation)
	}
	if e := f.Evidence[0]; e.ID != "E1" || e.ValueIsTotal || e.QueryRef == nil || e.QueryRef.Function != domain.QueryRecords {
		t.Fatalf("evidence %+v", e)
	}
	key, err := domain.ScopeKey(f.Scope)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := domain.ScopeKey(domain.Scope{Filters: []domain.Filter{
		{Dimension: domain.DimensionProvider, Values: []string{"Test Cloud"}},
		{Dimension: domain.DimensionBillingAccount, Values: []string{"acct-1"}},
		{Dimension: domain.DimensionResource, Values: []string{"nat-busy"}},
	}, Currencies: []domain.Currency{"USD"}})
	if key != want {
		t.Fatalf("scope %s, want %s", key, want)
	}
	if f.NextSteps.Investigate[0] != "Find the workloads that send traffic through nat-busy." || f.Confidence != domain.ConfidenceMedium {
		t.Fatalf("steps %+v", f.NextSteps)
	}
	if ft, err := domain.FindingTypeOf(r.ID()); err != nil || ft != domain.FindingAnomaly {
		t.Fatalf("finding type %q, %v", ft, err)
	}

	lower := evaluate(t, r, rc, detection.Params{"min_daily_cost": domain.MustDecimal("1")})
	if len(lower.Findings) != 2 {
		t.Fatalf("with a lower limit: %d findings, want 2", len(lower.Findings))
	}
	again := evaluate(t, rulesOf(t, w, st)[0], rc, nil)
	if !reflect.DeepEqual(again.Findings, res.Findings) {
		t.Fatal("a second run on the same data gave other findings")
	}
}

// An account whose data ends before the reference date of the workspace: the example divides by the days with data.
func TestExampleUsesTheDaysWithData(t *testing.T) {
	var extra strings.Builder
	for d := domain.MustDate("2026-08-01"); d.Compare(domain.MustDate("2026-09-20")) <= 0; d = d.AddDays(1) {
		fmt.Fprintf(&extra, "%s,%s,12.00,12.00,12.00,USD,NAT Gateway,Test Cloud,acct-2,,nat-early,nat-early,eu-west-1,sku-nat-early,,standard,24,Hours,usage,usage_based,,,li-e-%s,actual\n",
			d, d.AddDays(1), d)
	}
	w := newWorkspaceWith(t, extra.String())
	rc := w.context(t)
	res := evaluate(t, rulesOf(t, w, valid(t, example(t), plugins.StateOn))[0], rc, nil)
	var got *detection.Finding
	for i, f := range res.Findings {
		if a, ok := detection.AccountOf(f.Scope); ok && a.ID == "acct-2" {
			got = &res.Findings[i]
		}
	}
	if got == nil {
		t.Fatalf("no finding of acct-2 in %d findings (%s %q)", len(res.Findings), res.Status, res.Reason)
	}
	if m := got.Evidence[0].Value.Money; m == nil || m.Amount.CmpTo(domain.MustDecimal("12")) != 0 {
		t.Fatalf("evidence %+v, want 12 USD each day", got.Evidence[0].Value)
	}
}

func TestRunnerStates(t *testing.T) {
	w := newWorkspace(t)
	on := valid(t, example(t), plugins.StateOn)
	off, changed := on, on
	off.State, changed.State = plugins.StateOff, plugins.StateChanged
	settings := map[string]detection.Setting{"custom.nat_gateway_cost": {Enabled: true}}
	for _, c := range []struct {
		status plugins.Status
		want   string
	}{{off, plugins.RuleReasonOff}, {changed, plugins.RuleReasonChanged}} {
		out, err := detection.Run(context.Background(), rulesOf(t, w, c.status), settings, w.context(t), func(int, int, string) {})
		if err != nil {
			t.Fatal(err)
		}
		if r := out[0].Result; r.Status != domain.RuleTurnedOff || r.Reason != c.want {
			t.Fatalf("state %s: got %s %q", c.status.State, r.Status, r.Reason)
		}
	}
	missing := strings.Replace(example(t), "requires: [cost_daily, resource_id]", "requires: [cost_daily, resource_id, metric_cpu]", 1)
	rc := w.context(t)
	out, err := detection.Run(context.Background(), rulesOf(t, w, valid(t, missing, plugins.StateOn)), settings, rc, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if r := out[0].Result; r.Status != domain.RuleMissingData || r.Reason != "Needs CPU metrics." {
		t.Fatalf("got %s %q", r.Status, r.Reason)
	}
}

func TestValidationProblems(t *testing.T) {
	ex := example(t)
	cases := []struct {
		name, manifest, text string
	}{
		{"unknown key", strings.Replace(ex, "  query: |", "  querry: x\n  query: |", 1), "plugin.yaml has the unknown key rule.querry."},
		{"no query", queryBlock.ReplaceAllLiteralString(ex, "  finding:"), "plugin.yaml has no rule.query."},
		{"reserved parameter", strings.Replace(ex, "name: min_daily_cost", "name: window_days", 1), "A parameter in plugin.yaml cannot have the name window_days. The host uses this name."},
		{"default outside the range", strings.Replace(ex, "default: 10", "default: 200000", 1), "The default of the parameter min_daily_cost in plugin.yaml is not inside its range."},
		{"unknown placeholder", strings.Replace(ex, "{{daily_cost}} {{currency}} each day", "{{dailycost}}", 1), "finding.title uses {{dailycost}}, but the query has no such column."},
		{"unknown parameter", strings.Replace(ex, ">= $min_daily_cost", ">= $min_cost", 1), "The query uses $min_cost, but the rule has no parameter with this name."},
		{"scope column", strings.Replace(ex, "scope: [resource_id]", "scope: [daily_cost]", 1), "rule.finding.scope in plugin.yaml has the column daily_cost, which is not a rollup column."},
		{"no result column", strings.Replace(ex, "scope: [resource_id]", "scope: [region_id]", 1), "The query has no column region_id."},
		{"impact column type", strings.Replace(ex, "impact: { type: daily, column: daily_cost }", "impact: { type: daily, column: resource_id }", 1), "The column resource_id of the query must be a number."},
		{"unknown table", withQuery(t, "SELECT * FROM ai_message"), "The query reads ai_message, which is not a rule table."},
		{"syntax", withQuery(t, "SELEC 1"), "The query failed: syntax error at or near"},
		{"unknown unit", strings.Replace(ex, "unit: currency_units", "unit: dollars", 1),
			"The unit of the parameter min_daily_cost in plugin.yaml is not a known unit."},
		{"deep nesting", withQuery(t, "SELECT "+columns+", 1.5 AS daily_cost FROM "+strings.Repeat("(SELECT * FROM ", 1100)+"range(1)"+strings.Repeat(")", 1100)),
			"The query has too many nested expressions. Make the query simpler."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if p := problem(t, c.manifest); !strings.HasPrefix(p.Text, c.text) || p.Fix == "" || strings.Contains(p.Text+p.Fix, "[") || strings.Contains(p.Text, "SET") {
				t.Fatalf("got %+v, want %q", p, c.text)
			}
		})
	}
}

// columns are the result columns that the example template needs.
const columns = `'Test Cloud' AS provider, 'acct-1' AS billing_account_id, 'USD' AS currency, 'nat-x' AS resource_id`

func TestEscapesFailTheValidation(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	dir := t.TempDir()
	csv := filepath.Join(dir, "file.csv")
	if err := os.WriteFile(csv, []byte("a\n1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := newWorkspace(t)
	db := filepath.Join(w.dir, storage.DatabaseFile)
	oneSelect := "The query must be exactly one SELECT statement."
	cases := map[string]string{
		"SELECT * FROM read_csv('" + csv + "')":                          "The query uses the table function read_csv().",
		"SELECT * FROM read_text('/etc/hosts')":                          "The query uses the table function read_text().",
		"SELECT * FROM glob('/*')":                                       "The query uses the table function glob().",
		"FROM '" + csv + "'":                                             "which is not a rule table.",
		"SELECT * FROM read_parquet('" + server.URL + "/x.parquet')":     "The query uses the table function read_parquet().",
		"FROM '" + server.URL + "/x.csv'":                                "which is not a rule table.",
		"INSTALL httpfs":                                                 oneSelect,
		"LOAD httpfs":                                                    oneSelect,
		"ATTACH '" + db + "' AS w":                                       oneSelect,
		"ATTACH ':memory:' AS m":                                         oneSelect,
		"COPY daily_cost TO '" + filepath.Join(dir, "out.csv") + "'":     oneSelect,
		"EXPORT DATABASE '" + filepath.Join(dir, "export") + "'":         oneSelect,
		"PRAGMA enable_external_access = true":                           oneSelect,
		"SET enable_external_access = true":                              oneSelect,
		"RESET enable_external_access":                                   oneSelect,
		"SET lock_configuration = false":                                 oneSelect,
		"SELECT 1; DROP TABLE daily_cost":                                oneSelect,
		"SELECT 1 /* a comment */ ; SELECT 2":                            oneSelect,
		"SELECT 1 -- a comment\n; DROP TABLE daily_cost":                 oneSelect,
		"CREATE TABLE x AS SELECT 1":                                     oneSelect,
		"PIVOT daily_cost ON currency":                                   oneSelect,
		"SELECT " + columns + ", 1 AS daily_cost WHERE now() > 0":        "The query uses now().",
		"SELECT " + columns + ", 1 AS daily_cost WHERE current_date > 0": "The query uses current_date.",
		"SELECT " + columns + ", random() AS daily_cost":                 "The query uses random().",
		"SELECT * FROM ai_message":                                       "The query reads ai_message, which is not a rule table.",
		// These can change the state of the sandbox or run SQL text that the checks do not see.
		"SELECT * FROM enable_logging(storage := 'file', storage_path := '" + dir + "')": "The query uses the table function enable_logging().",
		"SELECT * FROM enable_profiling()":                                               "The query uses the table function enable_profiling().",
		"SELECT * FROM truncate_duckdb_logs()":                                           "The query uses the table function truncate_duckdb_logs().",
		"SELECT * FROM query('SELECT random()')":                                         "The query uses the table function query().",
		"SELECT * FROM query_table('daily_cost')":                                        "The query uses the table function query_table().",
		"SELECT * FROM json_execute_serialized_sql('{}')":                                "The query uses the table function json_execute_serialized_sql().",
		"SELECT * FROM checkpoint()":                                                     "The query uses the table function checkpoint().",
		"SELECT * FROM duckdb_settings()":                                                "The query uses the table function duckdb_settings().",
		"SELECT * FROM duckdb_secrets()":                                                 "The query uses the table function duckdb_secrets().",
		"SELECT * FROM pg_settings":                                                      "The query reads pg_settings, which is not a rule table.",
		"SELECT * FROM main.duckdb_tables":                                               "The query reads duckdb_tables, which is not a rule table.",
		"SELECT * FROM (WITH pg_settings AS (SELECT 1) SELECT 1), pg_settings":           "The query has a WITH table with the name pg_settings",
		"DESCRIBE daily_cost":                                                            "The query uses DESCRIBE, SHOW, or SUMMARIZE.",
		"SELECT * FROM (DESCRIBE daily_cost)":                                            "The query uses DESCRIBE, SHOW, or SUMMARIZE.",
		"SELECT " + columns + ", current_setting('secret_directory') AS daily_cost":      "The query uses current_setting().",
		"SELECT " + columns + ", write_log('x') AS daily_cost":                           "The query uses write_log().",
		"SELECT " + columns + ", sleep_ms(1) AS daily_cost":                              "The query uses sleep_ms().",
		"SELECT " + columns + ", pg_sleep(1) AS daily_cost":                              "The query uses pg_sleep().",
		"SELECT " + columns + ", nextval('x') AS daily_cost":                             "The query uses nextval().",
		// The result of these depends on the run.
		"SELECT " + columns + ", uuidv4() AS daily_cost":                             "The query uses uuidv4().",
		"SELECT " + columns + ", uuidv7() AS daily_cost":                             "The query uses uuidv7().",
		"SELECT " + columns + ", current_localtimestamp() AS daily_cost":             "The query uses current_localtimestamp().",
		"SELECT " + columns + ", localtimestamp AS daily_cost":                       "The query uses localtimestamp.",
		"SELECT " + columns + ", current_query() AS daily_cost":                      "The query uses current_query().",
		"SELECT " + columns + ", txid_current() AS daily_cost":                       "The query uses txid_current().",
		"SELECT " + columns + ", current_transaction_id() AS daily_cost":             "The query uses current_transaction_id().",
		"SELECT " + columns + ", ago(INTERVAL 1 DAY) AS daily_cost":                  "The query uses ago().",
		"SELECT " + columns + ", 1.5 AS daily_cost FROM daily_cost USING SAMPLE 10%": "The query uses a sample.",
	}
	before := listFiles(t, dir, w.dir)
	for q, want := range cases {
		p := problem(t, withQuery(t, q))
		if !strings.Contains(p.Text, want) {
			t.Errorf("%q: got %q, want %q", q, p.Text, want)
		}
	}
	if after := listFiles(t, dir, w.dir); !slices.Equal(before, after) {
		t.Fatalf("the files changed: %v, then %v", before, after)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("the HTTP server got %d requests", n)
	}
}

func listFiles(t *testing.T, dirs ...string) []string {
	t.Helper()
	var out []string
	for _, d := range dirs {
		err := filepath.WalkDir(d, func(path string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() {
				return nil
			}
			info, err := e.Info()
			if err != nil {
				return err
			}
			out = append(out, path+" "+info.ModTime().String())
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestRunLimits(t *testing.T) {
	w := newWorkspace(t)
	cases := []struct {
		name, query, reason string
	}{
		{"time", "SELECT " + columns + ", CAST(count(*) AS DECIMAL(38, 10)) AS daily_cost FROM range(1000000) a, range(1000000) b",
			"The query took more than 10 seconds. Make the query simpler or the window shorter."},
		{"memory", "SELECT " + columns + ", CAST(len(l) AS DECIMAL(38, 10)) AS daily_cost FROM (SELECT list(range || 'x') AS l FROM range(300000000))",
			"The query used more than 1 GB of memory."},
		{"rows", "SELECT 'Test Cloud' AS provider, 'acct-1' AS billing_account_id, 'USD' AS currency, CAST(range AS VARCHAR) AS resource_id, 1.5 AS daily_cost FROM range(100000000)",
			"The query gave more than 1,000 rows. Make the limits of the rule stricter."},
		{"same scope", "SELECT " + columns + ", 1.5 AS daily_cost FROM range(2)", "Two rows of the query have the same scope."},
		{"negative impact", "SELECT " + columns + ", -1.5 AS daily_cost", "The rule gave a result that is not valid: the impact column daily_cost must have a value of 0 or more."},
		{"data error", "SELECT " + columns + ", CAST(service_name AS DECIMAL(38, 10)) AS daily_cost FROM daily_cost", "The query failed: Conversion Error."},
		{"large number", "SELECT " + columns + ", 1e30::DOUBLE AS daily_cost",
			"The rule gave a result that is not valid: the column daily_cost is too large."},
		{"large impact", "SELECT " + columns + ", 1000000000000000000000000000::DECIMAL(38, 10) AS daily_cost",
			"The rule gave a result that is not valid: the column daily_cost is too large."},
		{"long text", "SELECT 'Test Cloud' AS provider, 'acct-1' AS billing_account_id, 'USD' AS currency, repeat('n', 501) AS resource_id, 1.5 AS daily_cost",
			"The rule gave a result that is not valid: the column resource_id has a text longer than 500 characters."},
		{"long filled text", "SELECT 'Test Cloud' AS provider, 'acct-1' AS billing_account_id, 'USD' AS currency, repeat('n', 480) AS resource_id, 1.5 AS daily_cost",
			"The rule gave a result that is not valid: the filled text of finding.next_steps.investigate is longer than 500 characters."},
		{"large result", "SELECT 'Test Cloud' AS provider, 'acct-1' AS billing_account_id, 'USD' AS currency, CAST(range AS VARCHAR) AS resource_id, " +
			"1.5 AS daily_cost" + strings.Repeat(", repeat('x', 500)", 40) + " FROM range(1000)",
			"The rule gave a result that is not valid: the result is larger than 16 MB."},
	}
	before := listFiles(t, w.dir)
	statuses := make([]plugins.Status, len(cases))
	for i, c := range cases {
		statuses[i] = valid(t, withQuery(t, c.query), plugins.StateOn)
	}
	rc := w.context(t)
	s := yamlrule.NewSession(w.store)
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	for i, c := range cases {
		rules, err := s.Rules(statuses[i : i+1])
		if err != nil {
			t.Fatal(err)
		}
		res := evaluate(t, rules[0], rc, nil)
		if res.Status != domain.RuleFailed || res.Reason != c.reason {
			t.Errorf("%s: got %s %q, want %q", c.name, res.Status, res.Reason, c.reason)
		}
	}
	example, err := s.Rules([]plugins.Status{valid(t, example(t), plugins.StateOn)})
	if err != nil {
		t.Fatal(err)
	}
	if res := evaluate(t, example[0], rc, nil); res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
		t.Fatalf("the next rule: got %s %q", res.Status, res.Reason)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if after := listFiles(t, w.dir); !slices.Equal(before, after) {
		t.Fatalf("the workspace files changed: %v, then %v", before, after)
	}
}

// A failed query writes the full DuckDB error to the server log. The reason stays short.
func TestFailureLogsTheFullError(t *testing.T) {
	w := newWorkspace(t)
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(old) })
	st := valid(t, withQuery(t, "SELECT "+columns+", CAST(service_name AS DECIMAL(38, 10)) AS daily_cost FROM daily_cost"), plugins.StateOn)
	res := evaluate(t, rulesOf(t, w, st)[0], w.context(t), nil)
	if res.Reason != "The query failed: Conversion Error." {
		t.Fatalf("reason %q", res.Reason)
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "DECIMAL") {
		t.Errorf("log %q has no full error", log.String())
	}
}

// The scope values lose their control and format characters.
func TestScopeValuesLoseControlCharacters(t *testing.T) {
	w := newWorkspace(t)
	st := valid(t, withQuery(t, "SELECT 'Test Cloud' AS provider, 'acct-1' AS billing_account_id, 'USD' AS currency, "+
		"chr(27) || '[2J' || chr(8238) || 'nat' || chr(7) AS resource_id, 1.5 AS daily_cost"), plugins.StateOn)
	res := evaluate(t, rulesOf(t, w, st)[0], w.context(t), nil)
	if res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
		t.Fatalf("got %s %q", res.Status, res.Reason)
	}
	f := res.Findings[0]
	if v := f.Scope.Filters[2].Values[0]; v != "[2Jnat" || !strings.Contains(f.Title, "[2Jnat costs") {
		t.Errorf("scope value %q, title %q", v, f.Title)
	}
}

func TestEventRule(t *testing.T) {
	w := newWorkspace(t)
	m := withQuery(t, `SELECT provider, billing_account_id, currency, resource_id, min(charge_date) AS event_start,
  max(charge_date) AS event_end, sum(effective_cost) / $window_days AS daily_cost
FROM daily_cost
WHERE service_name = 'NAT Gateway' AND charge_date >= $period_start
GROUP BY ALL
HAVING sum(effective_cost) / $window_days >= $min_daily_cost`)
	m = strings.Replace(m, "kind: continuous", "kind: event", 1)
	rc := w.context(t)
	res := evaluate(t, rulesOf(t, w, valid(t, m, plugins.StateOn))[0], rc, nil)
	if res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
		t.Fatalf("got %s %q with %d findings", res.Status, res.Reason, len(res.Findings))
	}
	f := res.Findings[0]
	span, _ := rc.Span()
	if f.EventStart == nil || f.EventEnd == nil || *f.EventEnd != span.To || f.Observation.Period.From != *f.EventStart {
		t.Fatalf("event %v to %v, period %+v", f.EventStart, f.EventEnd, f.Observation.Period)
	}
	noDates := strings.Replace(example(t), "kind: continuous", "kind: event", 1)
	if p := problem(t, noDates); p.Text != "The query has no column event_start." {
		t.Fatalf("got %+v", p)
	}
}

func TestRuleTablesEndAtTheReferenceDate(t *testing.T) {
	ctx := context.Background()
	w := newWorkspace(t)
	dates, err := w.engine.AccountDates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.MustDate("2026-09-20")
	dates[0].ReferenceDate = ref
	dir, err := w.store.WriteRuleTables(ctx, dates, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	db, err := storage.Open(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var last string
	var accounts, keys int
	err = db.QueryRowContext(ctx, `SELECT CAST(max(charge_date) AS VARCHAR), (SELECT count(*) FROM read_parquet(?)),
		(SELECT count(*) FROM read_parquet(?)) FROM read_parquet(?)`,
		filepath.Join(dir, "account_dates.parquet"), filepath.Join(dir, "rollup_tag_keys.parquet"),
		filepath.Join(dir, "daily_cost.parquet")).Scan(&last, &accounts, &keys)
	if err != nil {
		t.Fatal(err)
	}
	if last != "2026-09-20" || accounts != 1 || keys != 0 {
		t.Fatalf("got the last day %s, %d accounts, %d tag keys", last, accounts, keys)
	}
}

// Queries that DuckDB cannot stop in time or that use memory outside its memory limit (section 5.11.4, "Rule
// process"). The prepare of the validation folds the constants, so it runs them too.
var (
	bigString  = "SELECT " + columns + ", CAST(length(repeat('x', 4000000000)) AS DECIMAL(38, 10)) AS daily_cost"
	longRegexp = "SELECT " + columns + ", CAST(length(regexp_replace(repeat('ab', 150000000), 'a', 'b', 'g')) AS DECIMAL(38, 10)) AS daily_cost"
	timeText   = "The query took more than 10 seconds. Make the query simpler or the window shorter."
	memoryText = "The query used more than 1 GB of memory."
)

// stopped reports whether got is the text of want. On a slow computer, the time limit can stop the memory query
// before its memory passes the limit. Both limits stop the query, which is what the tests must show.
func stopped(got, want string) bool {
	return got == want || (want == memoryText && got == timeText)
}

func TestLimitsOfTheValidation(t *testing.T) {
	for _, c := range []struct{ query, want string }{{bigString, memoryText}, {longRegexp, timeText}} {
		manifest := withQuery(t, c.query)
		start := time.Now()
		if p := problem(t, manifest); !stopped(p.Text, c.want) {
			t.Errorf("%s: got %q, want %q", c.query, p.Text, c.want)
		}
		if d := time.Since(start); d > 12*time.Second {
			t.Errorf("%s: the validation took %s", c.query, d)
		}
		// The second scan uses the result of the first check of the same rule.
		start = time.Now()
		if p := problem(t, manifest); !stopped(p.Text, c.want) {
			t.Errorf("%s: the second scan got %q", c.query, p.Text)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s: the second scan took %s, so it checked the rule again", c.query, d)
		}
	}
}

// failing returns the status of a plugin that is on, but whose rule failed the validation.
func failing(t *testing.T, query string) plugins.Status {
	t.Helper()
	return plugins.Status{Plugin: scan(t, withQuery(t, query)), State: plugins.StateOn}
}

func TestLimitsOfARun(t *testing.T) {
	w := newWorkspace(t)
	rc := w.context(t)
	s := yamlrule.NewSession(w.store)
	rules, err := s.Rules([]plugins.Status{failing(t, bigString), failing(t, longRegexp), valid(t, example(t), plugins.StateOn)})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{memoryText, timeText} {
		start := time.Now()
		if res := evaluate(t, rules[i], rc, nil); res.Status != domain.RuleFailed || !stopped(res.Reason, want) {
			t.Errorf("rule %d: got %s %q, want %q", i, res.Status, res.Reason, want)
		}
		if d := time.Since(start); d > 12*time.Second {
			t.Errorf("rule %d took %s", i, d)
		}
		if yamlrule.HasProcess(s) {
			t.Errorf("rule %d: the rule process still runs", i)
		}
	}
	if res := evaluate(t, rules[2], rc, nil); res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
		t.Fatalf("the next rule: got %s %q", res.Status, res.Reason)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAStopOfTheRuleProcessDoesNotStopTheRun(t *testing.T) {
	w := newWorkspace(t)
	rc := w.context(t)
	s := yamlrule.NewSession(w.store)
	logging := "SELECT " + columns + ", 1 AS daily_cost FROM enable_logging(storage := 'file', storage_path := '" + t.TempDir() + "')"
	rules, err := s.Rules([]plugins.Status{failing(t, logging), valid(t, example(t), plugins.StateOn)})
	if err != nil {
		t.Fatal(err)
	}
	if res := evaluate(t, rules[0], rc, nil); res.Status != domain.RuleFailed || !strings.HasPrefix(res.Reason, "The query uses the table function enable_logging().") {
		t.Fatalf("got %s %q", res.Status, res.Reason)
	}
	if res := evaluate(t, rules[1], rc, nil); res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
		t.Fatalf("after a refused rule: got %s %q", res.Status, res.Reason)
	}
	yamlrule.KillProcess(s)
	if res := evaluate(t, rules[1], rc, nil); res.Status != domain.RuleFailed || res.Reason != "The rule sandbox stopped during the query." {
		t.Fatalf("after a crash: got %s %q", res.Status, res.Reason)
	}
	if res := evaluate(t, rules[1], rc, nil); res.Status != domain.RuleEvaluated || len(res.Findings) != 1 {
		t.Fatalf("the rule after the crash: got %s %q", res.Status, res.Reason)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
