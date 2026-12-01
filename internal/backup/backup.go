// Package backup writes and restores database-neutral backups.
//
// A backup is a zip file with manifest.json and one JSON Lines file per
// table. Values are stored in neutral form (ids and text as strings, JSON as
// JSON, booleans as booleans), so a backup taken from SQLite restores into
// PostgreSQL and the other way round. The manifest records each table's
// columns and types, so a backup from an older schema can be restored: the
// target is migrated to the backup's version, filled, then migrated forward.
package backup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"muncher/internal/db"
)

// Format identifies Muncher backup archives.
const (
	Format        = "muncher-backup"
	FormatVersion = 1
)

// Manifest describes an archive.
type Manifest struct {
	Format        string      `json:"format"`
	FormatVersion int         `json:"formatVersion"`
	CreatedAt     time.Time   `json:"createdAt"`
	AppVersion    string      `json:"appVersion"`
	SourceDriver  string      `json:"sourceDriver"`
	SchemaVersion int64       `json:"schemaVersion"`
	Tables        []TableInfo `json:"tables"`
}

// TableInfo is one table in an archive.
type TableInfo struct {
	Name    string      `json:"name"`
	Rows    int64       `json:"rows"`
	Columns []db.Column `json:"columns"`
}

// Write streams a consistent backup of store to w.
func Write(ctx context.Context, store db.Store, w io.Writer, appVersion string) (*Manifest, error) {
	version, err := store.SchemaVersion(ctx)
	if err != nil {
		return nil, err
	}
	m := &Manifest{
		Format: Format, FormatVersion: FormatVersion, CreatedAt: time.Now().UTC(),
		AppVersion: appVersion, SourceDriver: store.Dialect(), SchemaVersion: version,
	}
	zw := zip.NewWriter(w)
	err = store.Snapshot(ctx, func(r db.TableReader) error {
		for _, t := range db.BackupTables {
			cols, ok, err := r.Columns(ctx, t)
			if err != nil {
				return fmt.Errorf("%s: %w", t.Name, err)
			}
			if !ok {
				continue // table does not exist in this (older) schema
			}
			f, err := zw.Create("tables/" + t.Name + ".jsonl")
			if err != nil {
				return err
			}
			bw := bufio.NewWriter(f)
			var n int64
			var line bytes.Buffer
			err = r.Rows(ctx, t, cols, func(row []any) error {
				line.Reset()
				if err := encodeRow(&line, cols, row); err != nil {
					return fmt.Errorf("%s row %d: %w", t.Name, n+1, err)
				}
				n++
				_, err := bw.Write(line.Bytes())
				return err
			})
			if err != nil {
				return err
			}
			if err := bw.Flush(); err != nil {
				return err
			}
			m.Tables = append(m.Tables, TableInfo{Name: t.Name, Rows: n, Columns: cols})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	mf, err := zw.Create("manifest.json")
	if err != nil {
		return nil, err
	}
	enc := json.NewEncoder(mf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return m, zw.Close()
}

// encodeRow writes one JSON object with keys in column order.
func encodeRow(buf *bytes.Buffer, cols []db.Column, row []any) error {
	buf.WriteByte('{')
	for i, c := range cols {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(c.Name)
		buf.Write(k)
		buf.WriteByte(':')
		v := row[i]
		if v == nil {
			buf.WriteString("null")
			continue
		}
		if c.Type == db.ColJSON {
			s, ok := v.(string)
			if !ok || !json.Valid([]byte(s)) {
				return fmt.Errorf("column %s: invalid JSON", c.Name)
			}
			if err := json.Compact(buf, []byte(s)); err != nil {
				return err
			}
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("column %s: %w", c.Name, err)
		}
		buf.Write(b)
	}
	buf.WriteString("}\n")
	return nil
}

// WriteFile writes a backup to path atomically, readable only by the owner
// (it contains password hashes).
func WriteFile(ctx context.Context, store db.Store, path, appVersion string) (*Manifest, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("%s already exists", path)
	}
	tmp, err := os.CreateTemp(dir, ".backup-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o600)
	m, err := Write(ctx, store, tmp, appVersion)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	return m, os.Rename(tmp.Name(), path)
}

// ReadManifest returns an archive's manifest.
func ReadManifest(path string) (*Manifest, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return readManifest(&zr.Reader)
}

func readManifest(zr *zip.Reader) (*Manifest, error) {
	f, err := zr.Open("manifest.json")
	if err != nil {
		return nil, errors.New("not a Muncher backup: manifest.json missing")
	}
	defer f.Close()
	var m Manifest
	if err := json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&m); err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	if m.Format != Format {
		return nil, errors.New("not a Muncher backup")
	}
	if m.FormatVersion > FormatVersion {
		return nil, fmt.Errorf("backup format %d is newer than this Muncher supports (%d)", m.FormatVersion, FormatVersion)
	}
	return &m, nil
}

// ErrTargetNotEmpty is returned when restoring into a database with data.
var ErrTargetNotEmpty = errors.New("the target database already contains data; restore into an empty database")

// Restore loads the archive at path into store, which must be empty (or
// migrated but without data). Everything is imported in one transaction.
func Restore(ctx context.Context, store db.Store, path string) (*Manifest, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	m, err := readManifest(&zr.Reader)
	if err != nil {
		return nil, err
	}
	latest, err := store.LatestSchemaVersion()
	if err != nil {
		return nil, err
	}
	if m.SchemaVersion > latest {
		return nil, fmt.Errorf("backup is from a newer Muncher (schema %d, this build knows %d); upgrade first",
			m.SchemaVersion, latest)
	}
	if err := checkTarget(ctx, store, m); err != nil {
		return nil, err
	}
	if m.SchemaVersion > 0 {
		if err := store.MigrateTo(ctx, m.SchemaVersion); err != nil {
			return nil, fmt.Errorf("prepare schema %d: %w", m.SchemaVersion, err)
		}
	}

	err = store.Import(ctx, func(w db.TableWriter) error {
		for _, t := range m.Tables {
			if !db.ValidIdent(t.Name) {
				return fmt.Errorf("invalid table name %q in backup", t.Name)
			}
			n, err := importTable(ctx, &zr.Reader, w, t)
			if err != nil {
				return fmt.Errorf("%s: %w", t.Name, err)
			}
			if n != t.Rows {
				return fmt.Errorf("%s: read %d rows, manifest says %d", t.Name, n, t.Rows)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := store.Migrate(ctx); err != nil {
		return nil, fmt.Errorf("upgrade restored data: %w", err)
	}
	return m, nil
}

func checkTarget(ctx context.Context, store db.Store, m *Manifest) error {
	st, err := store.SchemaState(ctx)
	if err != nil {
		return err
	}
	switch st {
	case db.SchemaEmpty:
		return nil
	case db.SchemaForeign:
		return ErrTargetNotEmpty
	}
	v, err := store.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	if v > m.SchemaVersion {
		return fmt.Errorf("the target database has a newer schema (%d) than the backup (%d); restore into an empty database",
			v, m.SchemaVersion)
	}
	tables, err := store.Tables(ctx)
	if err != nil {
		return err
	}
	for _, t := range tables {
		if _, skip := db.NotBackedUp[t]; skip {
			continue // bookkeeping and indexes that always have rows
		}
		n, err := store.CountRows(ctx, t)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrTargetNotEmpty
		}
	}
	return nil
}

func importTable(ctx context.Context, zr *zip.Reader, w db.TableWriter, t TableInfo) (int64, error) {
	f, err := zr.Open("tables/" + t.Name + ".jsonl")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(f, 1<<16))
	dec.UseNumber()
	row := make([]any, len(t.Columns))
	var n int64
	for {
		var obj map[string]json.RawMessage
		if err := dec.Decode(&obj); err == io.EOF {
			return n, nil
		} else if err != nil {
			return n, fmt.Errorf("row %d: %w", n+1, err)
		}
		n++
		for i, c := range t.Columns {
			v, err := decodeValue(c, obj[c.Name])
			if err != nil {
				return n, fmt.Errorf("row %d column %s: %w", n, c.Name, err)
			}
			row[i] = v
		}
		if err := w.Insert(ctx, t.Name, t.Columns, row); err != nil {
			return n, fmt.Errorf("row %d: %w", n, err)
		}
	}
}

func decodeValue(c db.Column, raw json.RawMessage) (any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	switch c.Type {
	case db.ColJSON:
		return string(raw), nil
	case db.ColBool:
		var b bool
		err := json.Unmarshal(raw, &b)
		return b, err
	case db.ColInt:
		var num json.Number
		if err := json.Unmarshal(raw, &num); err != nil {
			return nil, err
		}
		return num.Int64()
	case db.ColFloat:
		var f float64
		err := json.Unmarshal(raw, &f)
		return f, err
	default:
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err
	}
}

// ── files on disk ────────────────────────────────────────────────────────

// Kinds of backup file, used in file names and for retention.
const (
	KindScheduled  = "scheduled"
	KindManual     = "manual"
	KindPreMigrate = "pre-migrate"
)

// FileName returns the file name for a new backup.
func FileName(kind string, at time.Time) string {
	return "muncher-" + at.UTC().Format("20060102-150405") + "-" + kind + ".zip"
}

// File is a backup in the backup directory.
type File struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

// List returns the backups in dir, newest first.
func List(dir string) ([]File, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []File{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []File{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "muncher-") || !strings.HasSuffix(name, ".zip") {
			continue
		}
		parts := strings.SplitN(strings.TrimSuffix(strings.TrimPrefix(name, "muncher-"), ".zip"), "-", 3)
		if len(parts) != 3 {
			continue
		}
		at, err := time.Parse("20060102-150405", parts[0]+"-"+parts[1])
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, File{Name: name, Kind: parts[2], Size: info.Size(), CreatedAt: at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// Prune deletes the oldest backups of kind beyond keep.
func Prune(dir, kind string, keep int) (int, error) {
	files, err := List(dir)
	if err != nil {
		return 0, err
	}
	removed, seen := 0, 0
	for _, f := range files {
		if f.Kind != kind {
			continue
		}
		seen++
		if seen > keep {
			if err := os.Remove(filepath.Join(dir, f.Name)); err != nil {
				return removed, err
			}
			removed++
		}
	}
	return removed, nil
}

// Path resolves a backup file name inside dir, refusing anything that is not
// a plain backup file name.
func Path(dir, name string) (string, error) {
	if name != filepath.Base(name) || !strings.HasPrefix(name, "muncher-") || !strings.HasSuffix(name, ".zip") ||
		strings.ContainsAny(name, `/\`) {
		return "", errors.New("invalid backup name")
	}
	return filepath.Join(dir, name), nil
}
