// Package storage owns the workspace DuckDB database: access, migrations,
// the daily rollup, and the workspace lock (section 5.2). Other packages do not
// write SQL that changes tables.
package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/duckdb/duckdb-go/v2"
)

// connectionSettings apply to each connection. Values of type TIMESTAMPTZ, for example in Parquet files, then print as
// UTC. The binary links its extensions, so DuckDB must never download one (section 10.2: no other network calls).
var connectionSettings = []string{
	"SET TimeZone = 'UTC'",
	"SET autoinstall_known_extensions = false",
}

// Open opens the DuckDB database file at path, or an in-memory database if path is empty.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	connector, err := duckdb.NewConnector(path, func(execer driver.ExecerContext) error {
		for _, stmt := range connectionSettings {
			if _, err := execer.ExecContext(context.Background(), stmt, nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("open database %q: %w", path, err)
	}
	db := sql.OpenDB(connector)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open database %q: %w", path, err)
	}
	return db, nil
}

// ErrNotFound is the error for an item that does not exist.
var ErrNotFound = errors.New("not found")

// Store is an open workspace: its database, its folder, and its lock.
type Store struct {
	db   *sql.DB
	dir  string
	lock *Lock
	// pseudonymMu makes the calls of Pseudonyms take turns, so that two callers never give one number to two values.
	pseudonymMu sync.Mutex
	// matchMu makes the writes that match resources take turns (section 5.1.10). Two such transactions
	// change the same rows of resource_identity, and DuckDB rejects the second one.
	matchMu sync.Mutex
}

// OpenWorkspace locks the workspace folder dir, opens its database, applies
// the migrations, and writes the built-in mapping profiles. It makes the
// folder if it does not exist. It sets the umask of the process to 077, so all new files of the process are private.
func OpenWorkspace(ctx context.Context, dir string) (*Store, error) {
	privateUmask()
	lock, err := AcquireLock(dir)
	if err != nil {
		return nil, err
	}
	s, err := open(ctx, dir, lock)
	if err != nil {
		_ = lock.Release()
		return nil, err
	}
	return s, nil
}

func open(ctx context.Context, dir string, lock *Lock) (*Store, error) {
	path := filepath.Join(dir, DatabaseFile)
	db, err := Open(ctx, path)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, dir: dir, lock: lock}
	if err := migrate(ctx, db, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.syncBuiltInProfiles(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	// After the first writes, so that the write-ahead log exists too.
	privateFiles(path, path+".wal")
	return s, nil
}

// privateFiles gives the database files the permission 0600, the same as the backups, because they hold the same
// data. Some file systems, for example SMB or exFAT, and files of another user do not accept the change. That
// must not stop the workspace, so a failure is only a warning in the log.
func privateFiles(paths ...string) {
	for _, p := range paths {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cannot make the database file private", "file", p, "error", err)
		}
	}
}

// Close closes the database and releases the workspace lock.
func (s *Store) Close() error {
	err := s.db.Close()
	if s.lock != nil {
		err = errors.Join(err, s.lock.Release())
	}
	return err
}

// DB returns the database for read queries.
func (s *Store) DB() *sql.DB { return s.db }

// Dir returns the workspace folder.
func (s *Store) Dir() string { return s.dir }

// ArchiveDir returns the folder of the import archive.
func (s *Store) ArchiveDir() string { return filepath.Join(s.dir, "archive") }

// NewID returns a random ID of 16 hexadecimal characters.
func NewID() string {
	b := make([]byte, 8)
	// crypto/rand.Read never fails on supported platforms.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// inTx runs fn in one transaction. It commits if fn returns no error. Otherwise it does a rollback.
func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("start transaction: %w", err)
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, rollback(tx))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// inMatchTx runs fn in one transaction, after the other writes that match resources end.
func (s *Store) inMatchTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	s.matchMu.Lock()
	defer s.matchMu.Unlock()
	return s.inTx(ctx, fn)
}

func rollback(tx *sql.Tx) error {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return fmt.Errorf("roll back transaction: %w", err)
	}
	return nil
}

// nullString returns NULL for an empty string.
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
