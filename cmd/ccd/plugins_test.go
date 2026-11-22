package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
)

// exampleRule is the YAML rule of examples/plugins (section 5.11.4).
var exampleRule = filepath.Join("..", "..", "examples", "plugins", "nat_gateway_cost", "plugin.yaml")

const mappingManifest = "format: ccd-plugin/1\nname: acme_billing\ntype: mapping\nversion: 1.0.0\ndescription: Reads the Acme bill.\n" +
	"profile:\n  name: Acme billing\n  source_time_zone: UTC\n  fields:\n" +
	"    - field: ChargePeriodStart\n      columns: [d]\n    - field: BilledCost\n      columns: [c]\n" +
	"    - field: BillingCurrency\n      constant: USD\n    - field: ServiceName\n      columns: [s]\n"

// pluginHome gives the test its own home folder, so that the plugin folder is a test folder.
func pluginHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CCD_SECRET_STORE", "file")
	return home
}

func writeFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPluginsCommands(t *testing.T) {
	home := pluginHome(t)
	ws := t.TempDir()
	ctx := context.Background()

	out, err := run(t, ctx, "plugins", "list", "--workspace", ws)
	if err != nil || strings.TrimSpace(out) != noPlugins {
		t.Fatalf("got %v: %s", err, out)
	}

	src := t.TempDir()
	bad := writeFile(t, src, "bad.yaml", "format: ccd-plugin/1\nname: bad\ntype: mapping\n")
	if _, err := run(t, ctx, "plugins", "install", bad); exitCode(err) != exitUsage ||
		!strings.HasPrefix(errorText(err), "Cannot install the plugin:\n  plugin.yaml has no version. ") {
		t.Fatalf("got %v, want exit code 1", err)
	}
	if _, err := run(t, ctx, "plugins", "install"); err == nil || !strings.HasPrefix(err.Error(), "Give the path of a plugin folder") {
		t.Fatalf("got %v", err)
	}
	if _, err := run(t, ctx, "plugins", "remove", "../default"); exitCode(err) != exitUsage || !strings.HasPrefix(err.Error(), "A plugin name has") {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(home, ".cloud-cost-detective", "plugins")); len(entries) != 0 {
		t.Fatalf("a failed install left %v", entries)
	}

	mapping := writeFile(t, src, "acme.yaml", mappingManifest)
	out, err = run(t, ctx, "plugins", "install", mapping)
	if err != nil || out != "Installed acme_billing 1.0.0 (Mapping profile). Imports can use the profile Acme billing now.\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	_, err = run(t, ctx, "plugins", "install", mapping)
	if exitCode(err) != exitData || errorText(err) != "A plugin with the name acme_billing is installed. Add --replace to replace it." {
		t.Fatalf("got %v", err)
	}
	if _, err := run(t, ctx, "plugins", "install", mapping, "--replace"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "plugins", "install", exampleRule)
	if err != nil || out != "Installed nat_gateway_cost 1.0.0 (YAML rule). Enable it with: ccd plugins enable nat_gateway_cost\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	out, err = run(t, ctx, "plugins", "install", exampleRule, "--replace")
	if err != nil || !strings.HasSuffix(out, " The files did not change, so the plugin keeps its state in each workspace.\n") {
		t.Fatalf("got %v: %q", err, out)
	}
	_, err = run(t, ctx, "plugins", "install", exampleRule)
	if exitCode(err) != exitData || errorText(err) != "A plugin with the name nat_gateway_cost is installed. Add --replace to replace it." {
		t.Fatalf("got %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, ".cloud-cost-detective", "plugins", "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err = run(t, ctx, "plugins", "--workspace", ws)
	if err != nil || !strings.Contains(out, "NAME") || !regexpLine(out, `acme_billing\s+Mapping profile\s+1\.0\.0\s+On`) ||
		!regexpLine(out, `nat_gateway_cost\s+YAML rule\s+1\.0\.0\s+Off`) || !strings.Contains(out, "notes.txt is not a plugin.") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "plugins", "show", "nat_gateway_cost", "--workspace", ws)
	if err != nil || !strings.Contains(out, "Type: YAML rule") || !strings.Contains(out, "Fingerprint: ") || !strings.Contains(out, "Query:\n  SELECT") ||
		!strings.Contains(out, "Limit: Minimum daily cost: 10 in the currency of the data (default 10 in the currency of the data)\n") ||
		!strings.Contains(out, "This rule runs in a sandbox.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := run(t, ctx, "plugins", "show", "nosuch", "--workspace", ws); exitCode(err) != exitData {
		t.Fatalf("got %v, want exit code 2", err)
	}

	// The test has no terminal, so the enable needs --yes.
	_, err = run(t, ctx, "plugins", "enable", "nat_gateway_cost", "--workspace", ws)
	if exitCode(err) != exitUsage || !strings.Contains(err.Error(), "Run it in a terminal or add --yes") {
		t.Fatalf("got %v", err)
	}
	out, err = run(t, ctx, "plugins", "enable", "nat_gateway_cost", "--yes", "--workspace", ws)
	if err != nil || !strings.Contains(out, "Fingerprint: ") || !strings.Contains(out, "This rule runs in a sandbox.") ||
		!strings.HasSuffix(out, "Enabled nat_gateway_cost.\n") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "plugins", "enable", "nat_gateway_cost", "--yes", "--workspace", ws)
	if err != nil || out != "nat_gateway_cost is already on.\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	_, err = run(t, ctx, "plugins", "enable", "acme_billing", "--yes", "--workspace", ws)
	if exitCode(err) != exitUsage || !strings.Contains(err.Error(), "A mapping profile is always on.") {
		t.Fatalf("got %v", err)
	}
	out, err = run(t, ctx, "plugins", "list", "--json", "--workspace", ws)
	var list api.PluginList
	if err != nil || json.Unmarshal([]byte(out), &list) != nil || len(list.Plugins) != 2 || list.Plugins[1].State != api.PluginOn {
		t.Fatalf("got %v: %s", err, out)
	}

	out, err = run(t, ctx, "plugins", "disable", "nat_gateway_cost", "--workspace", ws)
	if err != nil || out != "Disabled nat_gateway_cost. Its findings stay in the list.\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	out, err = run(t, ctx, "plugins", "show", "nat_gateway_cost", "--workspace", ws)
	if err != nil || !strings.Contains(out, "\nLast enabled: ") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "plugins", "remove", "nat_gateway_cost", "--workspace", ws)
	if err != nil || out != "Removed nat_gateway_cost. Its findings stay in the list.\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	if _, err := run(t, ctx, "plugins", "remove", "nat_gateway_cost", "--workspace", ws); exitCode(err) != exitData {
		t.Fatalf("got %v, want exit code 2", err)
	}

	_, err = run(t, ctx, "workspace", "create", "plugins")
	if err == nil || errorText(err) != "plugins is a reserved name. Use another name." {
		t.Fatalf("got %v", err)
	}
	pluginDir := filepath.Join(home, ".cloud-cost-detective", "plugins")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(pluginDir, link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{pluginDir, pluginDir + "/", link} {
		_, err = run(t, ctx, "findings", "--workspace", dir)
		if err == nil || errorText(err) != "plugins is a reserved name. Use another name." {
			t.Fatalf("%s: got %v", dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "ccd.duckdb")); !os.IsNotExist(err) {
		t.Fatalf("the plugin folder has a workspace database: %v", err)
	}
}

// natGatewayBilling is a billing file with a NAT gateway that costs 20 USD each day.
func natGatewayBilling(t *testing.T, days int) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,ChargeCategory\n")
	start := time.Now().UTC().AddDate(0, 0, -days)
	for i := range days {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		fmt.Fprintf(&b, "%s,20,20,USD,NAT Gateway,aws,111122223333,nat-0abc,Usage\n", day)
		fmt.Fprintf(&b, "%s,5,5,USD,Compute,aws,111122223333,i-0abc,Usage\n", day)
	}
	return writeFile(t, t.TempDir(), "billing.csv", b.String())
}

func TestPluginYAMLRuleEndToEnd(t *testing.T) {
	pluginHome(t)
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "import", natGatewayBilling(t, 45), "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "plugins", "install", exampleRule); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "plugins", "enable", "nat_gateway_cost", "--yes", "--workspace", ws)
	if err != nil || !strings.HasSuffix(out, "Enabled nat_gateway_cost. An analysis run starts now.\n") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := run(t, ctx, "analyze", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "findings", "--workspace", ws, "--json")
	if err != nil || !strings.Contains(out, `"custom.nat_gateway_cost"`) || !strings.Contains(out, "nat-0abc") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "findings", "--workspace", ws)
	if err != nil || !strings.Contains(out, "NAT gateway nat-0abc costs 20.00 USD each day") {
		t.Fatalf("got %v: %s", err, out)
	}

	if _, err := run(t, ctx, "plugins", "disable", "nat_gateway_cost", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "rules", "list", "--workspace", ws)
	if err != nil || !regexpLine(out, `^custom\.nat_gateway_cost \(.*, plugin off\): `) {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "analyze", "--workspace", ws)
	if err != nil || !regexpLine(out, `^Did not run: .* \(plugin nat_gateway_cost\)\. The plugin is off\. Run ccd plugins enable nat_gateway_cost\.$`) {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := run(t, ctx, "plugins", "remove", "nat_gateway_cost", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	// The findings of a removed rule stay in the list.
	out, err = run(t, ctx, "findings", "--workspace", ws, "--json")
	if err != nil || !strings.Contains(out, `"custom.nat_gateway_cost"`) {
		t.Fatalf("got %v: %s", err, out)
	}
}

// regexpLine reports whether a line of text matches the pattern.
func regexpLine(text, pattern string) bool {
	return regexp.MustCompile(`(?m)` + pattern).MatchString(text)
}

func TestPluginMappingExampleImportsItsFile(t *testing.T) {
	pluginHome(t)
	ws := t.TempDir()
	ctx := context.Background()
	example := filepath.Join("..", "..", "examples", "plugins", "acme_billing")
	out, err := run(t, ctx, "plugins", "install", example)
	if err != nil || out != "Installed acme_billing 1.0.0 (Mapping profile). Imports can use the profile Acme billing now.\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	out, err = run(t, ctx, "import", filepath.Join(example, "testdata", "acme.csv"), "--mapping", "Acme billing", "--workspace", ws)
	if err != nil || !strings.Contains(out, "Imported acme.csv: 4 new rows, 0 already in the workspace, 0 changed, 0 rejected.") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "mappings", "list", "--workspace", ws)
	if err != nil || !regexpLine(out, `^custom\.acme_billing\s+Acme billing\s+\d+\s+the plugin acme_billing\s`) {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "summary", "--period", "2026-10-01..2026-10-02", "--by", "service", "--measure", "billed", "--workspace", ws)
	if err != nil || !regexpLine(out, `Virtual machines\s+80\.00 USD`) || !regexpLine(out, `Object storage\s+25\.25 USD`) {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestPluginTableKeepsTheReasonOutOfTheColumns(t *testing.T) {
	var b strings.Builder
	list := []api.Plugin{
		{Name: "cmdb", Type: api.PluginProgram, Version: "1.0.0", State: api.PluginChanged, Reason: "The plugin files changed after the enable. Enable it again."},
		{Name: "nat", Type: api.PluginYAMLRule, Version: "1.0.0", State: api.PluginOff},
	}
	if err := printPluginTable(&b, list); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(b.String(), "\n")
	if len(lines) != 5 || lines[2] != "  The plugin files changed after the enable. Enable it again." ||
		strings.Index(lines[0], "TYPE") != len("cmdb")+2 || strings.Index(lines[3], "YAML rule") != len("cmdb")+2 {
		t.Fatalf("got:\n%s", b.String())
	}
}
