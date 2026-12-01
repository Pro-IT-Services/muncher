package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"muncher/internal/db"
)

func (s *Store) SchemaVersion(ctx context.Context) (int64, error) {
	st, err := s.SchemaState(ctx)
	if err != nil || st == db.SchemaEmpty {
		return 0, err
	}
	p, err := s.provider()
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}

func (s *Store) LatestSchemaVersion() (int64, error) {
	p, err := s.provider()
	if err != nil {
		return 0, err
	}
	src := p.ListSources()
	if len(src) == 0 {
		return 0, nil
	}
	return src[len(src)-1].Version, nil
}

func (s *Store) MigrateTo(ctx context.Context, version int64) error {
	p, err := s.provider()
	if err != nil {
		return err
	}
	_, err = p.UpTo(ctx, version)
	return err
}

func (s *Store) Tables(ctx context.Context) ([]string, error) {
	return queryStrings(ctx, s.r,
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
}

func (s *Store) ColumnNames(ctx context.Context, table string) ([]string, error) {
	if !db.ValidIdent(table) {
		return nil, fmt.Errorf("invalid table name %q", table)
	}
	return queryStrings(ctx, s.r, "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
}

func (s *Store) CountRows(ctx context.Context, table string) (int64, error) {
	if !db.ValidIdent(table) {
		return 0, fmt.Errorf("invalid table name %q", table)
	}
	var n int64
	err := s.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n)
	return n, err
}

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func queryStrings(ctx context.Context, q queryer, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Snapshot runs fn inside one read transaction: WAL mode gives it a stable
// view of the database while writers carry on.
func (s *Store) Snapshot(ctx context.Context, fn func(db.TableReader) error) error {
	tx, err := s.r.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(&reader{tx: tx})
}

type reader struct{ tx *sql.Tx }

// Columns takes types from the table description, because SQLite's declared
// types cannot tell booleans or JSON from integers and text. Columns the
// database does not have yet (an older schema) are left out. A conformance
// test keeps the description in step with the latest schema.
func (r *reader) Columns(ctx context.Context, t db.Table) ([]db.Column, bool, error) {
	names, err := queryStrings(ctx, r.tx, "SELECT name FROM pragma_table_info(?)", t.Name)
	if err != nil {
		return nil, false, err
	}
	if len(names) == 0 {
		return nil, false, nil
	}
	have := make(map[string]bool, len(names))
	for _, n := range names {
		have[n] = true
	}
	cols := make([]db.Column, 0, len(t.Columns))
	for _, c := range t.Columns {
		if have[c.Name] {
			cols = append(cols, c)
		}
	}
	return cols, true, nil
}

func (r *reader) Rows(ctx context.Context, t db.Table, cols []db.Column, fn func([]any) error) error {
	names := make([]string, len(cols))
	for i, c := range cols {
		if !db.ValidIdent(c.Name) {
			return fmt.Errorf("invalid column %q", c.Name)
		}
		names[i] = c.Name
	}
	if !db.ValidIdent(t.Name) || !db.ValidOrderBy(t.OrderBy) {
		return fmt.Errorf("invalid table %q", t.Name)
	}
	rows, err := r.tx.QueryContext(ctx,
		"SELECT "+strings.Join(names, ", ")+" FROM "+t.Name+" ORDER BY "+t.OrderBy)
	if err != nil {
		return err
	}
	defer rows.Close()
	dest := make([]any, len(cols))
	for i, c := range cols {
		switch c.Type {
		case db.ColInt, db.ColBool:
			dest[i] = new(sql.NullInt64)
		case db.ColFloat:
			dest[i] = new(sql.NullFloat64)
		default:
			dest[i] = new(sql.NullString)
		}
	}
	row := make([]any, len(cols))
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		for i, c := range cols {
			row[i] = nil
			switch v := dest[i].(type) {
			case *sql.NullInt64:
				if v.Valid {
					if c.Type == db.ColBool {
						row[i] = v.Int64 != 0
					} else {
						row[i] = v.Int64
					}
				}
			case *sql.NullFloat64:
				if v.Valid {
					row[i] = v.Float64
				}
			case *sql.NullString:
				if v.Valid {
					row[i] = v.String
				}
			}
		}
		if err := fn(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Import runs fn in one write transaction; nothing is kept if it fails.
func (s *Store) Import(ctx context.Context, fn func(db.TableWriter) error) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Rows may reference rows imported later (a season before its show):
	// check foreign keys at commit instead of per statement.
	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
		_ = tx.Rollback()
		return err
	}
	w := &writer{tx: tx, stmts: map[string]*sql.Stmt{}}
	err = fn(w)
	for _, st := range w.stmts {
		st.Close()
	}
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

type writer struct {
	tx    *sql.Tx
	stmts map[string]*sql.Stmt
}

func (w *writer) Insert(ctx context.Context, table string, cols []db.Column, row []any) error {
	if len(row) != len(cols) {
		return fmt.Errorf("%s: %d values for %d columns", table, len(row), len(cols))
	}
	key := table
	for _, c := range cols {
		key += "," + c.Name
	}
	st, ok := w.stmts[key]
	if !ok {
		if !db.ValidIdent(table) {
			return fmt.Errorf("invalid table %q", table)
		}
		names := make([]string, len(cols))
		for i, c := range cols {
			if !db.ValidIdent(c.Name) {
				return fmt.Errorf("invalid column %q", c.Name)
			}
			names[i] = c.Name
		}
		q := "INSERT INTO " + table + " (" + strings.Join(names, ", ") + ") VALUES (" +
			strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ") + ")"
		var err error
		if st, err = w.tx.PrepareContext(ctx, q); err != nil {
			return err
		}
		w.stmts[key] = st
	}
	args := make([]any, len(row))
	for i, v := range row {
		if b, isBool := v.(bool); isBool {
			args[i] = b2i(b)
		} else {
			args[i] = v
		}
	}
	_, err := st.ExecContext(ctx, args...)
	return mapErr(err)
}
