package storage

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenRunsQueries(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "ccd.duckdb"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var n int
	if err := db.QueryRowContext(ctx, "SELECT 42").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 42 {
		t.Fatalf("got %d, want 42", n)
	}
}

func TestOpenKeepsDecimalsExact(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var s string
	q := "SELECT CAST(CAST('0.1' AS DECIMAL(38, 10)) + CAST('0.2' AS DECIMAL(38, 10)) AS VARCHAR)"
	if err := db.QueryRowContext(ctx, q).Scan(&s); err != nil {
		t.Fatal(err)
	}
	if s != "0.3000000000" {
		t.Fatalf("got %s, want 0.3000000000", s)
	}
}
