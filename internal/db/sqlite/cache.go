package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muncher/internal/db"
)

// cacheSchema is bumped when the layout changes; an older file is replaced.
const cacheSchema = 1

// maxCacheRows bounds cache.db; Prune trims it back.
const maxCacheRows = 100_000

// Cache is the provider response cache (cache.db).
type Cache struct{ d *sql.DB }

var _ db.Cache = (*Cache)(nil)

// OpenCache opens or creates cache.db at path. A file that cannot be used
// (damaged, or from another version) is deleted and started afresh.
func OpenCache(ctx context.Context, path string) (*Cache, error) {
	if strings.ContainsRune(path, '?') {
		return nil, errors.New("sqlite: cache path must not contain '?'")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	c, err := openCache(ctx, path)
	if err == nil {
		return c, nil
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Remove(p)
	}
	return openCache(ctx, path)
}

func openCache(ctx context.Context, path string) (*Cache, error) {
	d, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(OFF)")
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1) // one connection: no writer contention, and it is a cache
	var ver int
	if err := d.QueryRowContext(ctx, "PRAGMA user_version").Scan(&ver); err != nil {
		d.Close()
		return nil, fmt.Errorf("cache.db: %w", err)
	}
	if ver != cacheSchema {
		stmts := []string{
			"DROP TABLE IF EXISTS provider_cache",
			`CREATE TABLE provider_cache (
			   key        TEXT PRIMARY KEY,
			   value      BLOB NOT NULL,
			   expires_at INTEGER NOT NULL
			 )`,
			"CREATE INDEX provider_cache_expiry ON provider_cache (expires_at)",
			fmt.Sprintf("PRAGMA user_version = %d", cacheSchema),
		}
		for _, s := range stmts {
			if _, err := d.ExecContext(ctx, s); err != nil {
				d.Close()
				return nil, fmt.Errorf("cache.db: %w", err)
			}
		}
	}
	return &Cache{d: d}, nil
}

func (c *Cache) Get(ctx context.Context, key string) ([]byte, bool, error) {
	var v []byte
	err := c.d.QueryRowContext(ctx, "SELECT value FROM provider_cache WHERE key = ? AND expires_at > ?",
		key, db.Millis(time.Now())).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

func (c *Cache) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	_, err := c.d.ExecContext(ctx, `INSERT INTO provider_cache (key, value, expires_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, expires_at = excluded.expires_at`,
		key, value, db.Millis(time.Now().Add(ttl)))
	return err
}

func (c *Cache) Prune(ctx context.Context) (int64, error) {
	res, err := c.d.ExecContext(ctx, "DELETE FROM provider_cache WHERE expires_at <= ?", db.Millis(time.Now()))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	res, err = c.d.ExecContext(ctx, `DELETE FROM provider_cache WHERE key IN (
		SELECT key FROM provider_cache ORDER BY expires_at DESC LIMIT -1 OFFSET ?)`, maxCacheRows)
	if err != nil {
		return n, err
	}
	m, _ := res.RowsAffected()
	return n + m, nil
}

func (c *Cache) Close() error { return c.d.Close() }
