package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"muncher/internal/db/sqlite"
)

// TestMusicMigration: 00010 rebuilds libraries and items to allow music.
// Rows, the search index, its triggers and foreign keys must survive it.
func TestMusicMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.MigrateTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := raw.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := raw.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	exec(`INSERT INTO users (id, username, username_norm, password_hash, role, created_at) VALUES ('u1', 'ann', 'ann', 'x', 'owner', 1)`)
	exec(`INSERT INTO libraries (id, name, kind, created_at, updated_at) VALUES ('l1', 'Shows', 'show', 1, 1)`)
	exec(`INSERT INTO items (id, library_id, kind, group_key, title, sort_title, added_at, updated_at, search_text)
		VALUES ('s1', 'l1', 'show', 'show:x', 'Xylophone Show', 'xylophone show', 1, 1, 'xylophone show')`)
	exec(`INSERT INTO items (id, library_id, kind, parent_id, show_id, group_key, title, sort_title, added_at, updated_at, content_age)
		VALUES ('e1', 'l1', 'episode', 's1', 's1', 'ep:x:1', 'Pilot', 'pilot', 1, 1, 12)`)
	exec(`INSERT INTO user_item_data (user_id, item_id, played, play_count, position_ms, updated_at) VALUES ('u1', 'e1', 1, 1, 0, 1)`)
	raw.Close()

	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	raw, _ = sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)")
	defer raw.Close()
	raw.SetMaxOpenConns(1)

	if n := count(`SELECT count(*) FROM items WHERE content_age = 12 AND parent_id = 's1'`); n != 1 {
		t.Fatalf("episode lost: %d", n)
	}
	if n := count(`SELECT count(*) FROM items_fts WHERE items_fts MATCH 'xylophone'`); n != 1 {
		t.Fatalf("search index: %d", n)
	}
	exec(`UPDATE items SET search_text = 'zither show' WHERE id = 's1'`)
	if n := count(`SELECT count(*) FROM items_fts WHERE items_fts MATCH 'zither'`); n != 1 {
		t.Fatalf("search trigger: %d", n)
	}
	if n := count(`SELECT count(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key violations: %d", n)
	}
	exec(`INSERT INTO libraries (id, name, kind, created_at, updated_at) VALUES ('l2', 'Music', 'music', 1, 1)`)
	exec(`INSERT INTO items (id, library_id, kind, group_key, title, sort_title, added_at, updated_at) VALUES ('a1', 'l2', 'artist', 'artist:a', 'A', 'a', 1, 1)`)
	exec(`INSERT INTO items (id, library_id, kind, parent_id, show_id, group_key, title, sort_title, added_at, updated_at)
		VALUES ('b1', 'l2', 'album', 'a1', 'a1', 'album:a:b', 'B', 'b', 1, 1)`)
	exec(`INSERT INTO playlists (id, user_id, name, created_at, updated_at) VALUES ('p1', 'u1', 'Mix', 1, 1)`)
	exec(`INSERT INTO playlist_entries (id, playlist_id, item_id, position, added_at) VALUES ('pe1', 'p1', 'b1', 0, 1)`)

	// Foreign keys still cascade, into the rebuilt tables and out of them.
	exec(`DELETE FROM libraries WHERE id = 'l1'`)
	if n := count(`SELECT count(*) FROM user_item_data`); n != 0 {
		t.Fatalf("watch state left after deleting the library: %d", n)
	}
	if n := count(`SELECT count(*) FROM items_fts`); n != 2 {
		t.Fatalf("search rows after delete: %d", n)
	}
	exec(`DELETE FROM items WHERE id = 'a1'`)
	if n := count(`SELECT count(*) FROM playlist_entries`); n != 0 {
		t.Fatalf("playlist entry left after deleting the album: %d", n)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO items (id, library_id, kind, group_key, title, sort_title, added_at, updated_at)
		VALUES ('x', 'nope', 'track', 'k', 'X', 'x', 1, 1)`); err == nil {
		t.Fatal("foreign keys are off after the migration")
	}
}
