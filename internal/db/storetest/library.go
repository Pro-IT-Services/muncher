package storetest

import (
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func ip(n int) *int       { return &n }
func i64p(n int64) *int64 { return &n }

func newLibrary(t *testing.T, s db.Store, kind domain.LibraryKind, paths ...string) *domain.Library {
	t.Helper()
	now := db.Now()
	l := &domain.Library{ID: db.NewID(), Name: "Lib " + string(kind), Kind: kind, CreatedAt: now, UpdatedAt: now, Paths: paths}
	must(t, s.Libraries().Insert(ctx(), l))
	return l
}

func newItem(lib *domain.Library, kind domain.ItemKind, key, title string, parent, show string) *domain.Item {
	now := db.Now()
	return &domain.Item{
		ID: db.NewID(), LibraryID: lib.ID, Kind: kind, ParentID: parent, ShowID: show, GroupKey: key,
		Title: title, SortTitle: title, AddedAt: now, UpdatedAt: now,
	}
}

// addFile gives an item a version with one present file.
func addFile(t *testing.T, s db.Store, lib *domain.Library, it *domain.Item, path, hash string) (*domain.Version, *domain.MediaFile) {
	t.Helper()
	now := db.Now()
	v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: path, CreatedAt: now}
	must(t, s.Media().InsertVersion(ctx(), v))
	f := &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: 1, Path: path,
		Size: 1000, Mtime: now, ContentHash: hash, CreatedAt: now, UpdatedAt: now}
	must(t, s.Media().InsertFile(ctx(), f))
	return v, f
}

func testLibraries(t *testing.T, s db.Store) {
	l := newLibrary(t, s, domain.LibraryMovies, "/media/b", "/media/a")
	got, err := s.Libraries().Get(ctx(), l.ID)
	must(t, err)
	if got.Kind != domain.LibraryMovies || got.WriteMode != "readonly" || len(got.Paths) != 2 || got.Paths[0] != "/media/a" {
		t.Fatalf("library: %+v", got)
	}
	jsonEqual(t, got.Settings, `{}`)
	newLibrary(t, s, domain.LibraryShows, "/media/tv")

	got.Name, got.Settings, got.UpdatedAt = "Films", `{"scanIntervalHours":6}`, db.Now()
	must(t, s.Libraries().Update(ctx(), got))
	must(t, s.Libraries().SetPaths(ctx(), l.ID, []string{"/media/c"}))
	must(t, s.Libraries().SetScanned(ctx(), l.ID, db.Now()))
	list, err := s.Libraries().List(ctx())
	must(t, err)
	if len(list) != 2 {
		t.Fatalf("List = %d", len(list))
	}
	var films *domain.Library
	for _, x := range list {
		if x.ID == l.ID {
			films = x
		}
	}
	if films == nil || films.Name != "Films" || len(films.Paths) != 1 || films.Paths[0] != "/media/c" || films.LastScanAt == nil {
		t.Fatalf("updated library: %+v", films)
	}
	all, err := s.Libraries().AllPaths(ctx())
	must(t, err)
	if len(all) != 2 {
		t.Fatalf("AllPaths = %d", len(all))
	}
	wantErr(t, s.Libraries().SetPaths(ctx(), l.ID, []string{"/x", "/x"}), db.ErrConflict)
	must(t, s.Libraries().Delete(ctx(), l.ID))
	_, err = s.Libraries().Get(ctx(), l.ID)
	wantErr(t, err, db.ErrNotFound)
	wantErr(t, s.Libraries().Delete(ctx(), l.ID), db.ErrNotFound)

	// Anime and documentary libraries (movies and shows together) are kinds
	// like the others; an unknown kind is refused by the database.
	for _, k := range []domain.LibraryKind{domain.LibraryAnime, domain.LibraryDocumentaries} {
		m := newLibrary(t, s, k, "/media/"+string(k))
		if got, err := s.Libraries().Get(ctx(), m.ID); err != nil || got.Kind != k {
			t.Fatalf("%s library: %+v %v", k, got, err)
		}
	}

	// A mixed library lists its movies and shows together, or one kind.
	anime := newLibrary(t, s, domain.LibraryAnime, "/media/anime2")
	viewer := newUser("mixed-viewer", domain.RoleOwner)
	must(t, s.Users().Create(ctx(), viewer))
	film := newItem(anime, domain.ItemMovie, "movie:your name:2016", "Your Name.", "", "")
	must(t, s.Items().Insert(ctx(), film))
	addFile(t, s, anime, film, "/media/anime2/Your Name.mkv", "yn")
	series := newItem(anime, domain.ItemShow, "show:frieren", "Frieren", "", "")
	must(t, s.Items().Insert(ctx(), series))
	sea := newItem(anime, domain.ItemSeason, "season:frieren:1", "Season 1", series.ID, series.ID)
	sea.IndexNumber = ip(1)
	must(t, s.Items().Insert(ctx(), sea))
	ep := newItem(anime, domain.ItemEpisode, "episode:frieren:1:1", "Episode 1", sea.ID, series.ID)
	ep.IndexNumber, ep.ParentIndexNumber = ip(1), ip(1)
	must(t, s.Items().Insert(ctx(), ep))
	addFile(t, s, anime, ep, "/media/anime2/Frieren/01.mkv", "fr1")
	must(t, s.Items().RefreshAvailability(ctx(), anime.ID))
	for _, c := range []struct {
		kind domain.ItemKind
		want int
	}{{"", 2}, {domain.ItemMovie, 1}, {domain.ItemShow, 1}} {
		cards, err := s.Items().TopCardsOfKind(ctx(), viewer.ID, anime.ID, c.kind, db.SortTitle, "", 10, 0)
		must(t, err)
		n, err := s.Items().CountTopOfKind(ctx(), viewer.ID, anime.ID, c.kind, "")
		must(t, err)
		if len(cards) != c.want || n != int64(c.want) {
			t.Fatalf("mixed library, kind %q: %d cards, count %d", c.kind, len(cards), n)
		}
		if c.kind == domain.ItemShow && cards[0].EpisodeCount != 1 {
			t.Fatalf("show card without its episodes: %+v", cards[0])
		}
	}
	// Cards by id count a show's episodes too (they sit under its seasons).
	byID, err := s.Items().Cards(ctx(), viewer.ID, []string{series.ID, sea.ID})
	must(t, err)
	if len(byID) != 2 || byID[0].EpisodeCount != 1 || byID[0].UnplayedCount != 1 || byID[1].EpisodeCount != 1 {
		t.Fatalf("cards by id: show and season episode counts: %+v %+v", byID[0], byID[len(byID)-1])
	}
	bad := &domain.Library{ID: db.NewID(), Name: "Bad", Kind: "cartoons", CreatedAt: db.Now(), UpdatedAt: db.Now(), Paths: []string{"/media/bad"}}
	if err := s.Libraries().Insert(ctx(), bad); err == nil {
		t.Fatal("a library of an unknown kind was stored")
	}
}

func testCatalogue(t *testing.T, s db.Store) {
	movies := newLibrary(t, s, domain.LibraryMovies, "/m")
	tv := newLibrary(t, s, domain.LibraryShows, "/tv")
	user := newUser("viewer", domain.RoleUser)
	must(t, s.Users().Create(ctx(), user))

	// A movie with two versions.
	movie := newItem(movies, domain.ItemMovie, "movie:alien:1979", "Alien", "", "")
	movie.Year = ip(1979)
	must(t, s.Items().Insert(ctx(), movie))
	wantErr(t, s.Items().Insert(ctx(), newItem(movies, domain.ItemMovie, "movie:alien:1979", "Dup", "", "")), db.ErrConflict)
	v1, f1 := addFile(t, s, movies, movie, "/m/Alien (1979)/Alien (1979) - 1080p.mkv", "h1")
	_, _ = addFile(t, s, movies, movie, "/m/Alien (1979)/Alien (1979) - 2160p.mkv", "h2")
	got, err := s.Items().GetByGroupKey(ctx(), movies.ID, "movie:alien:1979")
	must(t, err)
	if got.ID != movie.ID || got.Year == nil || *got.Year != 1979 || got.Available {
		t.Fatalf("movie: %+v", got)
	}

	// A show with one season and two episodes.
	show := newItem(tv, domain.ItemShow, "show:lost", "Lost", "", "")
	must(t, s.Items().Insert(ctx(), show))
	season := newItem(tv, domain.ItemSeason, "season:lost:1", "Season 1", show.ID, show.ID)
	season.IndexNumber = ip(1)
	must(t, s.Items().Insert(ctx(), season))
	var eps []*domain.Item
	for n := 2; n >= 1; n-- {
		ep := newItem(tv, domain.ItemEpisode, "episode:lost:1:"+string(rune('0'+n)), "Episode", season.ID, show.ID)
		ep.IndexNumber, ep.ParentIndexNumber, ep.RuntimeMs = ip(n), ip(1), i64p(2_700_000)
		must(t, s.Items().Insert(ctx(), ep))
		addFile(t, s, tv, ep, "/tv/Lost/S01E0"+string(rune('0'+n))+".mkv", "e"+string(rune('0'+n)))
		eps = append([]*domain.Item{ep}, eps...)
	}

	must(t, s.Items().RefreshAvailability(ctx(), movies.ID))
	must(t, s.Items().RefreshAvailability(ctx(), tv.ID))
	got, _ = s.Items().Get(ctx(), show.ID)
	if !got.Available {
		t.Fatal("show should be available")
	}

	// Streams and chapters.
	streams := []*domain.Stream{
		{Index: 0, Kind: "video", Codec: "hevc", Width: ip(3840), Height: ip(2160), FrameRate: func() *float64 { f := 23.976; return &f }(),
			HDRFormat: "HDR10", BitDepth: ip(10), Default: true},
		{Index: 1, Kind: "audio", Codec: "eac3", Language: "eng", Channels: ip(6), ChannelLayout: "5.1(side)", Default: true},
		{Index: 2, Kind: "subtitle", Codec: "subrip", Language: "slk", Forced: true},
		{Index: 0, Kind: "subtitle", Codec: "subrip", Language: "ces", External: true, ExternalPath: "/m/Alien (1979)/Alien (1979).cs.srt"},
	}
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Media().ReplaceStreams(ctx(), f1.ID, streams) }))
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Media().ReplaceStreams(ctx(), f1.ID, streams) })) // idempotent
	ls, err := s.Media().ListStreams(ctx(), f1.ID)
	must(t, err)
	if len(ls) != 4 || ls[0].Codec != "hevc" || *ls[0].FrameRate != 23.976 || !ls[0].Default || ls[3].ExternalPath == "" || !ls[2].Forced {
		t.Fatalf("streams: %+v", ls[0])
	}
	st, err := s.Media().GetStream(ctx(), ls[1].ID)
	must(t, err)
	if st.Channels == nil || *st.Channels != 6 {
		t.Fatalf("stream: %+v", st)
	}
	must(t, s.Media().ReplaceChapters(ctx(), f1.ID, []*domain.Chapter{{Index: 0, StartMs: 0, EndMs: 60000, Title: "Opening"}, {Index: 1, StartMs: 60000, EndMs: 120000}}))
	ch, err := s.Media().ListChapters(ctx(), f1.ID)
	must(t, err)
	if len(ch) != 2 || ch[0].Title != "Opening" {
		t.Fatalf("chapters: %+v", ch)
	}

	// Probe data on the file and version.
	f1.Container, f1.DurationMs, f1.Probe, f1.ProbedAt = "matroska", i64p(7_000_000), `{"format":{"x":1}}`, func() *time.Time { n := db.Now(); return &n }()
	must(t, s.Media().UpdateFileProbe(ctx(), f1))
	v1.Label, v1.Height, v1.VideoCodec, v1.DurationMs = "1080p HEVC", ip(1080), "hevc", i64p(7_000_000)
	must(t, s.Media().UpdateVersionMedia(ctx(), v1))
	vs, err := s.Media().ListVersions(ctx(), movie.ID)
	must(t, err)
	if len(vs) != 2 || vs[0].ID != v1.ID || vs[0].Label != "1080p HEVC" {
		t.Fatalf("versions (tallest first): %+v", vs[0])
	}
	gf, err := s.Media().GetFile(ctx(), f1.ID)
	must(t, err)
	if gf.Container != "matroska" || gf.ProbedAt == nil {
		t.Fatalf("file probe: %+v", gf)
	}
	jsonEqual(t, gf.Probe, `{"format":{"x":1}}`)

	// Browse cards and watch state.
	top, err := s.Items().TopCards(ctx(), user.ID, tv.ID, db.SortTitle, "", 10, 0)
	must(t, err)
	if len(top) != 1 || top[0].EpisodeCount != 2 || top[0].UnplayedCount != 2 {
		t.Fatalf("show card: %+v", top)
	}
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: user.ID, ItemID: eps[0].ID, Played: true, PlayCount: 1, UpdatedAt: db.Now()}))
	last := db.Now()
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: user.ID, ItemID: eps[1].ID, PositionMs: 600_000, LastPlayedAt: &last, UpdatedAt: last}))
	top, _ = s.Items().TopCards(ctx(), user.ID, tv.ID, db.SortTitle, "", 10, 0)
	if top[0].UnplayedCount != 1 {
		t.Fatalf("unplayed after watching one: %+v", top[0])
	}
	kids, err := s.Items().ChildCards(ctx(), user.ID, season.ID)
	must(t, err)
	if len(kids) != 2 || *kids[0].IndexNumber != 1 || !kids[0].Played || kids[1].PositionMs != 600_000 {
		t.Fatalf("episode cards: %+v %+v", kids[0], kids[1])
	}
	seasons, _ := s.Items().ChildCards(ctx(), user.ID, show.ID)
	if len(seasons) != 1 || seasons[0].EpisodeCount != 2 || seasons[0].UnplayedCount != 1 {
		t.Fatalf("season card: %+v", seasons)
	}
	cw, err := s.Items().ContinueWatching(ctx(), user.ID, 10)
	must(t, err)
	if len(cw) != 1 || cw[0].ID != eps[1].ID || cw[0].ShowTitle != "Lost" || cw[0].LastPlayedAt == nil {
		t.Fatalf("continue watching: %+v", cw)
	}
	recent, err := s.Items().RecentlyAdded(ctx(), user.ID, 10)
	must(t, err)
	if len(recent) != 3 {
		t.Fatalf("recently added = %d", len(recent))
	}
	n, _ := s.Items().CountTop(ctx(), user.ID, movies.ID, "")
	if n != 1 {
		t.Fatalf("CountTop = %d", n)
	}
	for _, sort := range []string{db.SortAdded, db.SortYear} {
		if c, err := s.Items().TopCards(ctx(), user.ID, movies.ID, sort, "", 10, 0); err != nil || len(c) != 1 {
			t.Fatalf("sort %s: %v %v", sort, c, err)
		}
	}

	// A missing file makes its item unavailable but keeps everything.
	_, epFile := firstFile(t, s, eps[1].ID)
	must(t, s.Media().MarkFileMissing(ctx(), epFile.ID, db.Now()))
	must(t, s.Items().RefreshAvailability(ctx(), tv.ID))
	kids, _ = s.Items().ChildCards(ctx(), user.ID, season.ID)
	if len(kids) != 1 {
		t.Fatalf("missing episode still listed: %d", len(kids))
	}
	c, _ := s.Libraries().Counts(ctx(), tv.ID)
	if c.Episodes != 1 || c.Files != 2 || c.MissingFiles != 1 || c.Shows != 1 {
		t.Fatalf("counts: %+v", c)
	}
	found, err := s.Media().FindMissingByHash(ctx(), tv.ID, epFile.ContentHash, epFile.Size)
	must(t, err)
	if found.ID != epFile.ID {
		t.Fatal("move detection did not find the missing file")
	}
	// It reappears elsewhere: same row, new path, watch state untouched.
	must(t, s.Media().MoveFile(ctx(), epFile.ID, "/tv/Lost/Season 1/S01E02.mkv", epFile.VersionID, 1, db.Now()))
	must(t, s.Items().RefreshAvailability(ctx(), tv.ID))
	ud, err := s.UserData().Get(ctx(), user.ID, eps[1].ID)
	must(t, err)
	if ud.PositionMs != 600_000 {
		t.Fatalf("watch state lost: %+v", ud)
	}
	_, err = s.Media().FindMissingByHash(ctx(), tv.ID, epFile.ContentHash, epFile.Size)
	wantErr(t, err, db.ErrNotFound)

	// Copying watch state to a replacement item.
	repl := newItem(tv, domain.ItemEpisode, "episode:lost:1:2b", "Episode", season.ID, show.ID)
	must(t, s.Items().Insert(ctx(), repl))
	must(t, s.UserData().Copy(ctx(), eps[1].ID, repl.ID))
	ud, err = s.UserData().Get(ctx(), user.ID, repl.ID)
	must(t, err)
	if ud.PositionMs != 600_000 {
		t.Fatalf("copied state: %+v", ud)
	}

	// Explicit cleanup removes only unavailable items.
	must(t, s.Items().RefreshAvailability(ctx(), tv.ID))
	removed, err := s.Items().DeleteUnavailable(ctx(), tv.ID)
	must(t, err)
	if removed != 1 { // the replacement has no files
		t.Fatalf("removed %d, want 1", removed)
	}
	if _, err := s.Items().Get(ctx(), eps[1].ID); err != nil {
		t.Fatalf("available episode was removed: %v", err)
	}
	wantErr(t, s.Media().InsertFile(ctx(), &domain.MediaFile{ID: db.NewID(), VersionID: v1.ID, LibraryID: movies.ID,
		PartIndex: 1, Path: f1.Path, ContentHash: "x", CreatedAt: db.Now(), UpdatedAt: db.Now()}), db.ErrConflict)

	// Deleting a library removes its catalogue.
	must(t, s.Libraries().Delete(ctx(), tv.ID))
	_, err = s.Items().Get(ctx(), show.ID)
	wantErr(t, err, db.ErrNotFound)
}

func firstFile(t *testing.T, s db.Store, itemID string) (*domain.Version, *domain.MediaFile) {
	t.Helper()
	vs, err := s.Media().ListVersions(ctx(), itemID)
	must(t, err)
	fs, err := s.Media().ListFilesByVersion(ctx(), vs[0].ID)
	must(t, err)
	return vs[0], fs[0]
}
