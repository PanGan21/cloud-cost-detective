package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestSecondOpenOfAWorkspaceIsLocked(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenWorkspace(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWorkspace(context.Background(), dir); !errors.Is(err, ErrLocked) {
		t.Fatalf("got %v, want ErrLocked", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenWorkspace(context.Background(), dir)
	if err != nil {
		t.Fatalf("open after close: %v", err)
	}
	_ = s.Close()
}

func TestNewWorkspaceDatabaseIsPrivateAndHasNoBackups(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenWorkspace(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	info, err := os.Stat(filepath.Join(dir, DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("got permission %v, want 0600", info.Mode().Perm())
	}
	if backups, _ := filepath.Glob(filepath.Join(dir, DatabaseFile+".v*.bak")); len(backups) > 0 {
		t.Fatalf("a new workspace got the backups %v", backups)
	}
}

func TestServerInfoIsPrivate(t *testing.T) {
	dir := t.TempDir()
	want := ServerInfo{PID: 42, Host: "127.0.0.1", Port: 8740, Token: "secret"}
	if err := WriteServerInfo(dir, want); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, ServerFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("got permission %v, want 0600", info.Mode().Perm())
	}
	got, err := ReadServerInfo(dir)
	if err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := RemoveServerInfo(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadServerInfo(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v after the deletion", err)
	}
}

func TestMigrationWritesABackupOfAnExistingDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), DatabaseFile)
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	first := []migration{
		{version: 1, name: "0001_a.sql", sql: "CREATE TABLE a (x INTEGER)"},
		{version: 2, name: "0002_b.sql", sql: "CREATE TABLE b (x INTEGER)"},
	}
	if err := runMigrations(ctx, db, path, first); err != nil {
		t.Fatal(err)
	}
	if backups, _ := filepath.Glob(path + ".v*.bak"); len(backups) > 0 {
		t.Fatalf("a new database got the backups %v", backups)
	}
	both := append(first, migration{version: 3, name: "0003_c.sql", sql: "CREATE TABLE c (x INTEGER)"})
	if err := runMigrations(ctx, db, path, both); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".v2.bak"); err != nil {
		t.Fatalf("no backup before migration 3: %v", err)
	}
	if err := runMigrations(ctx, db, path, first); err == nil {
		t.Fatal("an older executable opened a newer schema")
	}
}

func TestEmbeddedMigrationsAreNumbered(t *testing.T) {
	all, err := migrations()
	if err != nil || len(all) == 0 || all[0].version != 1 {
		t.Fatalf("got %+v, %v", all, err)
	}
}

func TestWorkspaceFolders(t *testing.T) {
	root := t.TempDir()
	if name, err := CurrentWorkspace(root); err != nil || name != DefaultWorkspace {
		t.Fatalf("got %q, %v", name, err)
	}
	if _, err := CreateWorkspace(root, "../evil"); err == nil {
		t.Fatal("a name with a path was accepted")
	}
	if _, err := CreateWorkspace(root, "team"); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateWorkspace(root, "team"); err == nil {
		t.Fatal("a second workspace with the same name was made")
	}
	if err := UseWorkspace(root, "team"); err != nil {
		t.Fatal(err)
	}
	if name, _ := CurrentWorkspace(root); name != "team" {
		t.Fatalf("got %q", name)
	}
	s, err := OpenWorkspace(context.Background(), filepath.Join(root, "team"))
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteWorkspace(root, "team", func([]string, error) error { return nil }); !errors.Is(err, ErrLocked) {
		t.Fatalf("delete of an open workspace: got %v", err)
	}
	_ = s.Close()
	if err := DeleteWorkspace(root, "team", func([]string, error) error { return nil }); err != nil {
		t.Fatal(err)
	}
	names, err := ListWorkspaces(root)
	if err != nil || len(names) != 0 {
		t.Fatalf("got %v, %v", names, err)
	}
	if name, _ := CurrentWorkspace(root); name != DefaultWorkspace {
		t.Fatalf("got current %q after the deletion", name)
	}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func testImport(id string) Import {
	m := domain.Mapping{SourceTimeZone: "UTC"}
	return Import{
		ID: id, SourceName: "a.csv", Fingerprint: "f-" + id, InputMethod: domain.InputUpload, Mapping: &m,
		CreatedAt: time.Now().UTC(), Files: []SourceFile{}, Columns: []SourceColumn{}, PreviewRows: [][]string{},
	}
}

func TestCleanupDeletesOldUnfinishedImports(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.CreateImport(ctx, testImport("old")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.ImportArchiveDir("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	ids, err := s.CleanupStaleImports(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(ids) != 0 {
		t.Fatalf("a new import was deleted: %v, %v", ids, err)
	}
	ids, err = s.CleanupStaleImports(ctx, time.Now().Add(time.Hour))
	if err != nil || len(ids) != 1 {
		t.Fatalf("got %v, %v", ids, err)
	}
	if _, err := s.GetImport(ctx, "old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(s.ImportArchiveDir("old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the archive of the old import still exists")
	}
}

func TestInterruptedWorkFailsAtStart(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.CreateImport(ctx, testImport("i1")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetImportMapping(ctx, "i1", domain.Mapping{SourceTimeZone: "UTC"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishValidation(ctx, "i1", ValidationResult{}); err != nil {
		t.Fatal(err)
	}
	if err := s.StartCommit(ctx, "i1"); err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "j1", Kind: domain.JobImportCommit, Status: domain.JobRunning, Message: "Writing", CreatedAt: time.Now().UTC()}
	if err := s.SaveJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := s.FailInterruptedJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.FailInterruptedImports(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetJob(ctx, "j1")
	if err != nil || got.Status != domain.JobFailed || got.Error == nil || got.FinishedAt == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	imp, err := s.GetImport(ctx, "i1")
	if err != nil || imp.State != domain.ImportFailed {
		t.Fatalf("got %+v, %v", imp.State, err)
	}
}

func TestImportStateChangesAreChecked(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.CreateImport(ctx, testImport("i1")); err != nil {
		t.Fatal(err)
	}
	err := s.StartCommit(ctx, "i1")
	if e, ok := domain.AsError(err); !ok || e.Kind != domain.KindConflict {
		t.Fatalf("commit of a received import: got %v", err)
	}
	if err := s.CancelImport(ctx, "i1", "test"); err != nil {
		t.Fatal(err)
	}
	events, err := s.ImportEvents(ctx, "i1")
	if err != nil || len(events) != 2 || events[1].ToState != domain.ImportCancelled || events[1].FromState != domain.ImportReceived {
		t.Fatalf("got %+v, %v", events, err)
	}
	if _, found, err := s.FindImportByFingerprint(ctx, "f-i1"); err != nil || found {
		t.Fatalf("a cancelled import blocks a new import of the file: %v %v", found, err)
	}
}

// Migration 3 adds columns to tables that a workspace of schema 2 already fills.
func TestReviewMigrationKeepsTheRowsOfSchema2(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), DatabaseFile)
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	all, err := migrations()
	if err != nil || len(all) < 3 {
		t.Fatalf("got %d migrations, %v", len(all), err)
	}
	if err := runMigrations(ctx, db, path, all[:2]); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO evidence_item VALUES ('anomaly.a.0123456789abcdef', 'E1', 0, 'Cost', '{"text": "x"}', NULL, NULL)`,
		`INSERT INTO suppression VALUES ('s1', 'anomaly.a', '{}', '{}', 'expected', TIMESTAMP '2026-10-01 09:00:00', NULL, 'anomaly.a.0123456789abcdef')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := runMigrations(ctx, db, path, all); err != nil {
		t.Fatal(err)
	}
	var label string
	var total sql.NullBool
	if err := db.QueryRowContext(ctx, "SELECT label, value_is_total FROM evidence_item").Scan(&label, &total); err != nil {
		t.Fatal(err)
	}
	if label != "Cost" || (total.Valid && total.Bool) {
		t.Errorf("got evidence %q with value_is_total %+v, want Cost with false or NULL", label, total)
	}
	var id string
	var deleted, reopened sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT id, CAST(deleted_at AS VARCHAR), CAST(reopened_keys AS VARCHAR) FROM suppression").
		Scan(&id, &deleted, &reopened); err != nil {
		t.Fatal(err)
	}
	if id != "s1" || deleted.Valid || reopened.Valid {
		t.Errorf("got suppression %s with deleted_at %+v and reopened_keys %+v, want a suppression that is not deleted", id, deleted, reopened)
	}
	var indexes int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM duckdb_indexes() WHERE index_name = 'evidence_item_finding_idx'").Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes != 1 {
		t.Errorf("got %d evidence indexes, want 1", indexes)
	}
}

func TestDeleteWorkspaceGivesAllConnectionIDs(t *testing.T) {
	root := t.TempDir()
	dir, err := CreateWorkspace(root, "team")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, id := range []string{"aaaa", "bbbb"} {
		if err := s.CreateConnection(ctx, Connection{ID: id, Connector: "prometheus", Name: id, Config: []byte(`{}`), CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteConnection(ctx, "bbbb", now); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := DeleteWorkspace(root, "team", func(ids []string, err error) error { got = ids; return err }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "aaaa,bbbb" {
		t.Fatalf("got %v", got)
	}
}

func TestDeleteWorkspaceWithADatabaseThatCannotBeRead(t *testing.T) {
	root := t.TempDir()
	dir, err := CreateWorkspace(root, "team")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DatabaseFile), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	var readErr error
	if err := DeleteWorkspace(root, "team", func(ids []string, err error) error { readErr = err; return nil }); err != nil {
		t.Fatal(err)
	}
	if readErr == nil {
		t.Fatal("forget got no read error")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folder stayed: %v", err)
	}
}

// TestWriteAheadLogStaysPrivate checks the log that DuckDB makes again after a checkpoint (section 5.2).
func TestWriteAheadLogStaysPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file permissions")
	}
	dir := t.TempDir()
	s, err := OpenWorkspace(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	for _, q := range []string{"CREATE TABLE perm_test (n INTEGER)", "CHECKPOINT", "INSERT INTO perm_test VALUES (1)"} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(filepath.Join(dir, DatabaseFile+".wal"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("got permission %v, want 0600", info.Mode().Perm())
	}
}
