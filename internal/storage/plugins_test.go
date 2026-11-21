package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Migration 11 adds plugin_state and mapping_profile.plugin to a workspace of milestone 8 and keeps its profiles.
func TestPluginsMigrationKeepsTheProfilesOfAnM8Workspace(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), DatabaseFile)
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	all, err := migrations()
	if err != nil || len(all) < 11 {
		t.Fatalf("got %d migrations, %v", len(all), err)
	}
	if err := runMigrations(ctx, db, path, all[:10]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO mapping_profile VALUES ('p1', 'My export', 2, FALSE, 'name: My export')"); err != nil {
		t.Fatal(err)
	}
	if err := runMigrations(ctx, db, path, all); err != nil {
		t.Fatal(err)
	}
	var got string
	err = db.QueryRowContext(ctx, "SELECT id || ' ' || name || ' ' || version || ' ' || COALESCE(plugin, 'none') FROM mapping_profile").Scan(&got)
	if err != nil || got != "p1 My export 2 none" {
		t.Fatalf("got %q, %v", got, err)
	}
	var rows int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM plugin_state").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("got %d rows, %v", rows, err)
	}
}

func TestPluginsIsAReservedWorkspaceName(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"plugins", "Plugins"} {
		if _, err := CreateWorkspace(root, name); err == nil || err.Error() != "plugins is a reserved name. Use another name." {
			t.Fatalf("create %s gave %v", name, err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, PluginFolder), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateWorkspace(root, "team"); err != nil {
		t.Fatal(err)
	}
	names, err := ListWorkspaces(root)
	if err != nil || !slices.Equal(names, []string{"team"}) {
		t.Fatalf("got %q, %v", names, err)
	}
}
