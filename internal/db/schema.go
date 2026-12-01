package db

import (
	"context"

	"github.com/pressly/goose/v3"
)

// gooseTable is the migration bookkeeping table goose creates.
const gooseTable = "goose_db_version"

// ClassifySchema decides whether a set of table names is empty, ours, or foreign.
// A database is ours when it has the goose bookkeeping table and the users table.
func ClassifySchema(tables []string) SchemaState {
	if len(tables) == 0 {
		return SchemaEmpty
	}
	has := map[string]bool{}
	for _, t := range tables {
		has[t] = true
	}
	if has[gooseTable] && has["users"] {
		return SchemaOurs
	}
	// A goose table alone means an interrupted first migration: still ours.
	if has[gooseTable] && len(tables) == 1 {
		return SchemaOurs
	}
	return SchemaForeign
}

// CountPending returns the number of migrations not yet applied.
func CountPending(ctx context.Context, p *goose.Provider) (int, error) {
	st, err := p.Status(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range st {
		if s.State == goose.StatePending {
			n++
		}
	}
	return n, nil
}
