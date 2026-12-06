package backup

import (
	"archive/zip"
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/pgtest"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
)

var ctx = context.Background()

func openSQLite(t *testing.T) *sqlite.Store {
	t.Helper()
	s, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// seed fills every backed-up table, covering NULLs, booleans, JSON and Unicode.
func seed(t *testing.T, s db.Store) {
	t.Helper()
	must(t, s.Migrate(ctx))
	now := db.Now()
	login := now.Add(-time.Hour)
	owner := &domain.User{ID: db.NewID(), Username: "Alice", DisplayName: "Álice Ž. 🎬", PasswordHash: "$argon2id$x",
		Role: domain.RoleOwner, Prefs: `{"theme":"dark","subtitles":{"lang":["sk","en"],"size":1.25}}`, CreatedAt: now}
	kid := &domain.User{ID: db.NewID(), Username: "kid", PasswordHash: "h", Role: domain.RoleChild,
		Disabled: true, MaxContentRating: "PG", CreatedAt: now}
	must(t, s.Users().Create(ctx, owner))
	must(t, s.Users().Create(ctx, kid))
	must(t, s.Users().SetLastLogin(ctx, owner.ID, login))
	dev := &domain.Device{ID: db.NewID(), UserID: owner.ID, ClientDeviceID: "browser-1", Name: "Chrome",
		Client: "Muncher Web", CreatedAt: now, LastSeenAt: now, LastIP: "::1"}
	must(t, s.Devices().Insert(ctx, dev))
	exp := now.Add(24 * time.Hour)
	must(t, s.Tokens().Insert(ctx, &domain.Token{ID: db.NewID(), UserID: owner.ID, DeviceID: dev.ID,
		Kind: domain.TokenSession, Hash: "hash1", CreatedAt: now, ExpiresAt: &exp}))
	must(t, s.Tokens().Insert(ctx, &domain.Token{ID: db.NewID(), UserID: owner.ID, Kind: domain.TokenAPIKey,
		Name: "script", Hash: "hash2", Scopes: `["read","write"]`, CreatedAt: now}))
	must(t, s.Settings().Set(ctx, "server.name", `"Domáci kino"`))
	must(t, s.Settings().Set(ctx, "limits", `{"transcodes":2,"ratio":0.75,"on":true,"list":[1,2,3]}`))
	must(t, s.Activity().Add(ctx, &domain.Activity{ID: db.NewID(), At: now, UserID: owner.ID, Severity: "info",
		Kind: "test", Message: "line with \"quotes\" and\nnewline", Data: `{"a":null}`}))
	must(t, s.Activity().Add(ctx, &domain.Activity{ID: db.NewID(), At: now, Severity: "warn", Kind: "system",
		Message: "no user"}))
	must(t, s.Tasks().Ensure(ctx, &domain.ScheduledTask{Key: "backup", Interval: 24 * time.Hour, Enabled: true, NextRunAt: now}))
	must(t, s.Tasks().Ensure(ctx, &domain.ScheduledTask{Key: "off", Interval: time.Hour, Enabled: false, NextRunAt: now}))
	must(t, s.Tasks().MarkRun(ctx, "backup", now, now.Add(24*time.Hour)))
	// Jobs are not backed up.
	must(t, s.Jobs().Insert(ctx, &domain.Job{ID: db.NewID(), Kind: "x", RunAt: now, MaxAttempts: 1, CreatedAt: now}))

	// A show library. The season's id sorts before the show's, so a restore
	// must insert a child before its parent (deferred foreign keys).
	lib := &domain.Library{ID: db.NewID(), Name: "Seriály", Kind: domain.LibraryShows, CreatedAt: now, UpdatedAt: now,
		Settings: `{"scanIntervalHours":6}`, Paths: []string{"/tv", "/mnt/nas/tv"}}
	must(t, s.Libraries().Insert(ctx, lib))
	seasonID, showID, epID := db.NewID(), db.NewID(), db.NewID()
	one, two, yr := 1, 2, 2004
	runtime := int64(2_700_000)
	show := &domain.Item{ID: showID, LibraryID: lib.ID, Kind: domain.ItemShow, GroupKey: "show:lost", Title: "Lost",
		SortTitle: "lost", Year: &yr, AddedAt: now, UpdatedAt: now}
	season := &domain.Item{ID: seasonID, LibraryID: lib.ID, Kind: domain.ItemSeason, ParentID: showID, ShowID: showID,
		GroupKey: "season:lost:1", Title: "Season 1", SortTitle: "season 1", IndexNumber: &one, AddedAt: now, UpdatedAt: now}
	ep := &domain.Item{ID: epID, LibraryID: lib.ID, Kind: domain.ItemEpisode, ParentID: seasonID, ShowID: showID,
		GroupKey: "episode:lost:1:2", Title: "Pilot (2)", SortTitle: "pilot (2)", IndexNumber: &two,
		ParentIndexNumber: &one, RuntimeMs: &runtime, AddedAt: now, UpdatedAt: now}
	must(t, s.InTx(ctx, func(r db.Repos) error {
		for _, it := range []*domain.Item{show, season, ep} {
			if err := r.Items().Insert(ctx, it); err != nil {
				return err
			}
		}
		return nil
	}))
	v := &domain.Version{ID: db.NewID(), ItemID: epID, VersionKey: "S01E02", Label: "1080p H.264", CreatedAt: now}
	must(t, s.Media().InsertVersion(ctx, v))
	f := &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: 1,
		Path: "/tv/Lost/Season 1/Lost - S01E02.mkv", Size: 1 << 33, Mtime: now, ContentHash: "abc", CreatedAt: now, UpdatedAt: now}
	must(t, s.Media().InsertFile(ctx, f))
	fps := 23.976
	h := 1080
	must(t, s.Media().ReplaceStreams(ctx, f.ID, []*domain.Stream{
		{Index: 0, Kind: "video", Codec: "h264", Height: &h, FrameRate: &fps, Default: true},
		{Index: 1, Kind: "audio", Codec: "aac", Language: "eng"},
	}))
	must(t, s.Media().ReplaceChapters(ctx, f.ID, []*domain.Chapter{{Index: 0, StartMs: 0, EndMs: 90_000, Title: "Úvod"}}))
	must(t, s.Items().RefreshAvailability(ctx, lib.ID))
	must(t, s.UserData().Upsert(ctx, &domain.UserItemData{UserID: owner.ID, ItemID: epID, PositionMs: 123_456,
		LastPlayedAt: &now, UpdatedAt: now}))

	// Metadata: people, genres, a collection, artwork, external ids, ratings.
	md := s.Metadata()
	rating := 8.3
	full, err := s.Items().Get(ctx, showID)
	must(t, err)
	full.Overview, full.Tagline, full.ContentRating, full.CommunityRating = "Plane crash. Island.", "Destiny", "TV-14", &rating
	full.Status, full.OriginalLanguage, full.MatchState, full.LockedFields = "Ended", "en", domain.MatchMatched, `["overview"]`
	full.SearchText, full.MetadataRefreshedAt, full.UpdatedAt = "lost", &now, now
	must(t, md.UpdateItem(ctx, full))
	must(t, md.SetExternalIDs(ctx, showID, map[string]string{"tmdb": "4607", "imdb": "tt0411008"}))
	jack, err := md.UpsertPerson(ctx, &domain.Person{Name: "Matthew Fox", TmdbID: "1234"})
	must(t, err)
	kate, err := md.UpsertPerson(ctx, &domain.Person{Name: "Evangeline Lilly"}) // no TMDb id
	must(t, err)
	must(t, md.SetItemCredits(ctx, showID, []domain.Credit{
		{PersonID: jack.ID, Role: "actor", Character: "Jack Shephard", Order: 0},
		{PersonID: kate.ID, Role: "actor", Character: "Kate Austen", Order: 1},
	}))
	must(t, md.SetItemTags(ctx, showID, "genre", []string{"Drama", "Mystery"}))
	must(t, s.Users().SetLibraries(ctx, kid.ID, []string{lib.ID}))
	must(t, s.Notifications().Add(ctx, &domain.Notification{UserID: owner.ID, Kind: "library.new", Title: "3 new movies",
		Body: "Alien, Heat, Arrival", Link: "/library/x"}))
	must(t, s.Playback().SetMarker(ctx, &domain.Marker{VersionID: v.ID, Kind: domain.MarkerIntro, StartMs: 61_000,
		EndMs: 112_500, Source: domain.MarkerManual}))
	must(t, s.Playback().StartPlay(ctx, &domain.Play{UserID: owner.ID, ItemID: epID, VersionID: v.ID, DeviceID: dev.ID,
		Method: "transcode", TranscodeReasons: `["video_codec"]`, Backend: "nvenc", Client: "Muncher Web", IP: "192.0.2.7"}))
	coll, err := md.UpsertCollection(ctx, &domain.Collection{LibraryID: lib.ID, Title: "Lost Collection", TmdbID: "999"})
	must(t, err)
	must(t, md.SetItemCollections(ctx, showID, []string{coll.ID}))
	w, hgt := 780, 1170
	must(t, md.ReplaceItemImages(ctx, showID, "tmdb", []*domain.Image{
		{Kind: "poster", Source: "remote", URL: "https://image.tmdb.org/t/p/w780/x.jpg", Provider: "tmdb", Language: "en", Width: &w, Height: &hgt, Selected: true},
	}))
	must(t, md.ReplacePersonImages(ctx, jack.ID, []*domain.Image{{Kind: "profile", Source: "remote", URL: "https://image.tmdb.org/t/p/w185/j.jpg", Provider: "tmdb"}}))
}

// readData loads an archive's rows with JSON columns parsed, for comparison.
func readData(t *testing.T, path string) map[string][]map[string]any {
	t.Helper()
	zr, err := zip.OpenReader(path)
	must(t, err)
	defer zr.Close()
	m, err := readManifest(&zr.Reader)
	must(t, err)
	out := map[string][]map[string]any{}
	for _, tbl := range m.Tables {
		f, err := zr.Open("tables/" + tbl.Name + ".jsonl")
		must(t, err)
		sc := bufio.NewScanner(f)
		rows := []map[string]any{}
		for sc.Scan() {
			var row map[string]any
			must(t, json.Unmarshal(sc.Bytes(), &row))
			rows = append(rows, row)
		}
		f.Close()
		out[tbl.Name] = rows
	}
	return out
}

func backupTo(t *testing.T, s db.Store, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	_, err := WriteFile(ctx, s, path, "test")
	must(t, err)
	return path
}

func assertSameData(t *testing.T, a, b string) {
	t.Helper()
	da, db := readData(t, a), readData(t, b)
	if !reflect.DeepEqual(da, db) {
		for table := range da {
			if !reflect.DeepEqual(da[table], db[table]) {
				t.Errorf("table %s differs:\n%v\n%v", table, da[table], db[table])
			}
		}
		t.FailNow()
	}
}

func TestWriteManifest(t *testing.T) {
	s := openSQLite(t)
	seed(t, s)
	path := backupTo(t, s, "a.zip")
	m, err := ReadManifest(path)
	must(t, err)
	if m.SourceDriver != "sqlite" || m.SchemaVersion < 2 || len(m.Tables) != len(db.BackupTables) {
		t.Fatalf("manifest: %+v", m)
	}
	counts := map[string]int64{}
	for _, tb := range m.Tables {
		counts[tb.Name] = tb.Rows
	}
	want := map[string]int64{"users": 2, "devices": 1, "auth_tokens": 2, "settings": 2, "activity_log": 2,
		"scheduled_tasks": 2, "libraries": 1, "library_paths": 2, "items": 3, "media_versions": 1, "media_files": 1,
		"media_streams": 2, "chapters": 1, "user_item_data": 1, "people": 2, "tags": 2, "collections": 1,
		"item_external_ids": 2, "item_people": 2, "item_tags": 2, "collection_items": 1, "images": 2,
		"markers": 1, "play_history": 1, "user_libraries": 1, "notifications": 1, "notify_channels": 0, "notify_prefs": 0, "playlists": 0, "playlist_entries": 0, "photo_info": 0, "item_translations": 0, "tag_translations": 0,
		"operation_batches": 0, "file_operations": 0,
		"fulfil_targets": 0, "requests": 0, "request_seasons": 0, "request_fulfilments": 0, "user_request_rules": 0, "user_totp": 0,
		"oidc_providers": 0, "user_oidc_identities": 0,
		"app_passwords": 0, "book_digests": 0, "kosync_progress": 0,
		"issues": 0, "issue_comments": 0, "item_ratings": 0,
		"user_item_feedback": 0, "user_hidden_watching": 0, "user_ratings": 0, "user_watchlist": 0, "file_audio": 0,
		"segment_analysis": 0,
		"invites":          0, "invite_libraries": 0, "invite_uses": 0, "user_rights": 0,
		"import_runs": 0, "import_links": 0}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("row counts %v, want %v", counts, want)
	}
	if st, _ := os.Stat(path); st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("backup readable by others: %v", st.Mode().Perm())
	}
}

func TestRoundTripSQLite(t *testing.T) {
	a := openSQLite(t)
	seed(t, a)
	p1 := backupTo(t, a, "1.zip")
	b := openSQLite(t)
	_, err := Restore(ctx, b, p1)
	must(t, err)
	assertSameData(t, p1, backupTo(t, b, "2.zip"))

	u, err := b.Users().GetByUsername(ctx, "alice")
	must(t, err)
	if u.DisplayName != "Álice Ž. 🎬" || u.LastLoginAt == nil {
		t.Fatalf("restored user: %+v", u)
	}
	n, _ := b.CountRows(ctx, "jobs")
	if n != 0 {
		t.Fatal("jobs must not be restored")
	}
}

// TestRoundTripAcrossBackends is the end-to-end check: SQLite to
// PostgreSQL and back without any change to the data.
func TestRoundTripAcrossBackends(t *testing.T) {
	pgtest.AdminDSN(t)
	src := openSQLite(t)
	seed(t, src)
	p1 := backupTo(t, src, "from-sqlite.zip")

	pg := pgtest.OpenTemp(t)
	_, err := Restore(ctx, pg, p1)
	must(t, err)
	p2 := backupTo(t, pg, "from-postgres.zip")
	assertSameData(t, p1, p2)

	// The restored PostgreSQL database works through the normal repositories.
	u, err := pg.Users().GetByUsername(ctx, "ALICE")
	must(t, err)
	tok, err := pg.Tokens().GetByHash(ctx, "hash1")
	must(t, err)
	if tok.UserID != u.ID || tok.DeviceID == "" || tok.ExpiresAt == nil {
		t.Fatalf("restored token: %+v", tok)
	}
	hits, err := pg.Metadata().Search(ctx, u.ID, "los", 10)
	must(t, err)
	if len(hits) != 1 || hits[0].Title != "Lost" || hits[0].PosterID == "" {
		t.Fatalf("search after restore into PostgreSQL: %+v", hits)
	}
	kid, err := pg.Users().GetByUsername(ctx, "kid")
	must(t, err)
	if !kid.Disabled || kid.MaxContentRating != "PG" {
		t.Fatalf("restored child: %+v", kid)
	}

	back := openSQLite(t)
	_, err = Restore(ctx, back, p2)
	must(t, err)
	// The SQLite search index is rebuilt by triggers during the restore.
	hits, err = back.Metadata().Search(ctx, u.ID, "lost", 10)
	must(t, err)
	if len(hits) != 1 {
		t.Fatalf("search after restore into SQLite: %+v", hits)
	}
	assertSameData(t, p1, backupTo(t, back, "back-to-sqlite.zip"))
}

func TestRestoreRefusesDataAndNewerBackups(t *testing.T) {
	a := openSQLite(t)
	seed(t, a)
	p := backupTo(t, a, "a.zip")
	if _, err := Restore(ctx, a, p); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("restore over data: %v", err)
	}

	// A migrated database without data is accepted.
	b := openSQLite(t)
	must(t, b.Migrate(ctx))
	_, err := Restore(ctx, b, p)
	must(t, err)

	// A backup claiming a newer schema is refused.
	m, _ := ReadManifest(p)
	m.SchemaVersion = 9999
	fake := rewriteManifest(t, p, m)
	if _, err := Restore(ctx, openSQLite(t), fake); err == nil {
		t.Fatal("newer backup accepted")
	}
	if _, err := Restore(ctx, openSQLite(t), filepath.Join(t.TempDir(), "missing.zip")); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestRestoreOlderSchema(t *testing.T) {
	// A database at schema 1 (before the jobs tables existed).
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sqlite.Open(ctx, path)
	must(t, err)
	t.Cleanup(func() { old.Close() })
	must(t, old.MigrateTo(ctx, 1))
	// Today's queries expect today's columns, so the old row goes in by hand.
	raw, err := sql.Open("sqlite", path)
	must(t, err)
	_, err = raw.Exec(`INSERT INTO users (id, username, username_norm, password_hash, role, created_at)
		VALUES (?, 'old', 'old', 'h', 'owner', ?)`, db.NewID(), db.Millis(db.Now()))
	raw.Close()
	must(t, err)
	p := backupTo(t, old, "old.zip")
	m, _ := ReadManifest(p)
	if m.SchemaVersion != 1 {
		t.Fatalf("schema %d", m.SchemaVersion)
	}
	for _, tb := range m.Tables {
		if tb.Name == "scheduled_tasks" {
			t.Fatal("table from a later schema was exported")
		}
	}
	target := openSQLite(t)
	_, err = Restore(ctx, target, p)
	must(t, err)
	v, _ := target.SchemaVersion(ctx)
	latest, _ := target.LatestSchemaVersion()
	if v != latest {
		t.Fatalf("restored database at schema %d, want %d", v, latest)
	}
	if _, err := target.Users().GetByUsername(ctx, "old"); err != nil {
		t.Fatal(err)
	}
}

func rewriteManifest(t *testing.T, src string, m *Manifest) string {
	t.Helper()
	zr, err := zip.OpenReader(src)
	must(t, err)
	defer zr.Close()
	dst := filepath.Join(t.TempDir(), "rewritten.zip")
	out, err := os.Create(dst)
	must(t, err)
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		w, err := zw.Create(f.Name)
		must(t, err)
		if f.Name == "manifest.json" {
			must(t, json.NewEncoder(w).Encode(m))
			continue
		}
		rc, err := f.Open()
		must(t, err)
		_, err = bufio.NewReader(rc).WriteTo(w)
		must(t, err)
		rc.Close()
	}
	must(t, zw.Close())
	must(t, out.Close())
	return dst
}

func TestListPrunePath(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := range 4 {
		must(t, os.WriteFile(filepath.Join(dir, FileName(KindScheduled, base.Add(time.Duration(i)*time.Hour))), []byte("x"), 0o600))
	}
	must(t, os.WriteFile(filepath.Join(dir, FileName(KindPreMigrate, base)), []byte("x"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("x"), 0o600))
	files, err := List(dir)
	must(t, err)
	if len(files) != 5 || files[0].Kind != KindScheduled || !files[0].CreatedAt.Equal(base.Add(3*time.Hour)) {
		t.Fatalf("list: %+v", files)
	}
	n, err := Prune(dir, KindScheduled, 2)
	must(t, err)
	files, _ = List(dir)
	if n != 2 || len(files) != 3 {
		t.Fatalf("prune removed %d, %d left", n, len(files))
	}
	for _, bad := range []string{"../x.zip", "muncher-../../etc.zip", "a/muncher-x.zip", "other.zip"} {
		if _, err := Path(dir, bad); err == nil {
			t.Errorf("Path accepted %q", bad)
		}
	}
}
