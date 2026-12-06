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
	rt := int64(10_200_000)
	movie.RuntimeMs = &rt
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
		m.Year == nil || *m.Year != 1995 || m.ShowID != "" || m.RuntimeMs == nil || *m.RuntimeMs != rt {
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

	// Merged watch state is written over the row as it was read.
	next := &domain.UserItemData{UserID: ann.ID, ItemID: movie.ID, Played: true, PlayCount: 2, LastPlayedAt: &done, UpdatedAt: now}
	if ok, err := s.Imports().WriteUserData(c, next, nil); err != nil || !ok {
		t.Fatalf("first write: %v %v", ok, err)
	}
	cur, err := s.UserData().Get(c, ann.ID, movie.ID)
	must(t, err)
	if !cur.Played || cur.PlayCount != 2 || cur.LastPlayedAt == nil || !cur.LastPlayedAt.Equal(done) {
		t.Fatalf("written: %+v", cur)
	}
	again := *cur
	again.PlayCount, again.UpdatedAt = 3, now.Add(time.Hour)
	if ok, err := s.Imports().WriteUserData(c, &again, cur); err != nil || !ok {
		t.Fatalf("write over the row as read: %v %v", ok, err)
	}
	if got, _ := s.UserData().Get(c, ann.ID, movie.ID); got.PlayCount != 3 {
		t.Fatalf("second write: %+v", got)
	}
	// A row changed since it was read (a player saved a place) is left as
	// it is, and so is a row that appeared after none was read.
	stale := again
	stale.PositionMs, stale.UpdatedAt = 1, now.Add(2*time.Hour)
	if ok, err := s.Imports().WriteUserData(c, &stale, cur); err != nil || ok {
		t.Fatalf("write over a changed row: %v %v", ok, err)
	}
	if ok, err := s.Imports().WriteUserData(c, &stale, nil); err != nil || ok {
		t.Fatalf("write over a row that appeared: %v %v", ok, err)
	}
	if got, _ := s.UserData().Get(c, ann.ID, movie.ID); got.PlayCount != 3 || got.PositionMs != 0 {
		t.Fatalf("changed row overwritten: %+v", got)
	}

	// Thumbs only where there are none.
	if ok, err := s.Imports().AddRating(c, ann.ID, movie.ID, domain.RatingDown, now); err != nil || !ok {
		t.Fatalf("first thumb: %v %v", ok, err)
	}
	if ok, err := s.Imports().AddRating(c, ann.ID, movie.ID, domain.RatingUp, now); err != nil || ok {
		t.Fatalf("second thumb: %v %v", ok, err)
	}
	if r, _ := s.Recommend().Rating(c, ann.ID, movie.ID); r != domain.RatingDown {
		t.Fatalf("thumb kept: %d", r)
	}

	// Runs waiting for their job, and setting the job only while they wait.
	busy, err := s.Imports().BusyRuns(c)
	must(t, err)
	if len(busy) != 1 || busy[0].ID != second.ID {
		t.Fatalf("busy runs: %+v", busy)
	}
	must(t, s.Imports().SetJob(c, second.ID, "job-2"))
	must(t, s.Imports().SetJob(c, first.ID, "job-9")) // previewed: left alone
	if got, _ := s.Imports().GetRun(c, second.ID); got.JobID != "job-2" {
		t.Fatalf("job of a waiting run: %+v", got)
	}
	if got, _ := s.Imports().GetRun(c, first.ID); got.JobID != "job-1" {
		t.Fatalf("job of a finished run: %+v", got)
	}
	must(t, s.Imports().SetJob(c, "not-an-id", "job-3"))
}
