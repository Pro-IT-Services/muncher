// Package pgtest creates throwaway PostgreSQL databases for tests.
//
// Tests need MUNCHER_TEST_PG_DSN: a connection string for a role that may
// create databases. Without it tests are skipped locally; in CI (CI set) a
// missing variable fails the test so PostgreSQL coverage cannot silently vanish.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"muncher/internal/db/postgres"
)

// AdminDSN returns the admin connection string or skips the test.
func AdminDSN(t testing.TB) string {
	t.Helper()
	dsn := os.Getenv("MUNCHER_TEST_PG_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("MUNCHER_TEST_PG_DSN must be set in CI")
		}
		t.Skip("MUNCHER_TEST_PG_DSN not set")
	}
	return dsn
}

// CreateDB creates an empty database, dropped when the test ends, and returns
// a pool configuration pointing at it.
func CreateDB(t testing.TB) *pgxpool.Config {
	t.Helper()
	admin := AdminDSN(t)
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "muncher_test_" + hex.EncodeToString(b)

	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		conn.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		conn.Close(ctx)
	})
	cfg, err := pgxpool.ParseConfig(admin)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	return cfg
}

// OpenTemp creates a database and opens a Store on it.
func OpenTemp(t testing.TB) *postgres.Store {
	t.Helper()
	cfg := CreateDB(t)
	s, err := postgres.OpenConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
