package storage

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migration struct {
	version int
	name    string
	sql     string
}

// migrations returns the embedded migrations in version order. Each file name
// starts with its version number, for example 0001_billing.sql.
func migrations() ([]migration, error) {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	out := make([]migration, 0, len(entries))
	for i, e := range entries {
		number, _, _ := strings.Cut(e.Name(), "_")
		version, err := strconv.Atoi(number)
		if err != nil || version != i+1 {
			return nil, fmt.Errorf("migration %s: the name must start with the number %04d", e.Name(), i+1)
		}
		data, err := migrationFiles.ReadFile(path.Join("migrations", e.Name()))
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		out = append(out, migration{version: version, name: e.Name(), sql: string(data)})
	}
	return out, nil
}

// migrate applies the migrations that the database does not have yet. Before
// each migration of an existing database, it writes a backup copy of the file.
// A new database has no data, so it gets no backup.
func migrate(ctx context.Context, db *sql.DB, dbPath string) error {
	all, err := migrations()
	if err != nil {
		return err
	}
	return runMigrations(ctx, db, dbPath, all)
}

func runMigrations(ctx context.Context, db *sql.DB, dbPath string, all []migration) error {
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migration (version INTEGER NOT NULL, applied_at TIMESTAMP NOT NULL)"); err != nil {
		return fmt.Errorf("prepare migrations: %w", err)
	}
	var current int
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migration").Scan(&current); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if current > len(all) {
		return fmt.Errorf("the workspace has schema version %d, but this ccd knows only version %d: install a newer ccd", current, len(all))
	}
	existing := current > 0
	for _, m := range all[current:] {
		if existing && dbPath != "" {
			if err := backup(ctx, db, dbPath, current); err != nil {
				return err
			}
		}
		if err := apply(ctx, db, m); err != nil {
			return err
		}
		current = m.version
	}
	return nil
}

func apply(ctx context.Context, db *sql.DB, m migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("apply migration %s: %w", m.name, err)
	}
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply migration %s: %w", m.name, err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migration VALUES (?, ?)", m.version, time.Now().UTC()); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply migration %s: %w", m.name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("apply migration %s: %w", m.name, err)
	}
	return nil
}

// backup writes all data to the database file and copies the file to
// <file>.v<version>.bak.
func backup(ctx context.Context, db *sql.DB, dbPath string, version int) error {
	if _, err := db.ExecContext(ctx, "CHECKPOINT"); err != nil {
		return fmt.Errorf("back up the database before migration: %w", err)
	}
	dst := fmt.Sprintf("%s.v%d.bak", dbPath, version)
	if err := copyFile(dbPath, dst); err != nil {
		return fmt.Errorf("back up the database before migration: %w", err)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
