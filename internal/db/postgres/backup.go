package postgres

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/pressly/goose/v3"

	"muncher/internal/db"
)

func (s *Store) SchemaVersion(ctx context.Context) (int64, error) {
	st, err := s.SchemaState(ctx)
	if err != nil || st == db.SchemaEmpty {
		return 0, err
	}
	var v int64
	err = s.withProvider(func(p *goose.Provider) error {
		var err error
		v, err = p.GetDBVersion(ctx)
		return err
	})
	return v, err
}

func (s *Store) LatestSchemaVersion() (int64, error) {
	var v int64
	err := s.withProvider(func(p *goose.Provider) error {
		if src := p.ListSources(); len(src) > 0 {
			v = src[len(src)-1].Version
		}
		return nil
	})
	return v, err
}

func (s *Store) MigrateTo(ctx context.Context, version int64) error {
	return s.withProvider(func(p *goose.Provider) error {
		_, err := p.UpTo(ctx, version)
		return err
	})
}

func (s *Store) Tables(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Store) ColumnNames(ctx context.Context, table string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Store) CountRows(ctx context.Context, table string) (int64, error) {
	if !db.ValidIdent(table) {
		return 0, fmt.Errorf("invalid table name %q", table)
	}
	var n int64
	err := s.pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n)
	return n, err
}

// Snapshot runs fn in a read-only REPEATABLE READ transaction, so every
// table is read from the same point in time.
func (s *Store) Snapshot(ctx context.Context, fn func(db.TableReader) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	return fn(&reader{tx: tx})
}

type reader struct{ tx pgx.Tx }

// Columns reads the real column types from the catalogue. PostgreSQL's types
// are precise, so this also works on an older schema (pre-migration backups).
func (r *reader) Columns(ctx context.Context, t db.Table) ([]db.Column, bool, error) {
	rows, err := r.tx.Query(ctx, `SELECT column_name, data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, t.Name)
	if err != nil {
		return nil, false, err
	}
	type col struct{ Name, Type string }
	cs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[col])
	if err != nil {
		return nil, false, err
	}
	if len(cs) == 0 {
		return nil, false, nil
	}
	out := make([]db.Column, len(cs))
	for i, c := range cs {
		out[i] = db.Column{Name: c.Name, Type: pgType(c.Type)}
	}
	return out, true, nil
}

func pgType(t string) db.ColType {
	switch t {
	case "uuid":
		return db.ColID
	case "jsonb", "json":
		return db.ColJSON
	case "boolean":
		return db.ColBool
	case "smallint", "integer", "bigint":
		return db.ColInt
	case "real", "double precision", "numeric":
		return db.ColFloat
	}
	return db.ColText
}

func (r *reader) Rows(ctx context.Context, t db.Table, cols []db.Column, fn func([]any) error) error {
	if !db.ValidIdent(t.Name) || !db.ValidOrderBy(t.OrderBy) {
		return fmt.Errorf("invalid table %q", t.Name)
	}
	sel := make([]string, len(cols))
	for i, c := range cols {
		if !db.ValidIdent(c.Name) {
			return fmt.Errorf("invalid column %q", c.Name)
		}
		switch c.Type {
		case db.ColID, db.ColJSON:
			sel[i] = c.Name + "::text" // canonical text form
		default:
			sel[i] = c.Name
		}
	}
	rows, err := r.tx.Query(ctx, "SELECT "+strings.Join(sel, ", ")+" FROM "+t.Name+" ORDER BY "+t.OrderBy)
	if err != nil {
		return err
	}
	defer rows.Close()
	dest := make([]any, len(cols))
	for i, c := range cols {
		switch c.Type {
		case db.ColInt:
			dest[i] = new(*int64)
		case db.ColFloat:
			dest[i] = new(*float64)
		case db.ColBool:
			dest[i] = new(*bool)
		default:
			dest[i] = new(*string)
		}
	}
	row := make([]any, len(cols))
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		for i := range cols {
			row[i] = nil
			switch v := dest[i].(type) {
			case **int64:
				if *v != nil {
					row[i] = **v
				}
			case **float64:
				if *v != nil {
					row[i] = **v
				}
			case **bool:
				if *v != nil {
					row[i] = **v
				}
			case **string:
				if *v != nil {
					row[i] = **v
				}
			}
		}
		if err := fn(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Import runs fn in one transaction; nothing is kept if it fails.
func (s *Store) Import(ctx context.Context, fn func(db.TableWriter) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	// Rows may reference rows imported later (a season before its show);
	// the self-references on items are DEFERRABLE for this.
	if _, err := tx.Exec(ctx, "SET CONSTRAINTS ALL DEFERRED"); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	if err := fn(&writer{tx: tx, sql: map[string]string{}}); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}

type writer struct {
	tx  pgx.Tx
	sql map[string]string
}

func (w *writer) Insert(ctx context.Context, table string, cols []db.Column, row []any) error {
	if len(row) != len(cols) {
		return fmt.Errorf("%s: %d values for %d columns", table, len(row), len(cols))
	}
	key := table
	for _, c := range cols {
		key += "," + c.Name
	}
	q, ok := w.sql[key]
	if !ok {
		if !db.ValidIdent(table) {
			return fmt.Errorf("invalid table %q", table)
		}
		names := make([]string, len(cols))
		params := make([]string, len(cols))
		for i, c := range cols {
			if !db.ValidIdent(c.Name) {
				return fmt.Errorf("invalid column %q", c.Name)
			}
			names[i] = c.Name
			params[i] = "$" + strconv.Itoa(i+1)
			switch c.Type {
			case db.ColID:
				params[i] += "::uuid"
			case db.ColJSON:
				params[i] += "::jsonb"
			}
		}
		q = "INSERT INTO " + table + " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(params, ", ") + ")"
		w.sql[key] = q // pgx caches the prepared statement per SQL text
	}
	_, err := w.tx.Exec(ctx, q, row...)
	return mapErr(err)
}
