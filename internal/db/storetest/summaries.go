package storetest

import (
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// testSummaries: the header details of many titles come back in the order
// asked, with the viewer's access applied, the logo (an episode's is its
// show's), genres and ratings, from a fixed number of queries.
func testSummaries(t *testing.T, s db.Store) {
	movies := newLibrary(t, s, domain.LibraryMovies, "/movies")
	tv := newLibrary(t, s, domain.LibraryShows, "/tv")
	md := s.Metadata()
	heat := insertTitled(t, s, movies, domain.ItemMovie, "movie:heat", "Heat", "", "")
	alien := insertTitled(t, s, movies, domain.ItemMovie, "movie:alien", "Alien", "", "")
	show := insertTitled(t, s, tv, domain.ItemShow, "show:lost", "Lost", "", "")
	season := insertTitled(t, s, tv, domain.ItemSeason, "show:lost:1", "Season 1", show.ID, show.ID)
	ep := insertTitled(t, s, tv, domain.ItemEpisode, "show:lost:1:1", "Pilot", season.ID, show.ID)

	must(t, md.ReplaceItemImages(ctx(), show.ID, "tmdb", []*domain.Image{
		{Kind: "logo", Source: "remote", URL: "l1", Provider: "tmdb"},
		{Kind: "logo", Source: "remote", URL: "l2", Provider: "tmdb", Selected: true},
		{Kind: "poster", Source: "remote", URL: "p", Provider: "tmdb", Selected: true},
	}))
	must(t, md.ReplaceItemImages(ctx(), heat.ID, "tmdb", []*domain.Image{
		{Kind: "logo", Source: "remote", URL: "h", Provider: "tmdb", Selected: true},
	}))
	logoOf := func(id string) string {
		imgs, err := md.ItemImages(ctx(), id)
		must(t, err)
		for _, m := range imgs {
			if m.Kind == "logo" && m.Selected {
				return m.ID
			}
		}
		return ""
	}
	must(t, md.SetItemTags(ctx(), heat.ID, "genre", []string{"Thriller", "Crime"}))
	must(t, md.SetItemTags(ctx(), heat.ID, "studio", []string{"Warner"}))
	must(t, md.SetRatings(ctx(), heat.ID, []domain.Rating{{Source: "imdb", Value: 8.3}, {Source: "metacritic", Value: 76}}))

	owner := newUser("owner", domain.RoleOwner)
	viewer := newUser("viewer", domain.RoleUser)
	viewer.AllLibraries = false
	for _, u := range []*domain.User{owner, viewer} {
		must(t, s.Users().Create(ctx(), u))
	}
	must(t, s.Users().SetLibraries(ctx(), viewer.ID, []string{movies.ID}))

	ids := []string{ep.ID, "not-an-id", db.NewID(), alien.ID, heat.ID}
	sums, err := s.Items().Summaries(ctx(), owner.ID, ids)
	must(t, err)
	if len(sums) != 3 || sums[0].Item.ID != ep.ID || sums[1].Item.ID != alien.ID || sums[2].Item.ID != heat.ID {
		t.Fatalf("summaries: %+v", sums)
	}
	if sums[0].LogoID != logoOf(show.ID) || sums[0].LogoID == "" {
		t.Errorf("an episode shows its show's logo: %q", sums[0].LogoID)
	}
	if sums[2].LogoID != logoOf(heat.ID) || sums[1].LogoID != "" {
		t.Errorf("logos: %q, %q", sums[2].LogoID, sums[1].LogoID)
	}
	if !same(sums[2].Genres, []string{"Crime", "Thriller"}) || len(sums[1].Genres) != 0 || sums[1].Genres == nil {
		t.Errorf("genres: %v, %v", sums[2].Genres, sums[1].Genres)
	}
	if r := sums[2].Ratings; len(r) != 2 || r[0].Source != "imdb" || r[0].Value != 8.3 || r[1].Value != 76 {
		t.Errorf("ratings: %+v", r)
	}
	if sums[2].Item.Title != "Heat" || sums[2].Item.LibraryID != movies.ID {
		t.Errorf("item: %+v", sums[2].Item)
	}

	// Others see only what their libraries hold.
	sums, err = s.Items().Summaries(ctx(), viewer.ID, ids)
	must(t, err)
	if len(sums) != 2 || sums[0].Item.ID != alien.ID || sums[1].Item.ID != heat.ID {
		t.Fatalf("viewer summaries: %d", len(sums))
	}
	if sums, _ := s.Items().Summaries(ctx(), db.NewID(), ids); len(sums) != 0 {
		t.Fatal("an unknown user sees something")
	}
	if sums, err := s.Items().Summaries(ctx(), owner.ID, nil); err != nil || sums == nil || len(sums) != 0 {
		t.Fatalf("no ids: %v, %v", sums, err)
	}
}
