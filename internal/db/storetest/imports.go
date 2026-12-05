package storetest

import (
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// testImports: import runs are stored, listed newest first, updated and
// deleted; playlist links are kept per source, playlist and person and go
// with the playlist or the person; the catalogue reads titles, their ids on
// other sites and their files.
func testImports(t *testing.T, s db.Store) {
	c := ctx()
	owner := newUser("owner", domain.RoleOwner)
	ann := newUser("ann", domain.RoleUser)
	must(t, s.Users().Create(c, owner))
	must(t, s.Users().Create(c, ann))
	now := db.Now()

	first := &domain.ImportRun{ID: db.NewID(), SourceKind: domain.ImportJellyfin, Label: "jf.lan",
		Settings: `{"address":"http://jf.lan:8096"}`, State: domain.ImportPreviewing, CreatedBy: owner.ID,
		CreatedAt: now, UpdatedAt: now}
	second := &domain.ImportRun{ID: db.NewID(), SourceKind: domain.ImportPlex, Label: "library.db",
		Settings: `{}`, State: domain.ImportPreviewing, CreatedAt: now.Add(time.Second), UpdatedAt: now}
	must(t, s.Imports().InsertRun(c, first))
	must(t, s.Imports().InsertRun(c, second))
	if err := s.Imports().InsertRun(c, &domain.ImportRun{ID: db.NewID(), SourceKind: "kodi", State: domain.ImportPreviewing,
		CreatedAt: now, UpdatedAt: now}); err == nil {
		t.Fatal("an unknown source was stored")
	}

	list, err := s.Imports().ListRuns(c, 10)
	must(t, err)
	if len(list) != 2 || list[0].ID != second.ID || list[1].CreatedBy != owner.ID || list[0].CreatedBy != "" {
		t.Fatalf("list: %+v", list)
	}
	if l, _ := s.Imports().ListRuns(c, 1); len(l) != 1 {
		t.Fatalf("limit: %d", len(l))
	}

	done := now.Add(time.Minute)
	first.SourceKey, first.State, first.Report, first.JobID = "jellyfin:abc", domain.ImportPreviewed, `{"users":[]}`, "job-1"
	first.UpdatedAt, first.FinishedAt = done, &done
	must(t, s.Imports().UpdateRun(c, first))
	got, err := s.Imports().GetRun(c, first.ID)
	must(t, err)
	if got.SourceKey != "jellyfin:abc" || got.State != domain.ImportPreviewed || got.Report != `{"users":[]}` ||
		got.JobID != "job-1" || got.FinishedAt == nil || !got.FinishedAt.Equal(done) || got.Label != "jf.lan" ||
		got.SourceKind != domain.ImportJellyfin || !got.CreatedAt.Equal(now) {
		t.Fatalf("updated run: %+v", got)
	}
	wantErr(t, s.Imports().UpdateRun(c, &domain.ImportRun{ID: db.NewID(), State: domain.ImportFailed}), db.ErrNotFound)
	_, err = s.Imports().GetRun(c, "not-an-id")
	wantErr(t, err, db.ErrNotFound)

	// The maker's account going away keeps the run.
	maker := newUser("maker", domain.RoleOwner)
	must(t, s.Users().Create(c, maker))
	third := &domain.ImportRun{ID: db.NewID(), SourceKind: domain.ImportEmby, State: domain.ImportFailed,
		CreatedBy: maker.ID, CreatedAt: now, UpdatedAt: now}
	must(t, s.Imports().InsertRun(c, third))
	must(t, s.Users().Delete(c, maker.ID))
	if got, err := s.Imports().GetRun(c, third.ID); err != nil || got.CreatedBy != "" {
		t.Fatalf("run of a deleted maker: %+v %v", got, err)
	}
	must(t, s.Imports().DeleteRun(c, third.ID))
	wantErr(t, s.Imports().DeleteRun(c, third.ID), db.ErrNotFound)

	// Links: one per source, source playlist and person.
	pl := &domain.Playlist{UserID: ann.ID, Name: "Road trip"}
	must(t, s.Playlists().Insert(c, pl))
	pl2 := &domain.Playlist{UserID: ann.ID, Name: "Road trip (2)"}
	must(t, s.Playlists().Insert(c, pl2))
	_, err = s.Imports().Link(c, "jellyfin:abc", "p1", ann.ID)
	wantErr(t, err, db.ErrNotFound)
	must(t, s.Imports().SetLink(c, &domain.ImportLink{SourceKey: "jellyfin:abc", SourcePlaylist: "p1", UserID: ann.ID,
		PlaylistID: pl.ID, UpdatedAt: now}))
	if id, err := s.Imports().Link(c, "jellyfin:abc", "p1", ann.ID); err != nil || id != pl.ID {
		t.Fatalf("link: %q %v", id, err)
	}
	must(t, s.Imports().SetLink(c, &domain.ImportLink{SourceKey: "jellyfin:abc", SourcePlaylist: "p1", UserID: ann.ID,
		PlaylistID: pl2.ID, UpdatedAt: now}))
	if id, _ := s.Imports().Link(c, "jellyfin:abc", "p1", ann.ID); id != pl2.ID {
		t.Fatalf("relinked: %q", id)
	}
	if _, err := s.Imports().Link(c, "jellyfin:abc", "p1", owner.ID); err == nil {
		t.Fatal("another person's link")
	}
	if _, err := s.Imports().Link(c, "emby:abc", "p1", ann.ID); err == nil {
		t.Fatal("another source's link")
	}
	if n, _ := s.Imports().CountLinks(c, "jellyfin:abc"); n != 1 {
		t.Fatalf("count links: %d", n)
	}
	// Deleting the playlist forgets the link.
	must(t, s.Playlists().Delete(c, pl2.ID))
	_, err = s.Imports().Link(c, "jellyfin:abc", "p1", ann.ID)
	wantErr(t, err, db.ErrNotFound)

	// The catalogue.
	movies := newLibrary(t, s, domain.LibraryMovies, "/m")
	shows := newLibrary(t, s, domain.LibraryShows, "/tv")
	movie := insertTitled(t, s, movies, domain.ItemMovie, "movie:heat", "Heat", "", "")
	movie.Year, movie.OriginalTitle, movie.MatchState = ip(1995), "Heat (original)", domain.MatchManual
	must(t, s.Items().UpdateNaming(c, movie))
	must(t, s.Metadata().UpdateItem(c, movie))
	must(t, s.Metadata().SetExternalIDs(c, movie.ID, map[string]string{"tmdb": "949", "imdb": "tt0113277", "fanart": "x"}))
	addFile(t, s, movies, movie, "/m/Heat (1995)/Heat.mkv", "h1")
	show := insertTitled(t, s, shows, domain.ItemShow, "show:x", "The Show", "", "")
	season := insertTitled(t, s, shows, domain.ItemSeason, "show:x:s1", "Season 1", show.ID, show.ID)
	ep := newItem(shows, domain.ItemEpisode, "show:x:s1e2", "Two", season.ID, show.ID)
	ep.ParentIndexNumber, ep.IndexNumber, ep.IndexNumberEnd = ip(1), ip(2), ip(3)
	must(t, s.Items().Insert(c, ep))
	addFile(t, s, shows, ep, "/tv/The Show/S01E02-E03.mkv", "h2")

	cat, err := s.Imports().Catalog(c)
	must(t, err)
	byID := map[string]domain.ImportCatalogItem{}
	for _, it := range cat.Items {
		byID[it.ID] = it
	}
	if len(cat.Items) != 3 {
		t.Fatalf("catalogue items (no seasons): %+v", cat.Items)
	}
	if m := byID[movie.ID]; m.Kind != domain.ItemMovie || m.Title != "Heat" || m.OriginalTitle != "Heat (original)" ||
		m.Year == nil || *m.Year != 1995 || m.ShowID != "" {
		t.Fatalf("movie: %+v", m)
	}
	if e := byID[ep.ID]; e.ShowID != show.ID || e.Season == nil || *e.Season != 1 || e.Episode == nil || *e.Episode != 2 ||
		e.EpisodeEnd == nil || *e.EpisodeEnd != 3 {
		t.Fatalf("episode: %+v", e)
	}
	if len(cat.ExternalIDs) != 2 { // not fanart
		t.Fatalf("external ids: %+v", cat.ExternalIDs)
	}
	paths := map[string]string{}
	for _, p := range cat.Paths {
		paths[p.Path] = p.ItemID
	}
	if len(paths) != 2 || paths["/m/Heat (1995)/Heat.mkv"] != movie.ID || paths["/tv/The Show/S01E02-E03.mkv"] != ep.ID {
		t.Fatalf("paths: %+v", cat.Paths)
	}
}
