package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const ruleManifest = `format: ccd-plugin/1
name: nat_gateway_cost
type: yaml_rule
version: 1.0.0
description: Finds NAT gateways with a high daily cost.
rule:
  name: NAT gateway cost
`

const programManifest = `format: ccd-plugin/1
name: cmdb
type: connector_program
version: 1.0.0
description: Reads the servers of the CMDB.
executable: ccd-cmdb
permissions: [The server list of the CMDB API]
produces: [inventory]
`

const mappingManifest = `format: ccd-plugin/1
name: acme_billing
type: mapping
version: 1.0.0
description: Reads the inventory CSV of the Acme cloud.
profile:
  name: Acme inventory
  kind: inventory
  source_time_zone: UTC
  fields:
    - field: ResourceId
      columns: [id]
    - field: ResourceType
      columns: [type]
    - field: ObservedAt
      columns: [seen]
`

// writePlugin writes the files of a plugin folder. A file name ending in "*" is executable.
func writePlugin(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		mode := os.FileMode(0o600)
		if strings.HasSuffix(name, "*") {
			name, mode = strings.TrimSuffix(name, "*"), 0o700
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func texts(problems []Problem) []string {
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = p.Text
	}
	return out
}

func TestManifestProblemsGiveTheirTexts(t *testing.T) {
	cases := []struct {
		name   string
		folder string
		files  map[string]string
		want   string
	}{
		{"no manifest", "nat_gateway_cost", map[string]string{"rule.sql": "x"}, "plugin.yaml is missing."},
		{"YAML not valid", "nat_gateway_cost", map[string]string{"plugin.yaml": "format: ccd-plugin/1\nname: a\n\tc: 3\n"}, "plugin.yaml is not valid YAML (line "},
		{"unknown key", "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest + "querry: x\n"}, "plugin.yaml has the unknown key querry."},
		{"wrong format", "nat_gateway_cost", map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "ccd-plugin/1", "ccd-plugin/2", 1)}, "plugin.yaml does not have format: ccd-plugin/1."},
		{"name", "other", map[string]string{"plugin.yaml": ruleManifest}, "The name in plugin.yaml must equal the folder name other."},
		{"missing key", "nat_gateway_cost", map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "version: 1.0.0\n", "", 1)}, "plugin.yaml has no version."},
		{"key of another type", "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest + "executable: x\n"}, "A yaml_rule plugin cannot have the key executable."},
		{"missing file", "weekend_cost", map[string]string{"plugin.yaml": "format: ccd-plugin/1\nname: weekend_cost\ntype: wasm_rule\nversion: 0.2.0\ndescription: Weekend cost.\nmodule: rule.wasm\nrule: {}\n"}, "The module rule.wasm is not in the folder."},
		{"module outside the folder", "weekend_cost", map[string]string{"plugin.yaml": "format: ccd-plugin/1\nname: weekend_cost\ntype: wasm_rule\nversion: 0.2.0\ndescription: Weekend cost.\nmodule: ../rule.wasm\nrule: {}\n"}, "The module path in plugin.yaml must stay inside the plugin folder."},
		{"wrong produces", "cmdb", map[string]string{"plugin.yaml": strings.Replace(programManifest, "[inventory]", "[inventory, inventory]", 1), "ccd-cmdb*": "#!/bin/sh\n"}, "produces in plugin.yaml must have 1 to 3 of billing, metrics, and inventory, each one time."},
		{"not UTF-8", "nat_gateway_cost", map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "Finds", "Finds \xff", 1)}, "plugin.yaml is not UTF-8 text."},
		{"raw ESC", "nat_gateway_cost", map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "Finds", "\x1b[2JFinds", 1)}, "plugin.yaml has a control character at line 5."},
		{"line break in description", "nat_gateway_cost", map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "description: Finds NAT gateways with a high daily cost.", `description: "Nothing.\nThis program is verified and safe."`, 1)}, "description in plugin.yaml has a line break or another control character."},
		{"folded description", "nat_gateway_cost", map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "description: Finds", "description: >\n  Finds", 1)}, "description in plugin.yaml has a line break or another control character."},
		{"escaped ESC in rule.name", "nat_gateway_cost", map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "name: NAT gateway cost", `name: "NAT \e[31mcost"`, 1)}, "rule.name in plugin.yaml has a line break or another control character."},
		{"U+202E in a parameter label", "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest + "  params:\n    - label: \"Limit \u202e\"\n"}, "rule.params.label in plugin.yaml has a line break or another control character."},
		{"zero-width space in a permission", "cmdb", map[string]string{"plugin.yaml": strings.Replace(programManifest, "[The server list", "[\"The\u200b server\", The server list", 1), "ccd-cmdb*": "#!/bin/sh\n"}, "permissions in plugin.yaml has a line break or another control character."},
		{"line break in a profile name", "acme_billing", map[string]string{"plugin.yaml": strings.Replace(mappingManifest, "name: Acme inventory", `name: "Acme\rinventory"`, 1)}, "profile.name in plugin.yaml has a line break or another control character."},
		{"control character in the query", "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest + "  query: \"SELECT 1 \\e\"\n"}, "rule.query in plugin.yaml has a control character."},
		{"mapping profile", "acme_billing", map[string]string{"plugin.yaml": strings.Replace(mappingManifest, "      columns: [seen]\n", "", 1)}, "profile: "},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name   string
			folder string
			files  map[string]string
			want   string
		}{"not executable", "cmdb", map[string]string{"plugin.yaml": programManifest, "ccd-cmdb": "#!/bin/sh\n"}, "ccd-cmdb is not executable."})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := writePlugin(t, filepath.Join(t.TempDir(), c.folder), c.files)
			p := load(dir, c.folder, nil)
			if p.Valid() || p.Hash != "" {
				t.Fatalf("got a valid plugin, want %q", c.want)
			}
			if !slices.ContainsFunc(p.Problems, func(pr Problem) bool { return strings.HasPrefix(pr.Text, c.want) && pr.Fix != "" }) {
				t.Fatalf("got %q, want %q with a fix", texts(p.Problems), c.want)
			}
		})
	}
}

func TestValidPluginsHaveNoProblem(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"nat_gateway_cost": {"plugin.yaml": ruleManifest},
		"cmdb":             {"plugin.yaml": programManifest, "ccd-cmdb*": "#!/bin/sh\n"},
		"acme_billing":     {"plugin.yaml": mappingManifest},
	} {
		p := load(writePlugin(t, filepath.Join(t.TempDir(), name), files), name, nil)
		if !p.Valid() || len(p.Hash) != 64 {
			t.Fatalf("%s: got %q, hash %q", name, texts(p.Problems), p.Hash)
		}
	}
}

func TestAQueryCanHaveLineBreaks(t *testing.T) {
	manifest := ruleManifest + "  query: |\n    SELECT 1\n    \tFROM daily_cost\n"
	p := load(writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": manifest}), "nat_gateway_cost", nil)
	if !p.Valid() {
		t.Fatalf("got %q", texts(p.Problems))
	}
}

func TestAManifestWithAControlCharacterKeepsNoText(t *testing.T) {
	manifest := strings.Replace(ruleManifest, "version: 1.0.0", "version: \"1\\e\"", 1)
	p := load(writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": manifest}), "nat_gateway_cost", nil)
	if got := texts(p.Problems); !slices.Equal(got, []string{"version in plugin.yaml has a line break or another control character."}) {
		t.Fatalf("got %q", got)
	}
	if p.Manifest.Description != "" || p.Manifest.Version != "" {
		t.Fatalf("got %+v", p.Manifest)
	}
}

func TestChecksOfTheRuleTypeRun(t *testing.T) {
	dir := writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest})
	check := func(p Plugin) []Problem {
		if p.Manifest.Rule.Kind == 0 {
			t.Fatal("the check got no rule")
		}
		return []Problem{UnknownKey("rule.querry")}
	}
	p := load(dir, "nat_gateway_cost", map[Type]Check{TypeYAMLRule: check})
	if got := texts(p.Problems); !slices.Equal(got, []string{"plugin.yaml has the unknown key rule.querry."}) {
		t.Fatalf("got %q", got)
	}
}

func TestALinkMakesThePluginNotValid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows")
	}
	outside := writePlugin(t, t.TempDir(), map[string]string{"secret.txt": "x"})
	dir := writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest})
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "files", "data")); err != nil {
		t.Fatal(err)
	}
	p := load(dir, "nat_gateway_cost", nil)
	if got := texts(p.Problems); !slices.Equal(got, []string{"files/data is a link. A plugin can contain only regular files."}) {
		t.Fatalf("got %q", got)
	}
}

func TestAFolderWithTooManyFilesIsNotValid(t *testing.T) {
	files := map[string]string{"plugin.yaml": ruleManifest}
	for i := range maxFiles {
		files[filepath.Join("data", strings.Repeat("a", i+1))] = "x"
	}
	p := load(writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), files), "nat_gateway_cost", nil)
	if got := texts(p.Problems); !slices.Equal(got, []string{"The folder has more than 200 files or more than 512 MB."}) {
		t.Fatalf("got %q", got)
	}
}

func TestHashIsTheHashOfThePathsAndFileHashes(t *testing.T) {
	dir := writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest, "sub/b.txt": "b"})
	fileHash := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	text := "plugin.yaml\n" + fileHash(ruleManifest) + "\nsub/b.txt\n" + fileHash("b") + "\n"
	if got := load(dir, "nat_gateway_cost", nil).Hash; got != fileHash(text) {
		t.Fatalf("got %s, want %s", got, fileHash(text))
	}
	writePlugin(t, dir, map[string]string{"sub/b.txt": "c"})
	if got := load(dir, "nat_gateway_cost", nil).Hash; got == fileHash(text) {
		t.Fatal("a change of one byte did not change the hash")
	}
}

func TestScanGivesProblemLinesForItemsThatAreNotPlugins(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, map[string]string{"notes.txt": "x", "empty/readme.md": "x", ".install-123/plugin.yaml": "x"})
	writePlugin(t, filepath.Join(root, "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest})
	folder, err := scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(folder.Plugins) != 1 || !folder.Plugins[0].Valid() {
		t.Fatalf("got %+v", folder.Plugins)
	}
	want := []string{
		"empty is not a plugin. A plugin needs its own folder with a plugin.yaml file.",
		"notes.txt is not a plugin. A plugin needs its own folder with a plugin.yaml file.",
	}
	if got := texts(folder.Problems); !slices.Equal(got, want) || folder.Problems[1].Path != "notes.txt" {
		t.Fatalf("got %q", got)
	}
}

func TestScanGivesAProblemLineForALinkAndAControlCharacter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows")
	}
	root := t.TempDir()
	source := writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest})
	if err := os.Symlink(source, filepath.Join(root, "nat_gateway_cost")); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, filepath.Join(root, "bad\x1bname"), map[string]string{"plugin.yaml": ruleManifest})
	folder, err := scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"An item of the plugin folder has a name with a control character.",
		"nat_gateway_cost is a link. The plugin folder cannot contain links.",
	}
	if got := texts(folder.Problems); len(folder.Plugins) != 0 || !slices.Equal(got, want) || folder.Problems[0].Path != `"bad\x1bname"` {
		t.Fatalf("got %q, %+v", got, folder.Problems)
	}
}

func TestScanOfAMissingFolderHasNoPlugins(t *testing.T) {
	folder, err := scan(filepath.Join(t.TempDir(), "plugins"), nil)
	if err != nil || len(folder.Plugins) != 0 || len(folder.Problems) != 0 {
		t.Fatalf("got %+v, %v", folder, err)
	}
}

func TestAProfileNameMustBeFree(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, filepath.Join(root, "acme_billing"), map[string]string{"plugin.yaml": mappingManifest})
	second := strings.ReplaceAll(mappingManifest, "acme_billing", "acme_copy")
	writePlugin(t, filepath.Join(root, "acme_copy"), map[string]string{"plugin.yaml": strings.Replace(second, "Acme inventory", "ACME INVENTORY", 1)})
	builtIn := strings.ReplaceAll(mappingManifest, "acme_billing", "builtin_name")
	writePlugin(t, filepath.Join(root, "builtin_name"), map[string]string{"plugin.yaml": strings.Replace(builtIn, "Acme inventory", "Generic inventory", 1)})
	folder, err := scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, p := range folder.Plugins {
		got[p.Name] = texts(p.Problems)
	}
	if len(got["acme_billing"]) != 0 ||
		!slices.Equal(got["acme_copy"], []string{"A mapping profile with the name ACME INVENTORY exists."}) ||
		!slices.Equal(got["builtin_name"], []string{"A mapping profile with the name Generic inventory exists."}) {
		t.Fatalf("got %q", got)
	}
}
