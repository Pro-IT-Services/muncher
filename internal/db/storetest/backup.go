package storetest

import (
	"sort"
	"testing"

	"muncher/internal/db"
)

// testBackupSpecMatchesSchema keeps db.BackupTables honest: every table is
// either backed up or listed in db.NotBackedUp, and column names and types
// match what the database reports.
func testBackupSpecMatchesSchema(t *testing.T, s db.Store) {
	tables, err := s.Tables(ctx())
	must(t, err)
	present := map[string]bool{}
	for _, name := range tables {
		present[name] = true
		if _, skip := db.NotBackedUp[name]; skip {
			continue
		}
		spec, ok := db.TableByName(name)
		if !ok {
			t.Errorf("table %q is neither in db.BackupTables nor in db.NotBackedUp", name)
			continue
		}
		got, err := s.ColumnNames(ctx(), name)
		must(t, err)
		want := make([]string, len(spec.Columns))
		for i, c := range spec.Columns {
			want[i] = c.Name
		}
		sort.Strings(got)
		sort.Strings(want)
		if len(got) != len(want) {
			t.Errorf("%s: columns %v, backup spec has %v", name, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: columns %v, backup spec has %v", name, got, want)
				break
			}
		}
	}
	for _, spec := range db.BackupTables {
		if !present[spec.Name] {
			t.Errorf("backup spec lists %q, which does not exist", spec.Name)
		}
	}
	// The types a backend reports when reading must match the spec.
	must(t, s.Snapshot(ctx(), func(r db.TableReader) error {
		for _, spec := range db.BackupTables {
			cols, ok, err := r.Columns(ctx(), spec)
			if err != nil {
				return err
			}
			if !ok {
				t.Errorf("reader cannot see %s", spec.Name)
				continue
			}
			types := map[string]db.ColType{}
			for _, c := range cols {
				types[c.Name] = c.Type
			}
			for _, c := range spec.Columns {
				if types[c.Name] != c.Type {
					t.Errorf("%s.%s: reader type %q, spec type %q", spec.Name, c.Name, types[c.Name], c.Type)
				}
			}
		}
		return nil
	}))
}

func testSchemaVersion(t *testing.T, s db.Store) {
	latest, err := s.LatestSchemaVersion()
	must(t, err)
	v, err := s.SchemaVersion(ctx())
	must(t, err)
	if latest < 2 || v != latest {
		t.Fatalf("schema version %d, latest %d", v, latest)
	}
}

func testImportRollsBack(t *testing.T, s db.Store) {
	spec, _ := db.TableByName("settings")
	err := s.Import(ctx(), func(w db.TableWriter) error {
		if err := w.Insert(ctx(), "settings", spec.Columns, []any{"a", `1`, int64(1)}); err != nil {
			return err
		}
		// Duplicate key: the whole import must be undone.
		return w.Insert(ctx(), "settings", spec.Columns, []any{"a", `2`, int64(2)})
	})
	wantErr(t, err, db.ErrConflict)
	n, err := s.CountRows(ctx(), "settings")
	must(t, err)
	if n != 0 {
		t.Fatalf("%d rows left after a failed import", n)
	}
}
