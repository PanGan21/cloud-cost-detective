package storage

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestPseudonymsAtTheSameTimeStayUnique(t *testing.T) {
	ctx := context.Background()
	s, err := OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			values := []string{"shared", fmt.Sprintf("only-%d", g), fmt.Sprintf("only-%d", (g+1)%8)}
			if _, err := s.Pseudonyms(ctx, PseudonymAccount, values, true); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	table, err := s.PseudonymTable(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reals := map[string]bool{}
	for _, real := range table {
		if reals[real] {
			t.Fatalf("the value %s has two pseudonyms", real)
		}
		reals[real] = true
	}
	if len(table) != 9 {
		t.Fatalf("got %d pseudonyms, want 9: %v", len(table), table)
	}
}

// TestMigrationRemovesDuplicatePseudonyms checks the migration of a workspace
// that two exports at the same time gave duplicate pseudonyms.
func TestMigrationRemovesDuplicatePseudonyms(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ccd.duckdb")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	all, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := runMigrations(ctx, db, path, all[:6]); err != nil {
		t.Fatal(err)
	}
	for _, row := range [][2]string{{"a", "account-1"}, {"b", "account-2"}, {"c", "account-2"}, {"a", "account-3"}} {
		if _, err := db.ExecContext(ctx, "INSERT INTO pseudonym VALUES ('account', ?, ?)", row[0], row[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := runMigrations(ctx, db, path, all); err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	table, err := s.PseudonymTable(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"account-1": "a", "account-2": "b", "account-3": "c"}
	if fmt.Sprint(table) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", table, want)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO pseudonym VALUES ('account', 'd', 'account-1')"); err == nil {
		t.Fatal("the table accepts a second value for account-1")
	}
	got, err := s.Pseudonyms(ctx, PseudonymAccount, []string{"d"}, true)
	if err != nil || got["d"] != "account-4" {
		t.Fatalf("got %v, %v", got, err)
	}
}
