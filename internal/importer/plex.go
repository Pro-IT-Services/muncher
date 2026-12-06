package importer

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	msqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"muncher/internal/domain"
	"muncher/internal/fsroot"
)

// Plex keeps every local and managed person's watch state in its database
// file, com.plexapp.plugins.library.db. Muncher reads a copy of that file,
// opened read-only and immutable in its own connection, never Plex's live
// file through Plex, and never anything else.
//
// What is read (Plex's schema is not documented; this is the schema Plex
// Media Server has used for years, as community tools describe it):
//
//	accounts(id, name)
//	metadata_items(id, metadata_type, parent_id, guid, title, year, "index")
//	  metadata_type 1 movie, 2 show, 3 season, 4 episode, 10 track, 15 playlist
//	metadata_item_settings(account_id, guid, rating 0–10, view_offset ms,
//	  view_count, last_viewed_at epoch seconds) joined on guid
//	media_items(id, metadata_item_id), media_parts(media_item_id, file)
//	tags(id, tag, tag_type), taggings(metadata_item_id, tag_id): tag_type 314
//	  holds ids on other sites (imdb://…, tmdb://…, tvdb://…, mbid://…)
//	metadata_item_accounts(account_id, metadata_item_id): playlist owners
//	play_queue_generators(playlist_id, metadata_item_id, "order"): entries
//
// Items of the older agents carry their ids in the guid instead:
// com.plexapp.agents.imdb://tt…, com.plexapp.agents.themoviedb://…,
// com.plexapp.agents.thetvdb://<show>/<season>/<episode>.
//
// Only metadata_items and metadata_item_settings are required. The other
// tables add optional data and may be missing: without accounts, the
// people are the account ids the watch state names; without tags and
// taggings there are no ids on other sites, without media_items and
// media_parts no file paths, without play_queue_generators no playlists,
// and without library_sections the source is plain "plex". A table that
// is there must be an ordinary table (not a view or virtual table) without
// computed columns or indexes on expressions.
//
// Playlist owners (an assumption, as Plex does not document it): account 1
// is the server's owner. A playlist with no row in metadata_item_accounts,
// or every playlist when that table is missing, is account 1's. It is
// imported only if that Plex person is mapped to a Muncher account; a
// playlist whose owner is not a known account is skipped and counted.
//
// The run's limit of titles and watch records counts the watch-state rows,
// the titles, and the playlists and their entries. Ids on other sites and
// file paths are capped per title (at most 10 each) and, like all text a
// run keeps, by its text budget.

const (
	plexMovie    = 1
	plexShow     = 2
	plexSeason   = 3
	plexEpisode  = 4
	plexTrack    = 10
	plexPlaylist = 15
	plexGUIDTag  = 314
)

var sqliteHeader = []byte("SQLite format 3\x00")

var (
	// ErrPlexFile means the path does not name a Plex database file Muncher may open.
	ErrPlexFile = errors.New("the path must be the full path of a copy of Plex's com.plexapp.plugins.library.db: an ordinary SQLite file of at most 8 GiB")
)

var collations sync.Once

// registerCollations lets the connection read tables whose indexes use
// Plex's own collations (its SQLite build has ICU and a natural sort). The
// queries here only look rows up by number and text equality, which these
// plain comparisons answer the same way.
func registerCollations() {
	collations.Do(func() {
		for _, name := range []string{"naturalsort", "icu_root"} {
			_ = msqlite.RegisterCollationUtf8(name, strings.Compare)
		}
	})
}

// checkPlexFile opens the file named by path and checks, on the handle,
// that it is an ordinary file of at most MaxPlexFile bytes with a SQLite
// header. The caller closes the handle.
func checkPlexFile(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "?#%") || strings.ContainsFunc(path, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return nil, ErrPlexFile
	}
	if runtime.GOOS == "windows" && networkPath(path) {
		return nil, ErrPlexFile
	}
	fh, err := fsroot.OpenRegular(path)
	if err != nil {
		return nil, ErrPlexFile
	}
	fi, err := fh.Stat()
	if err != nil || fi.Size() > maxPlexFile || fi.Size() < 512 {
		fh.Close()
		return nil, ErrPlexFile
	}
	head := make([]byte, len(sqliteHeader))
	if _, err := io.ReadFull(fh, head); err != nil || !bytes.Equal(head, sqliteHeader) {
		fh.Close()
		return nil, ErrPlexFile
	}
	return fh, nil
}

// networkPath reports whether a Windows path names a share on another
// computer or a device (\\host\share, \\?\UNC\…, \\.\…), which are refused:
// opening them would reach out over the network or to a device.
func networkPath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`) || strings.HasPrefix(p, `\/`) || strings.HasPrefix(p, `/\`)
}

// plexTables are the tables read, the required ones first. Each that is
// there must be an ordinary table: a view (or a virtual table) could
// compute rows of any size and number.
var plexTables = []string{"metadata_items", "metadata_item_settings", "accounts", "library_sections", "media_items",
	"media_parts", "tags", "taggings", "metadata_item_accounts", "play_queue_generators"}

// plexRequired is how many of plexTables, from the first, a file must have.
const plexRequired = 2

// plexOwner is the Plex account of the server's owner, whose playlists
// have no owner row.
const plexOwner = 1

// plexMaxValue is the longest text or blob SQLite produces on the
// connection (its default is 1 GB): a longer value is an error.
const plexMaxValue = 1 << 20

// plex reads a Plex database file.
type plex struct {
	path string
	// has names the tables the file has (set by open).
	has map[string]bool
}

// open opens the checked file in SQLite, read-only and immutable, and
// returns one connection to it with its limits set and its tables checked.
func (p *plex) open(ctx context.Context) (*sql.DB, *sql.Conn, *os.File, error) {
	fh, err := checkPlexFile(p.path)
	if err != nil {
		return nil, nil, nil, err
	}
	name := p.path
	switch runtime.GOOS {
	case "linux":
		// The file that was checked, not whatever the path names by now.
		name = fmt.Sprintf("/proc/self/fd/%d", fh.Fd())
	case "darwin":
		name = fmt.Sprintf("/dev/fd/%d", fh.Fd())
	}
	registerCollations()
	dsn := "file:" + name + "?mode=ro&immutable=1&_defensive=1&_pragma=query_only(1)&_pragma=trusted_schema(0)"
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		fh.Close()
		return nil, nil, nil, ErrPlexFile
	}
	d.SetMaxOpenConns(1)
	c, err := d.Conn(ctx)
	if err == nil {
		_, err = msqlite.Limit(c, sqlite3.SQLITE_LIMIT_LENGTH, plexMaxValue)
		if err == nil {
			p.has, err = checkPlexTables(ctx, c)
		}
		if err == nil && name == p.path {
			// Opened by its path again (Windows): it must still be the file
			// that was checked. Windows keeps an open file from being
			// renamed or replaced, so the checked handle, open until the
			// end, holds it in place.
			err = sameFile(fh, p.path)
		}
		if err != nil {
			c.Close()
		}
	}
	if err != nil {
		d.Close()
		fh.Close()
		return nil, nil, nil, err
	}
	return d, c, fh, nil
}

// sameFile checks that path still names the open file fh, unchanged.
func sameFile(fh *os.File, path string) error {
	a, err1 := fh.Stat()
	b, err2 := os.Stat(path)
	if err1 != nil || err2 != nil || !os.SameFile(a, b) || a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime()) {
		return ErrPlexFile
	}
	return nil
}

// errPlexSchema means the file is not shaped like Plex's database.
var errPlexSchema = errors.New("the file is not a Plex library database: a table Muncher reads is missing or is not an ordinary table")

// checkPlexTables returns the read tables the file has. It refuses a file
// without the required ones, or whose read tables are views or virtual
// tables, have computed (generated) columns or indexes on expressions (an
// index's stored value could stand in for the capped expression a query
// asks for).
func checkPlexTables(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	has := map[string]bool{}
	for i, name := range plexTables {
		var typ, ddl string
		err := c.QueryRowContext(ctx, `SELECT type, COALESCE(sql, '') FROM sqlite_schema WHERE name = ? COLLATE NOCASE AND type IN ('table', 'view')`, name).Scan(&typ, &ddl)
		if errors.Is(err, sql.ErrNoRows) && i >= plexRequired {
			continue // optional data
		}
		if err != nil || typ != "table" || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE TABLE") {
			return nil, errPlexSchema
		}
		var computed int
		if err := c.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_xinfo(?) WHERE hidden <> 0`, name).Scan(&computed); err != nil || computed > 0 {
			return nil, errPlexSchema
		}
		if err := c.QueryRowContext(ctx, `SELECT count(*) FROM pragma_index_list(?) il, pragma_index_xinfo(il.name) x WHERE x.cid = -2`, name).Scan(&computed); err != nil || computed > 0 {
			return nil, errPlexSchema
		}
		has[name] = true
	}
	return has, nil
}

// plexTime reads Plex's times: epoch seconds (or, in old files, text).
func plexTime(v any) *time.Time {
	var t time.Time
	switch x := v.(type) {
	case int64:
		if x <= 0 {
			return nil
		}
		t = time.Unix(x, 0)
	case float64:
		if x <= 0 {
			return nil
		}
		t = time.Unix(int64(x), 0)
	case []byte:
		return plexTime(string(x))
	case string:
		if n, err := strconv.ParseInt(x, 10, 64); err == nil {
			return plexTime(n)
		}
		var err error
		if t, err = time.Parse("2006-01-02 15:04:05", x); err != nil {
			return nil
		}
	case time.Time:
		t = x
	default:
		return nil
	}
	if t.Year() < 1971 || t.Year() > 9999 {
		return nil
	}
	t = t.UTC().Truncate(time.Millisecond)
	return &t
}

// plexIDs reads an id on another site from a guid or a guid tag.
func plexIDs(s string, kind domain.ItemKind, ids, show map[string]string) (season, episode int, numbered bool) {
	s, _, _ = strings.Cut(s, "?")
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || rest == "" {
		return 0, 0, false
	}
	provider := ""
	switch strings.TrimPrefix(scheme, "com.plexapp.agents.") {
	case "imdb":
		provider = domain.ProviderIMDb
	case "tmdb", "themoviedb":
		provider = domain.ProviderTMDb
	case "tvdb", "thetvdb":
		provider = domain.ProviderTVDB
	case "mbid", "musicbrainz":
		provider = domain.ProviderMusicBrainz
	default:
		return 0, 0, false
	}
	parts := strings.Split(rest, "/")
	id := cleanID(parts[0])
	if id == "" {
		return 0, 0, false
	}
	if provider == domain.ProviderMusicBrainz && kind != domain.ItemTrack {
		return 0, 0, false
	}
	// Older agents name an episode by its show, season and number.
	if strings.HasPrefix(scheme, "com.plexapp.agents.") && len(parts) == 3 && kind == domain.ItemEpisode {
		s, err1 := strconv.Atoi(parts[1])
		e, err2 := strconv.Atoi(parts[2])
		if err1 == nil && err2 == nil {
			show[provider] = id
			return s, e, true
		}
		return 0, 0, false
	}
	if len(parts) == 1 {
		ids[provider] = id
	}
	return 0, 0, false
}

func plexKind(t int) domain.ItemKind {
	switch t {
	case plexMovie:
		return domain.ItemMovie
	case plexShow:
		return domain.ItemShow
	case plexEpisode:
		return domain.ItemEpisode
	case plexTrack:
		return domain.ItemTrack
	}
	return ""
}

// inBatches runs fn over ids, 500 at a time.
func inBatches(ids []int64, fn func(placeholders string, args []any) error) error {
	for start := 0; start < len(ids); start += 500 {
		part := ids[start:min(start+500, len(ids))]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		if err := fn(strings.TrimSuffix(strings.Repeat("?,", len(part)), ","), args); err != nil {
			return err
		}
	}
	return nil
}

type plexRow struct {
	id, parent int64
	typ        int
	guid       string
	title      string
	year       int
	index      int64
}

// Fetch reads every person's watch state and playlists from the file.
func (p *plex) Fetch(ctx context.Context, progress func(float64)) (*Snapshot, error) {
	d, c, fh, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	defer d.Close()
	defer c.Close()
	snap := newSnapshot()
	snap.Label = clean(filepath.Base(p.path))
	snap.SourceKey = "plex"
	var section string
	if !p.has["library_sections"] {
		// No sections: the source is plain "plex".
	} else if err := c.QueryRowContext(ctx, `SELECT substr(COALESCE(uuid, ''), 1, 64) FROM library_sections ORDER BY id LIMIT 1`).Scan(&section); err == nil {
		if section = cleanID(section); section != "" {
			snap.SourceKey = "plex:" + section
		}
	}
	fail := func(what string, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrTooMany) {
			return err
		}
		return fmt.Errorf("reading the Plex database (%s): %v", what, err)
	}

	// People.
	accounts := map[int64]string{}
	people := `SELECT id, substr(COALESCE(name, ''), 1, 400) FROM accounts ORDER BY id LIMIT ?`
	if !p.has["accounts"] {
		// No accounts table: the people are those the watch state names.
		people = `SELECT DISTINCT account_id, '' FROM metadata_item_settings WHERE account_id IS NOT NULL ORDER BY account_id LIMIT ?`
	}
	rows, err := c.QueryContext(ctx, people, MaxUsers)
	if err != nil {
		return nil, fail("accounts", err)
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, fail("accounts", err)
		}
		if name = clean(name); name == "" {
			name = "Plex account " + strconv.FormatInt(id, 10)
		}
		if err := snap.text(len(name)); err != nil {
			rows.Close()
			return nil, err
		}
		accounts[id] = name
		snap.Users = append(snap.Users, User{ID: strconv.FormatInt(id, 10), Name: name})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fail("accounts", err)
	}
	progress(0.1)

	// Watch state, by guid.
	type setting struct {
		account   int64
		rating    sql.NullFloat64
		offset    int64
		count     int64
		lastAt    any
		guid      string
		hasRating bool
	}
	var settings []setting
	rows, err = c.QueryContext(ctx, `SELECT account_id, guid, rating, COALESCE(view_offset, 0), COALESCE(view_count, 0),
			CASE WHEN length(last_viewed_at) <= 32 THEN last_viewed_at END
		FROM metadata_item_settings
		WHERE guid IS NOT NULL AND guid <> '' AND length(guid) <= 512 AND (view_count > 0 OR view_offset > 0 OR rating > 0)
		LIMIT ?`, maxItems+1)
	if err != nil {
		return nil, fail("watch state", err)
	}
	for rows.Next() {
		var s setting
		var account sql.NullInt64
		if err := rows.Scan(&account, &s.guid, &s.rating, &s.offset, &s.count, &s.lastAt); err != nil {
			rows.Close()
			return nil, fail("watch state", err)
		}
		if _, ok := accounts[account.Int64]; !ok || !account.Valid {
			continue
		}
		if err := snap.count(1); err != nil {
			rows.Close()
			return nil, err
		}
		if err := snap.text(len(s.guid)); err != nil {
			rows.Close()
			return nil, err
		}
		s.account = account.Int64
		settings = append(settings, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fail("watch state", err)
	}
	progress(0.3)

	// The titles those records and the playlists name.
	items := map[int64]*plexRow{}
	byGUID := map[string][]int64{}
	scan := func(rows *sql.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var r plexRow
			var parent, year, index sql.NullInt64
			var guid, title sql.NullString
			if err := rows.Scan(&r.id, &r.typ, &parent, &guid, &title, &year, &index); err != nil {
				return err
			}
			if _, ok := items[r.id]; ok {
				continue
			}
			if err := snap.count(1); err != nil {
				return err
			}
			// The raw guid and title are held until the titles are built.
			if err := snap.text(len(guid.String) + len(title.String)); err != nil {
				return err
			}
			r.parent, r.guid, r.title, r.year = parent.Int64, guid.String, title.String, int(year.Int64)
			r.index = -1
			if index.Valid {
				r.index = index.Int64
			}
			items[r.id] = &r
			if r.guid != "" {
				byGUID[r.guid] = append(byGUID[r.guid], r.id)
			}
		}
		return rows.Err()
	}
	const cols = `SELECT id, metadata_type, parent_id, CASE WHEN length(guid) <= 512 THEN guid END, substr(title, 1, 400), year, "index"
		FROM metadata_items`
	rows, err = c.QueryContext(ctx, cols+` WHERE metadata_type IN (1, 2, 4, 10) AND guid IN (
		SELECT guid FROM metadata_item_settings WHERE guid IS NOT NULL AND (view_count > 0 OR view_offset > 0 OR rating > 0))
		LIMIT ?`, maxItems+1)
	if err != nil {
		return nil, fail("titles", err)
	}
	if err := scan(rows); err != nil {
		return nil, fail("titles", err)
	}
	if p.has["play_queue_generators"] {
		rows, err = c.QueryContext(ctx, cols+` WHERE id IN (SELECT metadata_item_id FROM play_queue_generators WHERE metadata_item_id > 0)
			LIMIT ?`, maxItems+1)
		if err != nil {
			return nil, fail("playlist titles", err)
		}
		if err := scan(rows); err != nil {
			return nil, fail("playlist titles", err)
		}
	}
	// Seasons and shows of episodes.
	for range 2 {
		var parents []int64
		for _, r := range items {
			if (r.typ == plexEpisode || r.typ == plexSeason) && r.parent > 0 && items[r.parent] == nil {
				parents = append(parents, r.parent)
			}
		}
		err := inBatches(parents, func(ph string, args []any) error {
			rows, err := c.QueryContext(ctx, cols+` WHERE id IN (`+ph+`)`, args...)
			if err != nil {
				return err
			}
			return scan(rows)
		})
		if err != nil {
			return nil, fail("shows", err)
		}
	}
	progress(0.5)

	// Ids on other sites and file paths.
	var ids []int64
	for id, r := range items {
		if plexKind(r.typ) != "" {
			ids = append(ids, id)
		}
	}
	// Neither counts against the run's limit of titles and watch records:
	// both are capped per title here and by the text budget.
	tagIDs, fileIDs := ids, ids
	if !p.has["tags"] || !p.has["taggings"] {
		tagIDs = nil
	}
	if !p.has["media_items"] || !p.has["media_parts"] {
		fileIDs = nil
	}
	tags := map[int64][]string{}
	err = inBatches(tagIDs, func(ph string, args []any) error {
		rows, err := c.QueryContext(ctx, `SELECT tg.metadata_item_id, t.tag FROM taggings tg JOIN tags t ON t.id = tg.tag_id
			WHERE t.tag_type = `+strconv.Itoa(plexGUIDTag)+` AND tg.metadata_item_id IN (`+ph+`) AND length(t.tag) <= 512 LIMIT 20000`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var tag sql.NullString
			if err := rows.Scan(&id, &tag); err != nil {
				return err
			}
			if len(tags[id]) < 10 && tag.String != "" {
				if err := snap.text(len(tag.String)); err != nil {
					return err
				}
				tags[id] = append(tags[id], tag.String)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fail("ids on other sites", err)
	}
	files := map[int64][]string{}
	err = inBatches(fileIDs, func(ph string, args []any) error {
		rows, err := c.QueryContext(ctx, `SELECT mi.metadata_item_id, mp.file FROM media_parts mp
			JOIN media_items mi ON mi.id = mp.media_item_id
			WHERE mi.metadata_item_id IN (`+ph+`) AND mp.file IS NOT NULL AND mp.file <> '' AND length(mp.file) <= 4096 LIMIT 20000`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var file string
			if err := rows.Scan(&id, &file); err != nil {
				return err
			}
			if len(files[id]) < 10 && len(file) <= maxPath {
				if err := snap.text(len(file)); err != nil {
					return err
				}
				files[id] = append(files[id], file)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fail("file paths", err)
	}
	progress(0.7)

	str := func(id int64) string { return strconv.FormatInt(id, 10) }
	for id, r := range items {
		kind := plexKind(r.typ)
		if kind == "" {
			continue
		}
		it := &Item{ID: str(id), Kind: kind, Title: clean(r.title), Year: r.year, IDs: map[string]string{}, Paths: files[id]}
		show := map[string]string{}
		gs, ge, numbered := plexIDs(r.guid, kind, it.IDs, show)
		for _, t := range tags[id] {
			plexIDs(t, kind, it.IDs, show)
		}
		if kind == domain.ItemEpisode {
			if season := items[r.parent]; season != nil && season.typ == plexSeason && r.index >= 0 && season.index >= 0 {
				it.Season, it.Episode, it.HasNumbers = int(season.index), int(r.index), true
				if s := items[season.parent]; s != nil && s.typ == plexShow {
					it.SeriesID, it.SeriesName = str(s.id), clean(s.title)
				}
			} else if numbered {
				it.Season, it.Episode, it.HasNumbers = gs, ge, true
			}
			if len(show) > 0 {
				it.ShowIDs = show
			}
		}
		if err := snap.text(itemText(it)); err != nil {
			return nil, err
		}
		snap.Items[it.ID] = it
	}
	for _, s := range settings {
		st := State{PlayCount: int(max(s.count, 0)), Played: s.count > 0, PositionMs: max(s.offset, 0), LastPlayed: plexTime(s.lastAt)}
		if s.rating.Valid {
			switch r := s.rating.Float64; {
			case r >= 8:
				st.Rating = domain.RatingUp
			case r > 0 && r <= 4:
				st.Rating = domain.RatingDown
			}
		}
		uid := str(s.account)
		made := 0
		for _, id := range byGUID[s.guid] {
			if it := snap.Items[str(id)]; it != nil {
				// The first is counted with its watch-state row. More titles
				// with one guid (a film in two libraries) are rare, but a
				// crafted file could multiply rows by them: those count.
				if made++; made > 1 {
					if err := snap.count(1); err != nil {
						return nil, err
					}
				}
				st.ItemID = it.ID
				snap.States[uid] = append(snap.States[uid], st)
			}
		}
	}
	progress(0.8)

	if !p.has["play_queue_generators"] {
		// No playlist entries: no playlists.
		progress(1)
		return snap, nil
	}

	// Playlists of the people's own making. One without an owner row is
	// the server owner's (see the top of this file).
	type list struct {
		id    int64
		name  string
		owner int64
	}
	var lists []list
	owner := strconv.Itoa(plexOwner)
	if p.has["metadata_item_accounts"] {
		owner = `COALESCE((SELECT a.account_id FROM metadata_item_accounts a WHERE a.metadata_item_id = p.id ORDER BY a.id LIMIT 1), ` + owner + `)`
	}
	rows, err = c.QueryContext(ctx, `SELECT p.id, substr(COALESCE(p.title, ''), 1, 400), `+owner+`
		FROM metadata_items p WHERE p.metadata_type = ? ORDER BY p.id LIMIT ?`, plexPlaylist, MaxUsers*maxPlaylistsPerUser)
	if err != nil {
		return nil, fail("playlists", err)
	}
	for rows.Next() {
		var l list
		if err := rows.Scan(&l.id, &l.name, &l.owner); err != nil {
			rows.Close()
			return nil, fail("playlists", err)
		}
		if err := snap.count(1); err != nil {
			rows.Close()
			return nil, err
		}
		if _, ok := accounts[l.owner]; !ok {
			// Its owner is not a known account: it is given to no one.
			snap.Ownerless++
			continue
		}
		lists = append(lists, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fail("playlists", err)
	}
	perOwner := map[int64]int{}
	for _, l := range lists {
		if perOwner[l.owner] >= maxPlaylistsPerUser {
			continue
		}
		pl := Playlist{ID: str(l.id), Name: clean(l.name)}
		if err := snap.text(len(pl.ID) + len(pl.Name)); err != nil {
			return nil, err
		}
		rows, err := c.QueryContext(ctx, `SELECT metadata_item_id FROM play_queue_generators
			WHERE playlist_id = ? AND metadata_item_id > 0 ORDER BY "order", id LIMIT ?`, l.id, domain.MaxPlaylistEntries)
		if err != nil {
			return nil, fail("playlist entries", err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, fail("playlist entries", err)
			}
			if err := snap.count(1); err != nil {
				rows.Close()
				return nil, err
			}
			if err := snap.text(len(str(id))); err != nil {
				rows.Close()
				return nil, err
			}
			pl.Items = append(pl.Items, str(id))
			if snap.Items[str(id)] == nil {
				// A kind that is not imported: kept so it is counted as skipped.
				snap.Items[str(id)] = &Item{ID: str(id)}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fail("playlist entries", err)
		}
		if len(pl.Items) == 0 {
			// Smart playlists keep a query, not entries: they are not imported.
			continue
		}
		perOwner[l.owner]++
		uid := str(l.owner)
		snap.Playlists[uid] = append(snap.Playlists[uid], pl)
	}
	progress(1)
	return snap, nil
}
