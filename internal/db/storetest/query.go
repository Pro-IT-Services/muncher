package storetest

import (
	"slices"
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

func testItemQuery(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	nobody := newUser("nobody", domain.RoleUser)
	nobody.AllLibraries = false
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), nobody))

	movies := newLibrary(t, s, domain.LibraryMovies, "/m")
	shows := newLibrary(t, s, domain.LibraryShows, "/tv")
	y := func(n int) *int { return &n }
	mk := func(lib *domain.Library, kind domain.ItemKind, key, title string, parent, show string, year, idx, pidx *int, file bool) *domain.Item {
		it := newItem(lib, kind, key, title, parent, show)
		it.Year, it.IndexNumber, it.ParentIndexNumber = year, idx, pidx
		must(t, s.Items().Insert(ctx(), it))
		if file {
			addFile(t, s, lib, it, "/"+key+".mkv", key)
		}
		return it
	}
	alien := mk(movies, domain.ItemMovie, "alien", "Alien", "", "", y(1979), nil, nil, true)
	heat := mk(movies, domain.ItemMovie, "heat", "Heat", "", "", y(1995), nil, nil, true)
	mk(movies, domain.ItemMovie, "gone", "Gone", "", "", y(2000), nil, nil, false) // no file: not available
	lost := mk(shows, domain.ItemShow, "lost", "Lost", "", "", y(2004), nil, nil, false)
	s1 := mk(shows, domain.ItemSeason, "lost/1", "Season 1", lost.ID, lost.ID, nil, y(1), nil, false)
	e1 := mk(shows, domain.ItemEpisode, "lost/1/1", "Pilot", s1.ID, lost.ID, nil, y(1), y(1), true)
	e2 := mk(shows, domain.ItemEpisode, "lost/1/2", "Pilot 2", s1.ID, lost.ID, nil, y(2), y(1), true)
	must(t, s.Items().RefreshAvailability(ctx(), movies.ID))
	must(t, s.Items().RefreshAvailability(ctx(), shows.ID))
	must(t, s.Metadata().SetItemTags(ctx(), alien.ID, "genre", []string{"Science Fiction"}))
	must(t, s.Metadata().SetItemTags(ctx(), lost.ID, "genre", []string{"Mystery"}))

	now := db.Now()
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: alice.ID, ItemID: heat.ID, Favorite: true, PositionMs: 60000, UpdatedAt: now}))
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: alice.ID, ItemID: e1.ID, Played: true, PlayCount: 1, LastPlayedAt: &now, UpdatedAt: now}))

	run := func(q domain.ItemQuery) ([]string, int64) {
		t.Helper()
		if q.UserID == "" {
			q.UserID = alice.ID
		}
		ids, total, err := s.Items().Query(ctx(), q)
		must(t, err)
		return ids, total
	}
	want := func(name string, q domain.ItemQuery, items ...*domain.Item) {
		t.Helper()
		ids, total := run(q)
		var exp []string
		for _, it := range items {
			exp = append(exp, it.ID)
		}
		if !slices.Equal(ids, exp) || (q.Limit == 0 && total != int64(len(exp))) {
			t.Fatalf("%s: got %v (%d), want %v", name, ids, total, exp)
		}
	}
	want("top level of a library", domain.ItemQuery{LibraryIDs: []string{movies.ID}, TopLevel: true}, alien, heat)
	want("newest first", domain.ItemQuery{TopLevel: true, Sort: domain.QuerySortYear, Desc: true}, lost, heat, alien)
	want("every episode", domain.ItemQuery{Kinds: []domain.ItemKind{domain.ItemEpisode}, Sort: domain.QuerySortIndex}, e1, e2)
	want("a show, recursively", domain.ItemQuery{ParentID: lost.ID, Recursive: true, Kinds: []domain.ItemKind{domain.ItemEpisode}}, e1, e2)
	want("a show's seasons", domain.ItemQuery{ParentID: lost.ID}, s1)
	want("a season's episodes", domain.ItemQuery{ParentID: s1.ID, Sort: domain.QuerySortIndex, Desc: true}, e2, e1)
	want("ids", domain.ItemQuery{IDs: []string{heat.ID, e2.ID, "not-an-id"}, Sort: domain.QuerySortTitle}, heat, e2)
	want("no ids", domain.ItemQuery{IDs: []string{}})
	want("genre", domain.ItemQuery{Genre: naming.Fold("science fiction")}, alien)
	want("an episode takes its show's genre", domain.ItemQuery{Genre: naming.Fold("Mystery"), Kinds: []domain.ItemKind{domain.ItemEpisode}}, e1, e2)
	yes, no := true, false
	want("favourites", domain.ItemQuery{Favorite: &yes}, heat)
	want("resumable", domain.ItemQuery{Resumable: true}, heat)
	want("played", domain.ItemQuery{Played: &yes}, e1)
	want("unplayed movies", domain.ItemQuery{Played: &no, Kinds: []domain.ItemKind{domain.ItemMovie}}, alien, heat)
	want("years", domain.ItemQuery{Years: []int{1979, 2004}, TopLevel: true}, alien, lost)
	want("name starts with", domain.ItemQuery{NameStartsWith: "he"}, heat)
	ids, total := run(domain.ItemQuery{TopLevel: true, Limit: 1, Offset: 1})
	if len(ids) != 1 || ids[0] != heat.ID || total != 3 {
		t.Fatalf("paging: %v %d", ids, total)
	}
	// A show counts as played once every episode is.
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: alice.ID, ItemID: e2.ID, Played: true, PlayCount: 1, UpdatedAt: now}))
	want("played show", domain.ItemQuery{Played: &yes, TopLevel: true}, lost)
	// Access rules apply.
	want("no libraries", domain.ItemQuery{UserID: nobody.ID})
	if ids, _ := run(domain.ItemQuery{Sort: domain.QuerySortRandom}); len(ids) != 6 {
		t.Fatalf("random order lost items: %v", ids)
	}
}
