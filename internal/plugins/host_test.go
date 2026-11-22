package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

func newHost(t *testing.T) (*Host, *storage.Store) {
	t.Helper()
	config := t.TempDir()
	st, err := storage.OpenWorkspace(context.Background(), filepath.Join(config, "default"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(config, nil), st
}

func install(t *testing.T, h *Host, name string, files map[string]string) Plugin {
	t.Helper()
	p, err := h.Install(writePlugin(t, filepath.Join(t.TempDir(), name), files), false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func errorType(err error) string {
	if e, ok := domain.AsError(err); ok {
		return e.Type
	}
	return ""
}

func TestAnInstalledRuleIsOffUntilTheEnable(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	s, err := h.Get(ctx, st, "nat_gateway_cost")
	if err != nil || s.State != StateOff || s.Hash != p.Hash {
		t.Fatalf("got %+v, %v", s, err)
	}
	if _, err := h.Enable(ctx, st, "nat_gateway_cost", strings.Repeat("0", 64)); errorType(err) != "plugin-changed" {
		t.Fatalf("an enable with an old hash gave %v", err)
	}
	if _, err := h.Load(ctx, st, "nat_gateway_cost"); errorType(err) != ProblemOff {
		t.Fatalf("a load of a plugin that is off gave %v", err)
	}
	// The hash can come in capital letters.
	s, err = h.Enable(ctx, st, "nat_gateway_cost", strings.ToUpper(p.Hash))
	if err != nil || s.State != StateOn || s.EnabledAt == nil {
		t.Fatalf("got %+v, %v", s, err)
	}
	rules, err := h.Rules(ctx, st)
	if err != nil || len(rules) != 1 || rules[0].State != StateOn {
		t.Fatalf("got %+v, %v", rules, err)
	}
}

func TestAChangedFileTurnsThePluginOff(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	if _, err := h.Enable(ctx, st, "nat_gateway_cost", p.Hash); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, filepath.Join(h.Dir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest + " "})
	rules, err := h.Rules(ctx, st)
	if err != nil || len(rules) != 1 || rules[0].State != StateChanged || rules[0].Reason != ReasonChanged {
		t.Fatalf("got %+v, %v", rules, err)
	}
	if RuleReason(rules[0]) != RuleReasonChanged {
		t.Fatalf("got the run reason %q", RuleReason(rules[0]))
	}
	rows, err := st.PluginStates(ctx)
	if err != nil || rows["nat_gateway_cost"].Enabled || rows["nat_gateway_cost"].DisabledReason != storage.DisabledChanged {
		t.Fatalf("got %+v, %v", rows, err)
	}
	if _, err := h.Load(ctx, st, "nat_gateway_cost"); !errors.Is(err, ErrChanged) {
		t.Fatalf("a load gave %v", err)
	}
	// A change back to the pinned files does not turn the plugin on again.
	writePlugin(t, filepath.Join(h.Dir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest})
	if s, err := h.Get(ctx, st, "nat_gateway_cost"); err != nil || s.State != StateChanged {
		t.Fatalf("got %+v, %v", s, err)
	}
	s, err := h.Disable(ctx, st, "nat_gateway_cost")
	if err != nil || s.State != StateOff || s.Reason != "" {
		t.Fatalf("got %+v, %v", s, err)
	}
	if rules, err := h.Rules(ctx, st); err != nil || rules[0].State != StateOff || RuleReason(rules[0]) != RuleReasonOff {
		t.Fatalf("got %+v, %v", rules, err)
	}
}

func TestAListDuringAnEnableKeepsThePluginOn(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	hash := p.Hash
	for i := range 30 {
		if _, err := h.Enable(ctx, st, "nat_gateway_cost", hash); err != nil {
			t.Fatal(err)
		}
		writePlugin(t, filepath.Join(h.Dir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest + strings.Repeat(" ", i+1)})
		folder, err := h.Scan()
		if err != nil {
			t.Fatal(err)
		}
		hash = folder.Plugins[0].Hash
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				if _, _, err := h.List(ctx, st); err != nil {
					t.Error(err)
				}
			})
		}
		if _, err := h.Enable(ctx, st, "nat_gateway_cost", hash); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if s, err := h.Get(ctx, st, "nat_gateway_cost"); err != nil || s.State != StateOn {
			t.Fatalf("run %d: got %s, %v", i, s.State, err)
		}
	}
}

func TestRulesToReadScansOnlyAfterAChangeOfTheFolder(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	rules, err := h.RulesToRead(ctx, st)
	if err != nil || len(rules) != 1 || rules[0].State != StateOff || rules[0].Hash != p.Hash {
		t.Fatalf("got %+v, %v", rules, err)
	}
	if rules, err = h.RulesToRead(ctx, st); err != nil || len(rules) != 1 || rules[0].State != StateOff {
		t.Fatalf("got %+v, %v", rules, err)
	}
	if _, err := h.Enable(ctx, st, "nat_gateway_cost", p.Hash); err != nil {
		t.Fatal(err)
	}
	if rules, err = h.RulesToRead(ctx, st); err != nil || rules[0].State != StateOn {
		t.Fatalf("the read after the enable: got %+v, %v", rules, err)
	}

	// A change with the same size and the same time is not seen. The run scans and finds it.
	manifest := filepath.Join(h.Dir(), "nat_gateway_cost", "plugin.yaml")
	info, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(ruleManifest, "1.0.0", "1.0.1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(manifest, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if rules, err = h.RulesToRead(ctx, st); err != nil || rules[0].Hash != p.Hash || rules[0].State != StateOn {
		t.Fatalf("a read with no change of the stamp: got %+v, %v", rules, err)
	}
	if err := os.Chtimes(manifest, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if rules, err = h.RulesToRead(ctx, st); err != nil || rules[0].Hash == p.Hash || rules[0].State != StateChanged {
		t.Fatalf("a read after a change of the time: got %+v, %v", rules, err)
	}
}

func TestReplaceTurnsAnEnabledPluginToChanged(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	if _, err := h.Enable(ctx, st, "nat_gateway_cost", p.Hash); err != nil {
		t.Fatal(err)
	}
	newer := writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": strings.Replace(ruleManifest, "1.0.0", "1.1.0", 1)})
	if _, err := h.Install(newer, false); errorType(err) != "plugin-exists" {
		t.Fatalf("an install of an installed name gave %v", err)
	}
	if _, err := h.Install(newer, true); err != nil {
		t.Fatal(err)
	}
	s, err := h.Get(ctx, st, "nat_gateway_cost")
	if err != nil || s.State != StateChanged || s.Manifest.Version != "1.1.0" {
		t.Fatalf("got %+v, %v", s, err)
	}
	assertNoTemporaryFolders(t, h.Dir())
}

func assertNoTemporaryFolders(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("the plugin folder has %s", e.Name())
		}
	}
}

func TestAnInstallWithAProblemLeavesNoFolder(t *testing.T) {
	h, _ := newHost(t)
	bad := writePlugin(t, filepath.Join(t.TempDir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest + "querry: x\n"})
	_, err := h.Install(bad, false)
	var problems *ProblemsError
	if !errors.As(err, &problems) || problems.Problems[0].Text != "plugin.yaml has the unknown key querry." {
		t.Fatalf("got %v", err)
	}
	entries, err := os.ReadDir(h.Dir())
	if err != nil || len(entries) != 0 {
		t.Fatalf("the plugin folder has %v, %v", entries, err)
	}
}

func TestAnInstallOfAManifestFileMakesTheFolder(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	file := filepath.Join(t.TempDir(), "rule.yaml")
	if err := os.WriteFile(file, []byte(ruleManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := h.Install(file, false)
	if err != nil || p.Name != "nat_gateway_cost" {
		t.Fatalf("got %+v, %v", p, err)
	}
	if s, err := h.Get(ctx, st, "nat_gateway_cost"); err != nil || s.State != StateOff {
		t.Fatalf("got %+v, %v", s, err)
	}
	program := filepath.Join(t.TempDir(), "cmdb.yaml")
	if err := os.WriteFile(program, []byte(programManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = h.Install(program, false)
	var problems *ProblemsError
	if !errors.As(err, &problems) || problems.Problems[0].Text != "A connection program needs its own folder with plugin.yaml and its executable." {
		t.Fatalf("a program from one file gave %v", err)
	}
	assertNoTemporaryFolders(t, h.Dir())
}

func TestAMappingPluginWritesAReadOnlyProfile(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	install(t, h, "acme_billing", map[string]string{"plugin.yaml": mappingManifest})
	if _, err := h.Enable(ctx, st, "acme_billing", ""); errorType(err) != "plugin-no-enable" {
		t.Fatalf("an enable of a mapping gave %v", err)
	}
	s, err := h.Get(ctx, st, "acme_billing")
	if err != nil || s.State != StateOn {
		t.Fatalf("got %+v, %v", s, err)
	}
	profile, err := st.GetProfile(ctx, "custom.acme_billing")
	if err != nil || profile.Plugin != "acme_billing" || profile.Name != "Acme inventory" || profile.BuiltIn {
		t.Fatalf("got %+v, %v", profile, err)
	}
	if _, err := st.UpdateProfile(ctx, profile.ID, mappings.Profile{Name: "Other", Mapping: profile.Mapping}); errorType(err) != "profile-from-plugin" {
		t.Fatalf("a change gave %v", err)
	}
	if err := st.DeleteProfile(ctx, profile.ID); errorType(err) != "profile-from-plugin" {
		t.Fatalf("a delete gave %v", err)
	}
	if _, err := st.CreateProfile(ctx, mappings.Profile{Name: "acme INVENTORY", Mapping: profile.Mapping}); err == nil {
		t.Fatal("a user profile got the name of a plugin profile")
	}
	removed, err := h.Remove(ctx, st, "acme_billing")
	if err != nil || removed.Status.Manifest.Type != TypeMapping {
		t.Fatalf("got %+v, %v", removed, err)
	}
	if _, err := st.GetProfile(ctx, "custom.acme_billing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("the profile stays after the removal: %v", err)
	}
}

func TestAUserProfileNameMakesAMappingPluginNotValid(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	builtIns, err := mappings.BuiltIns()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProfile(ctx, mappings.Profile{Name: "Acme inventory", Mapping: builtIns[0].Profile.Mapping}); err != nil {
		t.Fatal(err)
	}
	install(t, h, "acme_billing", map[string]string{"plugin.yaml": mappingManifest})
	s, err := h.Get(ctx, st, "acme_billing")
	if err != nil || s.State != StateInvalid || s.Reason != "A mapping profile with the name Acme inventory exists." || s.Hash != "" {
		t.Fatalf("got %+v, %v", s, err)
	}
	if _, err := st.GetProfile(ctx, "custom.acme_billing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("an invalid plugin wrote its profile: %v", err)
	}
}

func TestProgramsScanOnlyAfterAChangeOfTheFolderAndLoadAlwaysScans(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "cmdb", map[string]string{"plugin.yaml": programManifest, "ccd-cmdb*": "#!/bin/sh\n"})
	if _, err := h.Enable(ctx, st, "cmdb", p.Hash); err != nil {
		t.Fatal(err)
	}
	if programs, err := h.Programs(ctx, st); err != nil || len(programs) != 1 || programs[0].State != StateOn {
		t.Fatalf("got %+v, %v", programs, err)
	}

	// A change with the same size and the same time is not seen by a read. Load scans and finds it.
	manifest := filepath.Join(h.Dir(), "cmdb", "plugin.yaml")
	info, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(programManifest, "1.0.0", "1.0.1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(manifest, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if programs, err := h.Programs(ctx, st); err != nil || programs[0].Hash != p.Hash || programs[0].State != StateOn {
		t.Fatalf("a read with no change of the stamp: got %+v, %v", programs, err)
	}
	if _, err := h.Load(ctx, st, "cmdb"); !errors.Is(err, ErrChanged) {
		t.Fatalf("the load after the change: got %v, want ErrChanged", err)
	}
	if programs, err := h.Programs(ctx, st); err != nil || programs[0].State != StateChanged {
		t.Fatalf("the read after the load: got %+v, %v", programs, err)
	}

	// A change of the time is seen by a read at once.
	changed, err := h.Get(ctx, st, "cmdb")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Enable(ctx, st, "cmdb", changed.Hash); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(programManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(manifest, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if list, err := h.Programs(ctx, st); err != nil || list[0].State != StateChanged {
		t.Fatalf("a read after a change of the time: got %+v, %v", list, err)
	}
}

func TestLoadToReadUsesTheLastScan(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "cmdb", map[string]string{"plugin.yaml": programManifest, "ccd-cmdb*": "#!/bin/sh\n"})
	if err := h.LoadToRead(ctx, st, "cmdb"); !isType(err, ProblemOff) {
		t.Fatalf("a plugin that is off: got %v", err)
	}
	if err := h.LoadToRead(ctx, st, "other"); !isType(err, ProblemNotFound) {
		t.Fatalf("an unknown plugin: got %v", err)
	}
	if _, err := h.Enable(ctx, st, "cmdb", p.Hash); err != nil {
		t.Fatal(err)
	}
	if err := h.LoadToRead(ctx, st, "cmdb"); err != nil {
		t.Fatalf("a plugin that is on: got %v", err)
	}

	// A change with the same size and the same time is not seen until Load scans.
	manifest := filepath.Join(h.Dir(), "cmdb", "plugin.yaml")
	info, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(programManifest, "1.0.0", "1.0.1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(manifest, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := h.LoadToRead(ctx, st, "cmdb"); err != nil {
		t.Fatalf("a read with no change of the stamp: got %v", err)
	}
	if _, err := h.Load(ctx, st, "cmdb"); !errors.Is(err, ErrChanged) {
		t.Fatalf("the load after the change: got %v, want ErrChanged", err)
	}
	if err := h.LoadToRead(ctx, st, "cmdb"); !errors.Is(err, ErrChanged) {
		t.Fatalf("the read after the load: got %v, want ErrChanged", err)
	}
}

func isType(err error, problem string) bool {
	e, ok := domain.AsError(err)
	return ok && e.Type == problem
}

func TestRemoveOfAProgramDeletesItsConnections(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "cmdb", map[string]string{"plugin.yaml": programManifest, "ccd-cmdb*": "#!/bin/sh\n"})
	if _, err := h.Enable(ctx, st, "cmdb", p.Hash); err != nil {
		t.Fatal(err)
	}
	if programs, err := h.Programs(ctx, st); err != nil || len(programs) != 1 || programs[0].State != StateOn {
		t.Fatalf("got %+v, %v", programs, err)
	}
	for i, connector := range []string{"custom.cmdb", "custom.cmdb", "prometheus"} {
		c := storage.Connection{ID: storage.NewID(), Connector: connector, Name: "c" + string(rune('0'+i)), Config: json.RawMessage(`{}`), IntervalHours: 24, CreatedAt: time.Now()}
		if err := st.CreateConnection(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := h.Remove(ctx, st, "cmdb")
	if err != nil || removed.DeletedConnections != 2 {
		t.Fatalf("got %+v, %v", removed, err)
	}
	left, err := st.ListConnections(ctx, false)
	if err != nil || len(left) != 1 || left[0].Connector != "prometheus" {
		t.Fatalf("got %+v, %v", left, err)
	}
	if rows, err := st.PluginStates(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("got %+v, %v", rows, err)
	}
	if _, err := h.Get(ctx, st, "cmdb"); errorType(err) != "plugin-not-found" {
		t.Fatalf("got %v", err)
	}
	if _, err := h.Remove(ctx, st, "cmdb"); errorType(err) != "plugin-not-found" {
		t.Fatalf("a second removal gave %v", err)
	}
	assertNoTemporaryFolders(t, h.Dir())
}

func TestRemoveOfARuleKeepsItsSettings(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	if _, err := h.Enable(ctx, st, "nat_gateway_cost", p.Hash); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSettings(ctx, map[string]any{"rules": map[string]any{"custom.nat_gateway_cost": map[string]any{"min_daily_cost": 5}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Remove(ctx, st, "nat_gateway_cost"); err != nil {
		t.Fatal(err)
	}
	settings, err := st.Settings(ctx)
	if err != nil || !strings.Contains(string(settings["rules"]), "custom.nat_gateway_cost") {
		t.Fatalf("got %s, %v", settings["rules"], err)
	}
	install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	if s, err := h.Get(ctx, st, "nat_gateway_cost"); err != nil || s.State != StateOff {
		t.Fatalf("a new install is not off: %+v, %v", s, err)
	}
}

func TestAnotherWorkspaceDeletesTheRowsOfARemovedPluginAtItsNextScan(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	p := install(t, h, "nat_gateway_cost", map[string]string{"plugin.yaml": ruleManifest})
	other, err := storage.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if _, err := h.Enable(ctx, other, "nat_gateway_cost", p.Hash); err != nil {
		t.Fatal(err)
	}
	if s, err := h.Get(ctx, st, "nat_gateway_cost"); err != nil || s.State != StateOff {
		t.Fatalf("the trust state is not for each workspace: %+v, %v", s, err)
	}
	if _, err := h.Remove(ctx, st, "nat_gateway_cost"); err != nil {
		t.Fatal(err)
	}
	if rows, err := other.PluginStates(ctx); err != nil || len(rows) != 1 {
		t.Fatalf("got %+v, %v", rows, err)
	}
	if _, _, err := h.List(ctx, other); err != nil {
		t.Fatal(err)
	}
	if rows, err := other.PluginStates(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("got %+v, %v", rows, err)
	}
}

func TestAnInvalidPluginCannotBeEnabled(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	writePlugin(t, filepath.Join(h.Dir(), "nat_gateway_cost"), map[string]string{"plugin.yaml": ruleManifest + "querry: x\n"})
	if _, err := h.Enable(ctx, st, "nat_gateway_cost", ""); errorType(err) != "plugin-invalid" {
		t.Fatalf("got %v", err)
	}
	if rules, err := h.Rules(ctx, st); err != nil || len(rules) != 0 {
		t.Fatalf("got %+v, %v", rules, err)
	}
}
