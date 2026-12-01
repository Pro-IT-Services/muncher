// Package migrations embeds the SQL migrations for both database dialects.
package migrations

import (
	"embed"
	"io/fs"
)

//go:embed sqlite/*.sql
var sqliteFS embed.FS

//go:embed postgres/*.sql
var postgresFS embed.FS

// SQLite returns the SQLite migrations rooted at the migration files.
func SQLite() fs.FS { return mustSub(sqliteFS, "sqlite") }

// Postgres returns the PostgreSQL migrations rooted at the migration files.
func Postgres() fs.FS { return mustSub(postgresFS, "postgres") }

func mustSub(f fs.FS, dir string) fs.FS {
	s, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return s
}
