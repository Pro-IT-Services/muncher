// Package sqlite implements db.Store on an embedded SQLite database.
//
// All writes go through a single connection (SQLite allows one writer at a
// time); reads use a separate pool so they never queue behind writes. WAL mode
// lets readers run while a write is in progress.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pressly/goose/v3"
	msqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"muncher/internal/db"
	"muncher/internal/db/migrations"
	"muncher/internal/db/sqlite/gen"
)

// Store is the SQLite implementation of db.Store.
type Store struct {
	path string
	w    *sql.DB
	r    *sql.DB
	qw   *gen.Queries
	qr   *gen.Queries
}

var _ db.Store = (*Store)(nil)

const pragmas = "_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)" +
	"&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"

// Open opens (creating if needed) the database file at path.
func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("sqlite: empty database path")
	}
	if strings.ContainsRune(path, '?') {
		return nil, errors.New("sqlite: database path must not contain '?'")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("sqlite: create directory: %w", err)
	}

	w, err := sql.Open("sqlite", path+"?"+pragmas+"&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("sqlite: open writer: %w", err)
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)

	r, err := sql.Open("sqlite", path+"?"+pragmas+"&_pragma=query_only(1)")
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("sqlite: open reader: %w", err)
	}
	n := max(4, runtime.NumCPU())
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)

	s := &Store{path: path, w: w, r: r, qw: gen.New(w), qr: gen.New(r)}
	if err := s.Ping(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

func (s *Store) Dialect() string { return db.DriverSQLite }

func (s *Store) Ping(ctx context.Context) error {
	// The writer ping creates the file and switches it to WAL mode.
	if err := s.w.PingContext(ctx); err != nil {
		return fmt.Errorf("sqlite: %w", err)
	}
	if err := s.r.PingContext(ctx); err != nil {
		return fmt.Errorf("sqlite: %w", err)
	}
	return nil
}

func (s *Store) Close() error {
	return errors.Join(s.r.Close(), s.w.Close())
}

func (s *Store) ServerVersion(ctx context.Context) (string, error) {
	var v string
	if err := s.r.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&v); err != nil {
		return "", err
	}
	return "SQLite " + v, nil
}

func (s *Store) SchemaState(ctx context.Context) (db.SchemaState, error) {
	rows, err := s.r.QueryContext(ctx,
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return "", err
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return db.ClassifySchema(names), nil
}

func (s *Store) provider() (*goose.Provider, error) {
	return goose.NewProvider(goose.DialectSQLite3, s.w, migrations.SQLite())
}

func (s *Store) Migrate(ctx context.Context) error {
	p, err := s.provider()
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("sqlite: migrate: %w", err)
	}
	return nil
}

func (s *Store) PendingMigrations(ctx context.Context) (int, error) {
	p, err := s.provider()
	if err != nil {
		return 0, err
	}
	return db.CountPending(ctx, p)
}

// BackupTo writes a consistent copy of the database to dst using VACUUM INTO.
func (s *Store) BackupTo(ctx context.Context, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("sqlite: backup target %s already exists", dst)
	}
	if _, err := s.w.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return err
	}
	// The copy holds password hashes: owner-only, like the database itself.
	return os.Chmod(dst, 0o600)
}

func (s *Store) InTx(ctx context.Context, fn func(db.Repos) error) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	q := s.qw.WithTx(tx)
	if err := fn(repos{w: q, r: q}); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) Settings() db.SettingsRepo { return repos{w: s.qw, r: s.qr}.Settings() }
func (s *Store) Users() db.UserRepo        { return repos{w: s.qw, r: s.qr}.Users() }
func (s *Store) Devices() db.DeviceRepo    { return repos{w: s.qw, r: s.qr}.Devices() }
func (s *Store) Tokens() db.TokenRepo      { return repos{w: s.qw, r: s.qr}.Tokens() }
func (s *Store) Activity() db.ActivityRepo { return repos{w: s.qw, r: s.qr}.Activity() }

// mapErr converts driver errors into db sentinel errors.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return db.ErrNotFound
	}
	var se *msqlite.Error
	if errors.As(err, &se) {
		switch se.Code() {
		case sqlite3.SQLITE_CONSTRAINT_UNIQUE, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:
			return fmt.Errorf("%w: %v", db.ErrConflict, err)
		}
	}
	return err
}
