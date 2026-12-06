package importer

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"muncher/internal/domain"
)

// plexSchema is the part of Plex's library database the import reads, with
// the columns Plex has (as community schema dumps show them) and an index
// on Plex's own collation.
const plexSchema = `
CREATE TABLE accounts (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, name VARCHAR(255), hashed_password VARCHAR(255),
  salt VARCHAR(255), created_at DATETIME, updated_at DATETIME, default_audio_language VARCHAR(255),
  default_subtitle_language VARCHAR(255), auto_select_subtitle BOOLEAN DEFAULT 't', auto_select_audio BOOLEAN DEFAULT 't');
CREATE TABLE library_sections (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, library_id INTEGER, name VARCHAR(255),
  name_sort VARCHAR(255) COLLATE NOCASE, section_type INTEGER, language VARCHAR(255), agent VARCHAR(255),
  scanner VARCHAR(255), user_thumb_url VARCHAR(255), user_art_url VARCHAR(255), user_theme_music_url VARCHAR(255),
  public BOOLEAN, created_at DATETIME, updated_at DATETIME, scanned_at DATETIME, display_secondary_level BOOLEAN,
  user_fields VARCHAR(255), query_xml TEXT, query_type INTEGER, uuid VARCHAR(255), changed_at INTEGER(8) DEFAULT 0,
  content_changed_at INTEGER(8) DEFAULT 0);
CREATE TABLE metadata_items (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, library_section_id INTEGER, parent_id INTEGER,
  metadata_type INTEGER, guid VARCHAR(255), media_item_count INTEGER, title VARCHAR(255),
  title_sort VARCHAR(255) COLLATE NOCASE, original_title VARCHAR(255), studio VARCHAR(255), rating FLOAT,
  rating_count INTEGER, tagline VARCHAR(255), summary TEXT, trivia TEXT, quotes TEXT, content_rating VARCHAR(255),
  content_rating_age INTEGER, "index" INTEGER, absolute_index INTEGER, duration INTEGER, user_thumb_url VARCHAR(255),
  user_art_url VARCHAR(255), user_banner_url VARCHAR(255), user_music_url VARCHAR(255), user_fields VARCHAR(255),
  tags_genre VARCHAR(255), tags_collection VARCHAR(255), tags_director VARCHAR(255), tags_writer VARCHAR(255),
  tags_star VARCHAR(255), originally_available_at DATETIME, available_at DATETIME, expires_at DATETIME,
  refreshed_at DATETIME, year INTEGER, added_at DATETIME, created_at DATETIME, updated_at DATETIME,
  deleted_at DATETIME, tags_country VARCHAR(255), extra_data VARCHAR(255), hash VARCHAR(255), audience_rating FLOAT,
  changed_at INTEGER(8) DEFAULT 0, resources_changed_at INTEGER(8) DEFAULT 0, remote INTEGER);
CREATE INDEX index_title_sort_naturalsort ON metadata_items (title_sort COLLATE naturalsort);
CREATE INDEX index_metadata_items_on_guid ON metadata_items (guid);
CREATE TABLE metadata_item_settings (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, account_id INTEGER,
  guid VARCHAR(255), rating FLOAT, view_offset INTEGER, view_count INTEGER, last_viewed_at DATETIME,
  created_at DATETIME, updated_at DATETIME, skip_count INTEGER DEFAULT 0, last_skipped_at DATETIME DEFAULT NULL,
  changed_at INTEGER(8) DEFAULT 0, extra_data VARCHAR(255), last_rated_at DATETIME);
CREATE INDEX index_metadata_item_settings_on_guid ON metadata_item_settings (guid);
CREATE TABLE media_items (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, library_section_id INTEGER,
  section_location_id INTEGER, metadata_item_id INTEGER, type_id INTEGER, width INTEGER, height INTEGER,
  size INTEGER(8), duration INTEGER, bitrate INTEGER, container VARCHAR(255), video_codec VARCHAR(255),
  audio_codec VARCHAR(255), created_at DATETIME, updated_at DATETIME, deleted_at DATETIME, extra_data VARCHAR(255));
CREATE TABLE media_parts (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, media_item_id INTEGER, directory_id INTEGER,
  hash VARCHAR(255), open_subtitle_hash VARCHAR(255), file VARCHAR(255), "index" INTEGER, size INTEGER(8),
  duration INTEGER, created_at DATETIME, updated_at DATETIME, deleted_at DATETIME, extra_data VARCHAR(255));
CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, metadata_item_id INTEGER,
  tag VARCHAR(255) COLLATE NOCASE, tag_type INTEGER, user_thumb_url VARCHAR(255), user_art_url VARCHAR(255),
  user_music_url VARCHAR(255), created_at DATETIME, updated_at DATETIME, tag_value INTEGER,
  extra_data VARCHAR(255), "key" VARCHAR(255), parent_id INTEGER);
CREATE TABLE taggings (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, metadata_item_id INTEGER, tag_id INTEGER,
  "index" INTEGER, text VARCHAR(255), time_offset INTEGER, end_time_offset INTEGER, thumb_url VARCHAR(255),
  created_at DATETIME, extra_data VARCHAR(255));
CREATE TABLE metadata_item_accounts (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, account_id INTEGER,
  metadata_item_id INTEGER);
CREATE TABLE play_queue_generators (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, playlist_id INTEGER,
  metadata_item_id INTEGER, uri VARCHAR(255), "limit" INTEGER, continuous BOOLEAN, "order" FLOAT,
  created_at DATETIME NOT NULL, updated_at DATETIME NOT NULL, changed_at INTEGER(8) DEFAULT 0, "recursive" BOOLEAN,
  type INTEGER, extra_data VARCHAR(255));
`

const (
	heatGUID  = "plex://movie/5d776b59ad5437001f79c6f8"
	alienGUID = "com.plexapp.agents.imdb://tt0078748?lang=en"
	oldEpGUID = "com.plexapp.agents.thetvdb://100/1/1?lang=en"
)

// makePlexDB writes a small database shaped like Plex's.
func makePlexDB(t *testing.T) string {
	t.Helper()
	registerCollations()
	path := filepath.Join(t.TempDir(), "com.plexapp.plugins.library.db")
	d, err := sql.Open("sqlite", path)
	must(t, err)
	defer d.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(plexSchema)
	exec(`INSERT INTO accounts (id, name) VALUES (1, 'plexadmin'), (2, 'Ann')`)
	exec(`INSERT INTO library_sections (id, name, section_type, uuid) VALUES (1, 'Films', 1, 'b4d6c3e1-0000-4000-8000-00000000abcd')`)
	item := func(id, typ int, parent any, guid, title string, year, index any) {
		exec(`INSERT INTO metadata_items (id, library_section_id, parent_id, metadata_type, guid, title, title_sort, year, "index", added_at)
			VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?, 1600000000)`, id, parent, typ, guid, title, title, year, index)
	}
	item(10, plexMovie, nil, heatGUID, "Heat", 1995, nil)
	item(11, plexMovie, nil, alienGUID, "Alien", 1979, nil)
	item(12, plexMovie, nil, "local://12", "Arrival", 2016, nil)
	item(13, plexMovie, nil, "plex://movie/twins", "Twins", 1988, nil)
	item(20, plexShow, nil, "plex://show/abc", "The Show", 2010, nil)
	item(21, plexSeason, 20, "plex://season/x", "Season 1", nil, 1)
	item(22, plexEpisode, 21, "plex://episode/y", "Second", nil, 2)
	item(23, plexEpisode, nil, oldEpGUID, "First", nil, 1)
	item(30, plexTrack, nil, "plex://track/z", "Song A", nil, 1)
	item(31, plexTrack, nil, "plex://track/b", "Song B", nil, 2)
	item(40, plexPlaylist, nil, "", "Road trip", nil, nil)
	item(41, plexPlaylist, nil, "", "Smart one", nil, nil)
	item(42, plexPlaylist, nil, "", "Admin mix", nil, nil)
	item(43, plexPlaylist, nil, "", "Whose is this", nil, nil)
	item(44, plexPlaylist, nil, "", "A stranger's", nil, nil)
	item(50, 12, nil, "plex://clip/c", "A trailer", nil, nil)
	exec(`INSERT INTO tags (id, tag, tag_type) VALUES (1, 'tmdb://949', 314), (2, 'tvdb://100', 314),
		(3, 'mbid://1f8b8e0c-aaaa-4bbb-8ccc-000000000001', 314), (4, 'Drama', 1), (5, 'imdb://tt0113277', 314)`)
	exec(`INSERT INTO taggings (metadata_item_id, tag_id) VALUES (10, 1), (10, 4), (10, 5), (20, 2), (30, 3)`)
	exec(`INSERT INTO media_items (id, metadata_item_id) VALUES (1, 11), (2, 31), (3, 12)`)
	exec(`INSERT INTO media_parts (media_item_id, file) VALUES (1, '/data/movies/Alien/Alien.mkv'), (2, '/data/music/b.flac'),
		(3, '/elsewhere/arrival.mkv')`)
	setting := func(account int, guid string, rating any, offset, count int, last any) {
		exec(`INSERT INTO metadata_item_settings (account_id, guid, rating, view_offset, view_count, last_viewed_at)
			VALUES (?, ?, ?, ?, ?, ?)`, account, guid, rating, offset, count, last)
	}
	setting(2, heatGUID, 10.0, 0, 2, 1704225600)
	setting(2, alienGUID, nil, 60000, 0, "2024-03-01 10:00:00")
	setting(2, "local://12", 2.0, 0, 1, nil)
	setting(2, "plex://movie/twins", nil, 0, 1, nil)
	setting(2, "plex://episode/y", nil, 0, 1, 1706832000)
	setting(2, oldEpGUID, nil, 0, 1, nil)
	setting(2, "plex://track/z", 8.0, 0, 7, nil)
	setting(2, "plex://show/abc", 4.0, 0, 0, nil)
	setting(1, heatGUID, 6.0, 5000, 0, 1600000000)
	setting(99, heatGUID, 10.0, 0, 5, nil)
	exec(`INSERT INTO metadata_item_accounts (account_id, metadata_item_id) VALUES (2, 40), (2, 41), (1, 42), (77, 44)`)
	exec(`INSERT INTO play_queue_generators (playlist_id, metadata_item_id, uri, "order", created_at, updated_at) VALUES
		(40, 31, NULL, 2.0, 0, 0), (40, 30, NULL, 1.0, 0, 0), (40, 10, NULL, 3.0, 0, 0), (40, 50, NULL, 4.0, 0, 0),
		(41, NULL, 'library://x/directory/%2Flibrary%2Fsections%2F1%2Fall', 1.0, 0, 0),
		(42, 31, NULL, 1.0, 0, 0), (43, 30, NULL, 1.0, 0, 0), (44, 31, NULL, 1.0, 0, 0)`)
	return path
}

func TestPlex(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		name := "sqlite"
		if postgres {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) { runPlex(t, postgres) })
	}
}

func runPlex(t *testing.T, postgres bool) {
	e := newEnv(t, postgres)
	path := makePlexDB(t)
	before, err := os.ReadFile(path)
	must(t, err)

	run, rep := e.preview(Request{Source: domain.ImportPlex, Path: path, Rewrites: rewrites})
	if run.SourceKey != "plex:b4d6c3e1-0000-4000-8000-00000000abcd" || run.Label != "com.plexapp.plugins.library.db" {
		t.Fatalf("run: %+v", run)
	}
	ann, admin := rep.user("Ann"), rep.user("plexadmin")
	if len(rep.Users) != 2 || ann == nil || admin == nil || ann.Suggested != e.ann.ID || admin.Suggested != "" {
		t.Fatalf("users: %+v", rep.Users)
	}
	if ann.Found.Played != 6 || ann.Found.InProgress != 1 || ann.Found.Ratings != 4 || ann.Found.Unmatched != 1 ||
		ann.Found.Playlists != 1 || ann.Found.Entries != 4 {
		t.Fatalf("ann found: %+v", ann.Found)
	}
	// A playlist of an unknown account is given to no one, and counted; one
	// without an owner row is the server owner's (account 1).
	if rep.PlaylistsWithoutOwner != 1 {
		t.Fatalf("playlists without an owner: %d", rep.PlaylistsWithoutOwner)
	}
	if rep.Types["episode"].Matched != 2 || rep.Types["movie"].Total != 4 || rep.Types["movie"].Matched != 3 {
		t.Fatalf("types: %+v %+v", rep.Types["episode"], rep.Types["movie"])
	}

	users := map[string]string{"2": e.ann.ID, "1": e.owner.ID}
	for round := range 2 {
		_, rep = e.apply(run.ID, "", users)
		if d := e.data(e.ann, "heat"); !d.Played || d.PlayCount != 2 || d.LastPlayedAt == nil ||
			!d.LastPlayedAt.Equal(time.Date(2024, 1, 2, 20, 0, 0, 0, time.UTC)) {
			t.Fatalf("ann heat: %+v", d)
		}
		if d := e.data(e.ann, "alien"); d.PositionMs != 60000 || d.LastPlayedAt == nil ||
			!d.LastPlayedAt.Equal(time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)) {
			t.Fatalf("ann alien: %+v", d)
		}
		for _, n := range []string{"arrival", "s1e1", "s1e2"} {
			if !e.data(e.ann, n).Played {
				t.Fatalf("ann %s not played", n)
			}
		}
		for n, want := range map[string]int{"heat": domain.RatingUp, "arrival": domain.RatingDown, "songA": domain.RatingUp,
			"show": domain.RatingDown, "alien": 0} {
			if got := e.rating(e.ann, n); got != want {
				t.Fatalf("ann's rating of %s: %d, want %d", n, got, want)
			}
		}
		if d := e.data(e.ann, "songA"); d.PlayCount != 7 || !d.Played {
			t.Fatalf("ann song: %+v", d)
		}
		if d := e.data(e.owner, "heat"); d.PositionMs != 5000 || d.Played || e.rating(e.owner, "heat") != 0 {
			t.Fatalf("owner heat: %+v", d)
		}
		pls := e.playlists(e.ann)
		if len(pls) != 1 || len(pls["Road trip"]) != 2 || pls["Road trip"][0] != e.ids["songA"] || pls["Road trip"][1] != e.ids["songB"] {
			t.Fatalf("round %d: ann playlists %+v", round, pls)
		}
		if pls := e.playlists(e.owner); len(pls) != 2 || len(pls["Admin mix"]) != 1 || len(pls["Whose is this"]) != 1 {
			t.Fatalf("owner playlists: %+v", pls)
		}
		if a := rep.user("Ann").Applied; round == 1 && (a.Played != 0 || a.Ratings != 0 || a.PlaylistsCreated != 0) {
			t.Fatalf("second apply: %+v", a)
		}
	}
	after, err := os.ReadFile(path)
	must(t, err)
	if string(before) != string(after) {
		t.Fatal("the Plex file changed")
	}
	if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a journal was made beside the Plex file")
	}
}

// Only an ordinary SQLite file of at most 8 GiB is opened.
func TestPlexFileChecks(t *testing.T) {
	path := makePlexDB(t)
	fh, err := checkPlexFile(path)
	must(t, err)
	fh.Close()
	defer func(n int64) { maxPlexFile = n }(maxPlexFile)
	maxPlexFile = 1024
	if _, err := checkPlexFile(path); !errors.Is(err, ErrPlexFile) {
		t.Fatalf("too large: %v", err)
	}
	maxPlexFile = MaxPlexFile
	link := filepath.Join(t.TempDir(), "link.db")
	if err := os.Symlink(path, link); err == nil {
		// A link to an ordinary file is that file.
		fh, err := checkPlexFile(link)
		must(t, err)
		fh.Close()
	}
	for _, bad := range []string{"", "relative.db", filepath.Dir(path), path + "/../" + filepath.Base(path), path + "#x"} {
		if _, err := checkPlexFile(bad); !errors.Is(err, ErrPlexFile) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestPlexIDs(t *testing.T) {
	for _, c := range []struct {
		in       string
		kind     domain.ItemKind
		ids      map[string]string
		show     map[string]string
		season   int
		episode  int
		numbered bool
	}{
		{"com.plexapp.agents.imdb://tt0113277?lang=en", domain.ItemMovie, map[string]string{"imdb": "tt0113277"}, nil, 0, 0, false},
		{"com.plexapp.agents.themoviedb://949?lang=en", domain.ItemMovie, map[string]string{"tmdb": "949"}, nil, 0, 0, false},
		{"com.plexapp.agents.themoviedb://1399/2/3?lang=en", domain.ItemEpisode, nil, map[string]string{"tmdb": "1399"}, 2, 3, true},
		{"com.plexapp.agents.thetvdb://100/1/1?lang=en", domain.ItemEpisode, nil, map[string]string{"tvdb": "100"}, 1, 1, true},
		{"tvdb://5555", domain.ItemEpisode, map[string]string{"tvdb": "5555"}, nil, 0, 0, false},
		{"mbid://abc", domain.ItemTrack, map[string]string{"musicbrainz": "abc"}, nil, 0, 0, false},
		{"mbid://abc", domain.ItemMovie, nil, nil, 0, 0, false},
		{"plex://movie/5d77", domain.ItemMovie, nil, nil, 0, 0, false},
		{"com.plexapp.agents.hama://anidb-1", domain.ItemShow, nil, nil, 0, 0, false},
		{"local://12", domain.ItemMovie, nil, nil, 0, 0, false},
	} {
		ids, show := map[string]string{}, map[string]string{}
		s, ep, n := plexIDs(c.in, c.kind, ids, show)
		if len(ids) != len(c.ids) || len(show) != len(c.show) || s != c.season || ep != c.episode || n != c.numbered {
			t.Errorf("%s: %v %v %d %d %v", c.in, ids, show, s, ep, n)
			continue
		}
		for k, v := range c.ids {
			if ids[k] != v {
				t.Errorf("%s: %v", c.in, ids)
			}
		}
		for k, v := range c.show {
			if show[k] != v {
				t.Errorf("%s: %v", c.in, show)
			}
		}
	}
	if p := plexTime(int64(1704225600)); p == nil || !p.Equal(time.Date(2024, 1, 2, 20, 0, 0, 0, time.UTC)) {
		t.Errorf("epoch: %v", p)
	}
	if p := plexTime("2024-03-01 10:00:00"); p == nil || p.Hour() != 10 {
		t.Errorf("text: %v", p)
	}
	if plexTime(nil) != nil || plexTime(int64(0)) != nil {
		t.Error("no time")
	}
}
