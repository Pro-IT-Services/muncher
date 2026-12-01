// Package postgres implements db.Store on PostgreSQL.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"muncher/internal/db"
	"muncher/internal/db/migrations"
	"muncher/internal/db/postgres/gen"
)

// MinServerVersionNum is the oldest supported PostgreSQL (server_version_num).
const MinServerVersionNum = 150000

// Store is the PostgreSQL implementation of db.Store.
type Store struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

var _ db.Store = (*Store)(nil)

// Open connects using a pgx connection string (URL or key=value form).
func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres: invalid connection settings: %w", err)
	}
	return OpenConfig(ctx, cfg)
}

// OpenConfig connects using an already parsed pool configuration.
func OpenConfig(ctx context.Context, cfg *pgxpool.Config) (*Store, error) {
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	s := &Store{pool: pool, q: gen.New(pool)}
	if err := s.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Dialect() string { return db.DriverPostgres }

func (s *Store) Ping(ctx context.Context) error {
	if err := s.pool.Ping(ctx); err != nil {
		return fmt.Errorf("postgres: %w", err)
	}
	return nil
}

func (s *Store) Close() error {
	s.pool.Close()
	return nil
}

func (s *Store) ServerVersion(ctx context.Context) (string, error) {
	var v string
	if err := s.pool.QueryRow(ctx, "SHOW server_version").Scan(&v); err != nil {
		return "", err
	}
	return "PostgreSQL " + v, nil
}

// ServerVersionNum returns server_version_num, for example 170012.
func (s *Store) ServerVersionNum(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&n)
	return n, err
}

// CanCreateTables reports whether the connected role may create tables in the
// current schema.
func (s *Store) CanCreateTables(ctx context.Context) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, "SELECT has_schema_privilege(current_schema(), 'CREATE')").Scan(&ok)
	return ok, err
}

func (s *Store) SchemaState(ctx context.Context) (db.SchemaState, error) {
	rows, err := s.pool.Query(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
	if err != nil {
		return "", err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	return db.ClassifySchema(names), nil
}

func (s *Store) withProvider(fn func(*goose.Provider) error) error {
	sqlDB := stdlib.OpenDBFromPool(s.pool)
	defer sqlDB.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Postgres())
	if err != nil {
		return err
	}
	return fn(p)
}

func (s *Store) Migrate(ctx context.Context) error {
	return s.withProvider(func(p *goose.Provider) error {
		if _, err := p.Up(ctx); err != nil {
			return fmt.Errorf("postgres: migrate: %w", err)
		}
		return nil
	})
}

func (s *Store) PendingMigrations(ctx context.Context) (int, error) {
	var n int
	err := s.withProvider(func(p *goose.Provider) error {
		var err error
		n, err = db.CountPending(ctx, p)
		return err
	})
	return n, err
}

func (s *Store) InTx(ctx context.Context, fn func(db.Repos) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	if err := fn(repos{q: s.q.WithTx(tx)}); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Settings() db.SettingsRepo { return repos{q: s.q}.Settings() }
func (s *Store) Users() db.UserRepo        { return repos{q: s.q}.Users() }
func (s *Store) Devices() db.DeviceRepo    { return repos{q: s.q}.Devices() }
func (s *Store) Tokens() db.TokenRepo      { return repos{q: s.q}.Tokens() }
func (s *Store) Activity() db.ActivityRepo { return repos{q: s.q}.Activity() }

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, sql.ErrNoRows) {
		return db.ErrNotFound
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" { // unique_violation
		return fmt.Errorf("%w: %v", db.ErrConflict, err)
	}
	return err
}
