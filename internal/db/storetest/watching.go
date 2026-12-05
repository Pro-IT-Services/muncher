package storetest

import (
	"errors"
	"sync"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// testNextUp: Next Up and hiding from Continue Watching, with access and
// age limits.
func testNextUp(t *testing.T, s db.Store) {
	tv := newLibrary(t, s, domain.LibraryShows, "/tv")
	movies := newLibrary(t, s, domain.LibraryMovies, "/movies")
	ten, fourteen := 10, 14
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	kid := newUser("kid", domain.RoleChild)
	kid.AllLibraries, kid.MaxAge = false, &ten // no TV library
	teen := newUser("teen", domain.RoleUser)
	teen.MaxAge = &fourteen
	for _, u := range []*domain.User{alice, bob, kid, teen} {
		must(t, s.Users().Create(ctx(), u))
	}
	must(t, s.Users().SetLibraries(ctx(), kid.ID, []string{movies.ID}))

	show := insertTitled(t, s, tv, domain.ItemShow, "show:x", "Show X", "", "")
	show.ContentRating, show.MatchState, show.UpdatedAt = "TV-MA", domain.MatchUnmatched, db.Now()
	must(t, s.Metadata().UpdateItem(ctx(), show))
	seasons := map[int]*domain.Item{}
	eps := map[[2]int]*domain.Item{}
	ep := func(season, n int, file bool) {
		if seasons[season] == nil {
			seasons[season] = insertTitled(t, s, tv, domain.ItemSeason, "show:x:"+string(rune('0'+season)), "Season", show.ID, show.ID)
			seasons[season].IndexNumber = &season
			must(t, s.Items().UpdateNaming(ctx(), seasons[season]))
		}
		e := newItem(tv, domain.ItemEpisode, "show:x:"+string(rune('0'+season))+":"+string(rune('0'+n)), "Episode", seasons[season].ID, show.ID)
		e.IndexNumber, e.ParentIndexNumber = &n, &season
		must(t, s.Items().Insert(ctx(), e))
		if file {
			addFile(t, s, tv, e, "/tv/x-"+e.ID+".mkv", e.ID)
		}
		eps[[2]int{season, n}] = e
	}
	ep(0, 1, true) // a special: never suggested
	ep(1, 1, true)
	ep(1, 2, false) // not in the library (no file)
	ep(1, 3, true)
	ep(2, 1, true)
	must(t, s.Items().RefreshAvailability(ctx(), tv.ID))
	// A movie in progress, for the Continue Watching checks.
	movie := insertTitled(t, s, movies, domain.ItemMovie, "movie:m", "Movie M", "", "")
	addFile(t, s, movies, movie, "/movies/m.mkv", "m")
	must(t, s.Items().RefreshAvailability(ctx(), movies.ID))

	now := db.Now()
	play := func(u *domain.User, e *domain.Item, ago time.Duration, played bool) {
		at := now.Add(-ago)
		d := &domain.UserItemData{UserID: u.ID, ItemID: e.ID, Played: played, LastPlayedAt: &at, UpdatedAt: at}
		if played {
			d.PlayCount = 1
		} else {
			d.PositionMs = 120_000
		}
		must(t, s.UserData().Upsert(ctx(), d))
	}
	next := func(u *domain.User, within time.Duration) []*domain.ItemCard {
		c, err := s.Items().NextUp(ctx(), u.ID, now.Add(-within), 20)
		must(t, err)
		return c
	}
	month := 30 * 24 * time.Hour

	if got := next(alice, month); len(got) != 0 {
		t.Fatalf("nothing watched yet: %+v", got)
	}
	// Watched S1E1: the next episode in the library is S1E3 (E2 has no file).
	play(alice, eps[[2]int{1, 1}], time.Hour, true)
	got := next(alice, month)
	if len(got) != 1 || got[0].ID != eps[[2]int{1, 3}].ID || got[0].ShowTitle != "Show X" || got[0].ShowID != show.ID ||
		got[0].LastPlayedAt == nil || !got[0].LastPlayedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("next up after S1E1: %+v", got)
	}
	// Other people have their own.
	if got := next(bob, month); len(got) != 0 {
		t.Fatalf("bob's next up: %+v", got)
	}
	// Only shows watched since the cut-off.
	if got := next(alice, 30*time.Minute); len(got) != 0 {
		t.Fatalf("next up of a show watched too long ago: %+v", got)
	}
	// Access: the age limit and library grants apply to Next Up (a viewer
	// with watch data for a show they cannot see gets nothing).
	for _, u := range []*domain.User{kid, teen} {
		play(u, eps[[2]int{1, 1}], time.Hour, true)
		if got := next(u, month); len(got) != 0 {
			t.Errorf("%s gets next up for a show they may not see: %+v", u.Username, got)
		}
	}
	// Finishing season 1 moves on to season 2, never to the specials.
	play(alice, eps[[2]int{1, 3}], 30*time.Minute, true)
	if got := next(alice, month); len(got) != 1 || got[0].ID != eps[[2]int{2, 1}].ID {
		t.Fatalf("next up after S1E3: %+v", got)
	}
	// Hidden shows are left out, for that person only; progress stays.
	must(t, s.UserData().SetHidden(ctx(), alice.ID, show.ID, true, now))
	if h, err := s.UserData().Hidden(ctx(), alice.ID, show.ID); err != nil || !h {
		t.Fatalf("hidden: %v %v", h, err)
	}
	if h, _ := s.UserData().Hidden(ctx(), bob.ID, show.ID); h {
		t.Fatal("bob sees alice's hidden flag")
	}
	if got := next(alice, month); len(got) != 0 {
		t.Fatalf("next up of a hidden show: %+v", got)
	}
	if d, err := s.UserData().Get(ctx(), alice.ID, eps[[2]int{1, 3}].ID); err != nil || !d.Played {
		t.Fatalf("hiding lost progress: %+v %v", d, err)
	}
	must(t, s.UserData().SetHidden(ctx(), alice.ID, show.ID, true, now.Add(time.Second))) // twice: fine
	must(t, s.UserData().SetHidden(ctx(), alice.ID, show.ID, false, now))
	must(t, s.UserData().SetHidden(ctx(), alice.ID, show.ID, false, now)) // not hidden: fine
	if got := next(alice, month); len(got) != 1 {
		t.Fatalf("next up after showing it again: %+v", got)
	}
	// The last episode is in progress: Continue Watching has it, Next Up not.
	play(alice, eps[[2]int{2, 1}], time.Minute, false)
	if got := next(alice, month); len(got) != 0 {
		t.Fatalf("next up while an episode is in progress: %+v", got)
	}
	// Seen everything: nothing next.
	play(alice, eps[[2]int{2, 1}], time.Minute, true)
	if got := next(alice, month); len(got) != 0 {
		t.Fatalf("next up of a finished show: %+v", got)
	}

	// Continue Watching and resumable queries leave hidden titles out.
	play(alice, eps[[2]int{2, 1}], time.Minute, false) // in progress again
	play(alice, movie, 2*time.Minute, false)
	cw := func() []string {
		c, err := s.Items().ContinueWatching(ctx(), alice.ID, 10)
		must(t, err)
		return titles(c)
	}
	resumable := func() int {
		ids, total, err := s.Items().Query(ctx(), domain.ItemQuery{UserID: alice.ID, Resumable: true,
			Kinds: []domain.ItemKind{domain.ItemMovie, domain.ItemEpisode}})
		must(t, err)
		if int(total) != len(ids) {
			t.Fatalf("resumable total %d, ids %d", total, len(ids))
		}
		return len(ids)
	}
	if got := cw(); !same(got, []string{"Episode", "Movie M"}) || resumable() != 2 {
		t.Fatalf("continue watching: %v (%d resumable)", got, resumable())
	}
	must(t, s.UserData().SetHidden(ctx(), alice.ID, show.ID, true, now)) // an episode's show
	if got := cw(); !same(got, []string{"Movie M"}) || resumable() != 1 {
		t.Fatalf("continue watching with the show hidden: %v (%d resumable)", got, resumable())
	}
	must(t, s.UserData().SetHidden(ctx(), alice.ID, movie.ID, true, now))
	if got := cw(); len(got) != 0 || resumable() != 0 {
		t.Fatalf("continue watching with everything hidden: %v (%d resumable)", got, resumable())
	}
	if c, _ := s.Items().ContinueWatching(ctx(), bob.ID, 10); len(c) != 0 {
		t.Fatal("bob has alice's titles")
	}
	// Hidden flags go with the title.
	must(t, s.Items().Delete(ctx(), movie.ID))
	if h, _ := s.UserData().Hidden(ctx(), alice.ID, movie.ID); h {
		t.Error("hidden flag of a deleted title")
	}
	// Ids that cannot exist are no errors.
	if h, err := s.UserData().Hidden(ctx(), "nobody", "nothing"); err != nil || h {
		t.Errorf("unknown ids: %v %v", h, err)
	}
}

// testRatings: thumbs per person, and what the recommender reads.
func testRatings(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))
	lib := newLibrary(t, s, domain.LibraryShows, "/tv")
	show := insertTitled(t, s, lib, domain.ItemShow, "show:r", "Rated Show", "", "")
	season := insertTitled(t, s, lib, domain.ItemSeason, "show:r:1", "Season 1", show.ID, show.ID)
	episode := insertTitled(t, s, lib, domain.ItemEpisode, "show:r:1:1", "Pilot", season.ID, show.ID)
	movie := insertTitled(t, s, lib, domain.ItemMovie, "movie:r", "Rated Movie", "", "")
	rec := s.Recommend()

	if n, err := rec.Rating(ctx(), alice.ID, show.ID); err != nil || n != 0 {
		t.Fatalf("no rating yet: %d %v", n, err)
	}
	at := db.Now().Add(-time.Hour)
	must(t, rec.SetRating(ctx(), alice.ID, show.ID, domain.RatingUp, at))
	must(t, rec.SetRating(ctx(), alice.ID, movie.ID, domain.RatingDown, at))
	must(t, rec.SetRating(ctx(), alice.ID, episode.ID, domain.RatingUp, at))
	must(t, rec.SetRating(ctx(), bob.ID, movie.ID, domain.RatingUp, at))
	must(t, rec.SetRating(ctx(), alice.ID, movie.ID, domain.RatingUp, at.Add(time.Minute))) // changed her mind
	if n, _ := rec.Rating(ctx(), alice.ID, movie.ID); n != 1 {
		t.Errorf("alice's movie rating = %d, want 1", n)
	}
	if n, _ := rec.Rating(ctx(), bob.ID, show.ID); n != 0 {
		t.Errorf("bob's show rating = %d, want none", n)
	}
	if n, _ := rec.Rating(ctx(), alice.ID, episode.ID); n != 1 {
		t.Errorf("episode rating = %d, want 1", n)
	}
	// A person's own ratings cover every kind (apps show episode thumbs);
	// everyone's, for the taste model, are movies and shows only.
	mine, err := rec.Ratings(ctx(), alice.ID)
	must(t, err)
	if len(mine) != 3 {
		t.Fatalf("alice's ratings = %+v, want the show, the movie and the episode", mine)
	}
	for _, r := range mine {
		if r.UserID != alice.ID || r.Rating != 1 || (r.ItemID != show.ID && r.ItemID != movie.ID && r.ItemID != episode.ID) {
			t.Errorf("rating %+v", r)
		}
		if r.ItemID == movie.ID && !r.At.Equal(at.Add(time.Minute)) {
			t.Errorf("movie rating time %v", r.At)
		}
	}
	if all, err := rec.Ratings(ctx(), ""); err != nil || len(all) != 3 { // alice: show, movie; bob: movie
		t.Errorf("everyone's ratings = %+v, %v", all, err)
	}
	// Taking it back, and ids that cannot exist.
	must(t, rec.SetRating(ctx(), alice.ID, movie.ID, 0, db.Now()))
	must(t, rec.SetRating(ctx(), alice.ID, movie.ID, 0, db.Now()))
	if n, _ := rec.Rating(ctx(), alice.ID, movie.ID); n != 0 {
		t.Errorf("after taking it back: %d", n)
	}
	if n, err := rec.Rating(ctx(), "nobody", "nothing"); err != nil || n != 0 {
		t.Errorf("unknown ids: %d %v", n, err)
	}
	if r, err := rec.Ratings(ctx(), "nobody"); err != nil || len(r) != 0 {
		t.Errorf("unknown user: %v %v", r, err)
	}
	// Ratings go with the title.
	must(t, s.Items().Delete(ctx(), show.ID))
	if r, _ := rec.Ratings(ctx(), alice.ID); len(r) != 0 {
		t.Errorf("ratings of a deleted title: %+v", r)
	}
}

// testWatchlist: entries per person, waiting TMDb titles and their arrival.
func testWatchlist(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))
	lib := newLibrary(t, s, domain.LibraryMovies, "/m")
	wl := s.Watchlist()
	movie := insertTitled(t, s, lib, domain.ItemMovie, "movie:a", "Movie A", "", "")

	// A library title.
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemMovie, ItemID: movie.ID}, 0))
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemMovie, ItemID: movie.ID}, 0)) // again: kept
	if has, err := wl.Has(ctx(), alice.ID, movie.ID); err != nil || !has {
		t.Fatalf("has: %v %v", has, err)
	}
	if has, _ := wl.Has(ctx(), bob.ID, movie.ID); has {
		t.Fatal("bob has alice's entry")
	}
	// A TMDb title not in the library.
	waiting := &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemShow, TmdbID: 1399, Title: "Show X", Year: 2011,
		PosterURL: "https://image.tmdb.org/t/p/w342/x.jpg"}
	must(t, wl.Add(ctx(), waiting, 0))
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemShow, TmdbID: 1399, Title: "Again"}, 0)) // again: kept
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: bob.ID, Kind: domain.ItemShow, TmdbID: 1399, Title: "Show X"}, 0))
	list, err := wl.List(ctx(), alice.ID)
	must(t, err)
	if len(list) != 2 {
		t.Fatalf("alice's list = %+v", list)
	}
	byTmdb := map[int]*domain.WatchlistEntry{}
	for _, e := range list {
		byTmdb[e.TmdbID] = e
	}
	if w := byTmdb[1399]; w == nil || w.ItemID != "" || w.Title != "Show X" || w.Year != 2011 || w.Kind != domain.ItemShow ||
		w.PosterURL == "" || w.LinkedAt != nil || w.UserID != alice.ID {
		t.Fatalf("waiting entry = %+v", w)
	}
	if e := byTmdb[0]; e == nil || e.ItemID != movie.ID || e.Kind != domain.ItemMovie || e.TmdbID != 0 {
		t.Fatalf("library entry = %+v", e)
	}
	if n, _ := wl.Count(ctx(), alice.ID); n != 2 {
		t.Errorf("count = %d", n)
	}
	if bl, _ := wl.List(ctx(), bob.ID); len(bl) != 1 || bl[0].Title != "Show X" {
		t.Errorf("bob's list = %+v", bl)
	}

	// Nothing has arrived. A title of the right TMDb id but without a file
	// has not either, nor has a movie with the same id as a waiting show.
	if a, err := wl.Arrivals(ctx(), ""); err != nil || len(a) != 0 {
		t.Fatalf("arrivals before: %+v %v", a, err)
	}
	show := insertTitled(t, s, lib, domain.ItemShow, "show:x", "Show X", "", "")
	must(t, s.Metadata().SetExternalIDs(ctx(), show.ID, map[string]string{"tmdb": "1399"}))
	other := insertTitled(t, s, lib, domain.ItemMovie, "movie:same-id", "Same id", "", "")
	must(t, s.Metadata().SetExternalIDs(ctx(), other.ID, map[string]string{"tmdb": "1399"}))
	addFile(t, s, lib, other, "/m/same.mkv", "same")
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))
	if a, _ := wl.Arrivals(ctx(), ""); len(a) != 0 {
		t.Fatalf("arrivals of an unavailable show or a movie: %+v", a)
	}
	// The show arrives.
	showEp := insertTitled(t, s, lib, domain.ItemEpisode, "show:x:1:1", "Pilot", show.ID, show.ID)
	addFile(t, s, lib, showEp, "/m/x1.mkv", "x1")
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))
	arrivals, err := wl.Arrivals(ctx(), "")
	must(t, err)
	if len(arrivals) != 2 {
		t.Fatalf("arrivals = %+v, want alice's and bob's entries", arrivals)
	}
	var aliceEntry string
	for _, a := range arrivals {
		if a.ItemID != show.ID || a.Title != "Show X" {
			t.Errorf("arrival %+v", a)
		}
		if a.UserID == alice.ID {
			aliceEntry = a.EntryID
		}
	}
	if aliceEntry != waiting.ID {
		t.Fatalf("alice's arrival is entry %q, want %q", aliceEntry, waiting.ID)
	}
	at := db.Now()
	if ok, err := wl.Link(ctx(), aliceEntry, show.ID, at); err != nil || !ok {
		t.Fatalf("link: %v %v", ok, err)
	}
	if ok, _ := wl.Link(ctx(), aliceEntry, show.ID, at); ok {
		t.Error("an entry linked twice")
	}
	if a, _ := wl.Arrivals(ctx(), ""); len(a) != 1 || a[0].UserID != bob.ID {
		t.Errorf("arrivals after linking alice's: %+v", a)
	}
	list, _ = wl.List(ctx(), alice.ID)
	for _, e := range list {
		if e.TmdbID == 1399 && (e.ItemID != show.ID || e.LinkedAt == nil || !e.LinkedAt.Equal(at)) {
			t.Errorf("linked entry = %+v", e)
		}
	}
	if has, _ := wl.Has(ctx(), alice.ID, show.ID); !has {
		t.Error("alice's linked show is not on her list")
	}
	if has, _ := wl.Has(ctx(), bob.ID, show.ID); has {
		t.Error("bob's entry was linked by alice's")
	}

	// Someone who has the library title on their list already: the waiting
	// entry is dropped when it would arrive.
	bobMovie := insertTitled(t, s, lib, domain.ItemMovie, "movie:b", "Movie B", "", "")
	addFile(t, s, lib, bobMovie, "/m/b.mkv", "b")
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: bob.ID, Kind: domain.ItemMovie, ItemID: bobMovie.ID}, 0))
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: bob.ID, Kind: domain.ItemMovie, TmdbID: 77, Title: "Movie B"}, 0))
	must(t, s.Metadata().SetExternalIDs(ctx(), bobMovie.ID, map[string]string{"tmdb": "77"}))
	arr, _ := wl.Arrivals(ctx(), "")
	for _, a := range arr {
		if a.ItemID == bobMovie.ID {
			if ok, err := wl.Link(ctx(), a.EntryID, a.ItemID, at); err != nil || ok {
				t.Fatalf("linking a title already on the list: %v %v", ok, err)
			}
		}
	}
	bl, _ := wl.List(ctx(), bob.ID)
	n := 0
	for _, e := range bl {
		if e.ItemID == bobMovie.ID {
			n++
		}
		if e.TmdbID == 77 && e.ItemID == "" {
			t.Errorf("waiting entry left behind: %+v", e)
		}
	}
	if n != 1 {
		t.Errorf("bob has Movie B %d times", n)
	}
	// Adding the library title drops the waiting entry for its TMDb id.
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemMovie, TmdbID: 88, Title: "Movie C"}, 0))
	movieC := insertTitled(t, s, lib, domain.ItemMovie, "movie:c", "Movie C", "", "")
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemMovie, ItemID: movieC.ID, TmdbID: 88}, 0))
	list, _ = wl.List(ctx(), alice.ID)
	c := 0
	for _, e := range list {
		if e.TmdbID == 88 {
			c++
			if e.ItemID != movieC.ID {
				t.Errorf("entry for Movie C = %+v", e)
			}
		}
	}
	if c != 1 {
		t.Errorf("alice has Movie C %d times", c)
	}

	// Removing: by library title, by TMDb id (arrived or not); only one's own.
	if ok, _ := wl.RemoveItem(ctx(), bob.ID, movie.ID); ok {
		t.Error("bob removed alice's entry")
	}
	if ok, err := wl.RemoveItem(ctx(), alice.ID, movie.ID); err != nil || !ok {
		t.Errorf("remove item: %v %v", ok, err)
	}
	if ok, _ := wl.RemoveItem(ctx(), alice.ID, movie.ID); ok {
		t.Error("removed twice")
	}
	if ok, _ := wl.RemoveTmdb(ctx(), bob.ID, domain.ItemMovie, 1399); ok {
		t.Error("removed a TMDb title of the wrong kind")
	}
	if ok, err := wl.RemoveTmdb(ctx(), alice.ID, domain.ItemShow, 1399); err != nil || !ok {
		t.Errorf("remove linked TMDb entry: %v %v", ok, err)
	}
	if has, _ := wl.Has(ctx(), alice.ID, show.ID); has {
		t.Error("alice's show is still on her list")
	}
	if has, _ := wl.Has(ctx(), alice.ID, movieC.ID); !has {
		t.Error("alice's Movie C went with it")
	}
	// Entries for a deleted title go with it; people's entries go with them.
	must(t, s.Items().Delete(ctx(), movieC.ID))
	if has, _ := wl.Has(ctx(), alice.ID, movieC.ID); has {
		t.Error("entry of a deleted title")
	}
	must(t, wl.Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemMovie, TmdbID: 5, Title: "Five"}, 0))
	if l, _ := wl.List(ctx(), "nobody"); len(l) != 0 {
		t.Error("an unknown user has a list")
	}
	if ok, err := wl.RemoveItem(ctx(), "nobody", "nothing"); err != nil || ok {
		t.Errorf("unknown ids: %v %v", ok, err)
	}
}

// testWatchlistLimit: the limit holds, re-adding what is there works on a
// full list, and arrivals can be asked for one person.
func testWatchlistLimit(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))
	lib := newLibrary(t, s, domain.LibraryMovies, "/m")
	wl := s.Watchlist()
	add := func(u *domain.User, e *domain.WatchlistEntry, limit int) error {
		e.UserID = u.ID
		return s.InTx(ctx(), func(tx db.Repos) error { return tx.Watchlist().Add(ctx(), e, limit) })
	}
	movie := insertTitled(t, s, lib, domain.ItemMovie, "movie:a", "Movie A", "", "")
	must(t, add(alice, &domain.WatchlistEntry{Kind: domain.ItemMovie, ItemID: movie.ID}, 2))
	must(t, add(alice, &domain.WatchlistEntry{Kind: domain.ItemMovie, TmdbID: 1, Title: "One"}, 2))
	if err := add(alice, &domain.WatchlistEntry{Kind: domain.ItemMovie, TmdbID: 2, Title: "Two"}, 2); !errors.Is(err, db.ErrWatchlistFull) {
		t.Fatalf("a third entry on a list of two: %v", err)
	}
	if n, _ := wl.Count(ctx(), alice.ID); n != 2 {
		t.Fatalf("count = %d", n)
	}
	// What is on the list already can be added again, full or not.
	must(t, add(alice, &domain.WatchlistEntry{Kind: domain.ItemMovie, ItemID: movie.ID}, 2))
	must(t, add(alice, &domain.WatchlistEntry{Kind: domain.ItemMovie, TmdbID: 1, Title: "One"}, 2))
	// The limit is per person.
	must(t, add(bob, &domain.WatchlistEntry{Kind: domain.ItemMovie, TmdbID: 2, Title: "Two"}, 2))
	// Several adds at once do not get past it.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = add(bob, &domain.WatchlistEntry{Kind: domain.ItemMovie, TmdbID: 100 + i, Title: "T"}, 4)
		}(i)
	}
	wg.Wait()
	if n, _ := wl.Count(ctx(), bob.ID); n != 4 {
		t.Fatalf("bob has %d entries, the limit is 4", n)
	}

	// Arrivals for one person.
	show := insertTitled(t, s, lib, domain.ItemShow, "show:z", "Show Z", "", "")
	must(t, s.Metadata().SetExternalIDs(ctx(), show.ID, map[string]string{"tmdb": "900"}))
	ep := insertTitled(t, s, lib, domain.ItemEpisode, "show:z:1:1", "Pilot", show.ID, show.ID)
	addFile(t, s, lib, ep, "/m/z1.mkv", "z1")
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))
	must(t, add(alice, &domain.WatchlistEntry{Kind: domain.ItemShow, TmdbID: 900, Title: "Show Z"}, 0))
	must(t, add(bob, &domain.WatchlistEntry{Kind: domain.ItemShow, TmdbID: 900, Title: "Show Z"}, 0))
	if a, err := wl.Arrivals(ctx(), alice.ID); err != nil || len(a) != 1 || a[0].UserID != alice.ID {
		t.Errorf("alice's arrivals: %+v %v", a, err)
	}
	if a, _ := wl.Arrivals(ctx(), ""); len(a) != 2 {
		t.Errorf("everyone's arrivals: %+v", a)
	}
	if a, _ := wl.Arrivals(ctx(), "nobody"); len(a) != 0 {
		t.Errorf("an unknown person's arrivals: %+v", a)
	}
}

// testWatchingFollowsItems: thumbs, hidden flags and watchlist entries move
// with a title to another item, and entries for a TMDb title go back to
// waiting when their item is deleted.
func testWatchingFollowsItems(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))
	lib := newLibrary(t, s, domain.LibraryMovies, "/m")
	now := db.Now()
	old := insertTitled(t, s, lib, domain.ItemMovie, "movie:old", "Old", "", "")
	next := insertTitled(t, s, lib, domain.ItemMovie, "movie:new", "New", "", "")
	must(t, s.Recommend().SetRating(ctx(), alice.ID, old.ID, domain.RatingUp, now))
	must(t, s.Recommend().SetRating(ctx(), bob.ID, old.ID, domain.RatingDown, now))
	must(t, s.Recommend().SetRating(ctx(), bob.ID, next.ID, domain.RatingUp, now)) // already has one there
	must(t, s.UserData().SetHidden(ctx(), alice.ID, old.ID, true, now))
	must(t, s.Watchlist().Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemMovie, ItemID: old.ID, TmdbID: 7}, 0))
	must(t, s.Watchlist().Add(ctx(), &domain.WatchlistEntry{UserID: bob.ID, Kind: domain.ItemMovie, ItemID: old.ID}, 0))
	must(t, s.Watchlist().Add(ctx(), &domain.WatchlistEntry{UserID: bob.ID, Kind: domain.ItemMovie, ItemID: next.ID}, 0))

	// The scanner's move: copy, then delete the old item.
	must(t, s.InTx(ctx(), func(tx db.Repos) error {
		if err := tx.UserData().Copy(ctx(), old.ID, next.ID); err != nil {
			return err
		}
		return tx.Items().Delete(ctx(), old.ID)
	}))
	if r, _ := s.Recommend().Rating(ctx(), alice.ID, next.ID); r != domain.RatingUp {
		t.Errorf("alice's thumb on the new item = %d", r)
	}
	if r, _ := s.Recommend().Rating(ctx(), bob.ID, next.ID); r != domain.RatingUp {
		t.Errorf("bob's own thumb on the new item was replaced: %d", r)
	}
	if h, _ := s.UserData().Hidden(ctx(), alice.ID, next.ID); !h {
		t.Error("the hidden flag did not move")
	}
	for _, u := range []*domain.User{alice, bob} {
		if has, _ := s.Watchlist().Has(ctx(), u.ID, next.ID); !has {
			t.Errorf("%s's watchlist entry did not move", u.Username)
		}
		list, _ := s.Watchlist().List(ctx(), u.ID)
		if len(list) != 1 {
			t.Errorf("%s has %d entries: %+v", u.Username, len(list), list)
		}
	}

	// Deleting an item sends entries that name a TMDb title back to waiting.
	if list, _ := s.Watchlist().List(ctx(), alice.ID); len(list) != 1 || list[0].TmdbID != 7 {
		t.Fatalf("alice's entry: %+v", list)
	}
	must(t, s.Items().Delete(ctx(), next.ID))
	list, _ := s.Watchlist().List(ctx(), alice.ID)
	if len(list) != 1 || list[0].ItemID != "" || list[0].LinkedAt != nil || list[0].TmdbID != 7 {
		t.Errorf("after deleting the item alice's entry is %+v, want waiting for TMDb 7", list)
	}
	if list, _ := s.Watchlist().List(ctx(), bob.ID); len(list) != 0 {
		t.Errorf("an entry with no TMDb title outlived its item: %+v", list)
	}

	// The same for a clean-up of unavailable titles: a movie and a show.
	gone := insertTitled(t, s, lib, domain.ItemMovie, "movie:gone", "Gone", "", "")
	must(t, s.Watchlist().Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemMovie, ItemID: gone.ID, TmdbID: 8}, 0))
	show := insertTitled(t, s, lib, domain.ItemShow, "show:gone", "Gone show", "", "")
	must(t, s.Watchlist().Add(ctx(), &domain.WatchlistEntry{UserID: alice.ID, Kind: domain.ItemShow, ItemID: show.ID, TmdbID: 9}, 0))
	if _, err := s.Items().DeleteUnavailable(ctx(), lib.ID); err != nil {
		t.Fatal(err)
	}
	waits := map[int]bool{}
	list, _ = s.Watchlist().List(ctx(), alice.ID)
	for _, e := range list {
		if e.ItemID != "" {
			t.Errorf("entry still tied to a deleted item: %+v", e)
		}
		waits[e.TmdbID] = true
	}
	if !waits[7] || !waits[8] || !waits[9] {
		t.Errorf("entries waiting after the clean-up: %v", waits)
	}
}
