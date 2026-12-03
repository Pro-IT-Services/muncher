package storetest

import (
	"slices"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func testRecommend(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))

	movies := newLibrary(t, s, domain.LibraryMovies, "/m")
	anime := newLibrary(t, s, domain.LibraryAnime, "/a")
	one := func(n int) *int { return &n }
	movie := func(key, title string, year int, file bool) *domain.Item {
		it := newItem(movies, domain.ItemMovie, key, title, "", "")
		it.Year = one(year)
		must(t, s.Items().Insert(ctx(), it))
		if file {
			addFile(t, s, movies, it, "/m/"+key+".mkv", key)
		}
		return it
	}
	alien := movie("alien", "Alien", 1979, true)
	aliens := movie("aliens", "Aliens", 1986, true)
	gone := movie("gone", "Gone", 2001, false) // no file: not in the catalogue

	show := newItem(anime, domain.ItemShow, "frieren", "Frieren", "", "")
	must(t, s.Items().Insert(ctx(), show))
	season := newItem(anime, domain.ItemSeason, "frieren/1", "Season 1", show.ID, show.ID)
	must(t, s.Items().Insert(ctx(), season))
	var eps []*domain.Item
	for n := 1; n <= 3; n++ {
		e := newItem(anime, domain.ItemEpisode, "frieren/1/"+string(rune('0'+n)), "Episode", season.ID, show.ID)
		e.IndexNumber, e.ParentIndexNumber = one(n), one(1)
		must(t, s.Items().Insert(ctx(), e))
		if n < 3 {
			addFile(t, s, anime, e, "/a/frieren-"+string(rune('0'+n))+".mkv", "f"+string(rune('0'+n)))
		}
		eps = append(eps, e)
	}
	must(t, s.Items().RefreshAvailability(ctx(), movies.ID))
	must(t, s.Items().RefreshAvailability(ctx(), anime.ID))

	rating := 8.4
	alien.CommunityRating, alien.OriginalLanguage, alien.MatchState = &rating, "en", "matched"
	must(t, s.Metadata().UpdateItem(ctx(), alien))
	must(t, s.Metadata().SetItemTags(ctx(), alien.ID, "genre", []string{"Science Fiction", "Horror"}))
	must(t, s.Metadata().SetItemTags(ctx(), alien.ID, "keyword", []string{"space"}))
	must(t, s.Metadata().SetItemTags(ctx(), show.ID, "genre", []string{"Animation"}))
	must(t, s.Metadata().SetItemTags(ctx(), gone.ID, "genre", []string{"Drama"}))
	scott, err := s.Metadata().UpsertPerson(ctx(), &domain.Person{Name: "Ridley Scott", TmdbID: "578"})
	must(t, err)
	extra, err := s.Metadata().UpsertPerson(ctx(), &domain.Person{Name: "Extra", TmdbID: "9999"})
	must(t, err)
	producer, err := s.Metadata().UpsertPerson(ctx(), &domain.Person{Name: "Producer", TmdbID: "9998"})
	must(t, err)
	must(t, s.Metadata().SetItemCredits(ctx(), alien.ID, []domain.Credit{
		{PersonID: scott.ID, Role: "director"},
		{PersonID: extra.ID, Role: "actor", Order: 12}, // far down the cast: left out
		{PersonID: producer.ID, Role: "producer"},      // left out
	}))
	coll, err := s.Metadata().UpsertCollection(ctx(), &domain.Collection{LibraryID: movies.ID, Title: "Alien Collection", TmdbID: "8091"})
	must(t, err)
	must(t, s.Metadata().SetItemCollections(ctx(), alien.ID, []string{coll.ID}))
	must(t, s.Metadata().SetItemCollections(ctx(), aliens.ID, []string{coll.ID}))

	cat, err := s.Recommend().Catalog(ctx())
	must(t, err)
	byID := map[string]domain.RecItem{}
	for _, it := range cat.Items {
		byID[it.ID] = it
	}
	if len(byID) != 3 {
		t.Fatalf("catalogue has %d titles, want Alien, Aliens and Frieren: %+v", len(byID), cat.Items)
	}
	if a := byID[alien.ID]; a.Year != 1979 || a.Rating != 8.4 || a.Language != "en" || a.Kind != domain.ItemMovie ||
		a.LibraryKind != domain.LibraryMovies || a.LibraryID != movies.ID || a.Title != "Alien" {
		t.Errorf("Alien = %+v", a)
	}
	if f := byID[show.ID]; f.Episodes != 2 || f.LibraryKind != domain.LibraryAnime || f.Kind != domain.ItemShow {
		t.Errorf("Frieren = %+v, want 2 available episodes in an anime library", f)
	}
	var tags []string
	for _, tg := range cat.Tags {
		if tg.ItemID == gone.ID {
			t.Errorf("tags of an unavailable title: %+v", tg)
		}
		tags = append(tags, tg.Kind+":"+tg.Name)
	}
	slices.Sort(tags)
	if want := []string{"genre:Animation", "genre:Horror", "genre:Science Fiction", "keyword:space"}; !slices.Equal(tags, want) {
		t.Errorf("tags = %v, want %v", tags, want)
	}
	if len(cat.Credits) != 1 || cat.Credits[0].PersonID != scott.ID || cat.Credits[0].Name != "Ridley Scott" ||
		cat.Credits[0].Role != "director" || cat.Credits[0].ItemID != alien.ID {
		t.Errorf("credits = %+v, want only Ridley Scott directing", cat.Credits)
	}
	if len(cat.Collections) != 2 || cat.Collections[0].CollectionID != coll.ID || cat.Collections[0].Title != "Alien Collection" {
		t.Errorf("collections = %+v", cat.Collections)
	}

	// Watching: played, started and favourite rows, with the title they belong to.
	t0 := db.Now().Add(-time.Hour)
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: alice.ID, ItemID: alien.ID, Played: true, PlayCount: 2, LastPlayedAt: &t0, UpdatedAt: t0}))
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: alice.ID, ItemID: eps[0].ID, PositionMs: 90_000, LastPlayedAt: &t0, UpdatedAt: t0}))
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: alice.ID, ItemID: aliens.ID, UpdatedAt: t0})) // nothing: left out
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: bob.ID, ItemID: show.ID, Favorite: true, UpdatedAt: t0}))

	rows, err := s.Recommend().Watching(ctx(), alice.ID)
	must(t, err)
	if len(rows) != 2 {
		t.Fatalf("alice's watching = %+v, want Alien and an episode", rows)
	}
	for _, r := range rows {
		switch r.ItemID {
		case alien.ID:
			if r.TopID != alien.ID || !r.Played || r.PlayCount != 2 || r.Kind != domain.ItemMovie || r.LastPlayedAt == nil ||
				!r.LastPlayedAt.Equal(t0) || r.UserID != alice.ID {
				t.Errorf("Alien row = %+v", r)
			}
		case eps[0].ID:
			if r.TopID != show.ID || r.PositionMs != 90_000 || r.Kind != domain.ItemEpisode || r.Played {
				t.Errorf("episode row = %+v", r)
			}
		default:
			t.Errorf("unexpected row %+v", r)
		}
	}
	everyone, err := s.Recommend().Watching(ctx(), "")
	must(t, err)
	if len(everyone) != 3 {
		t.Errorf("everyone's watching has %d rows, want 3", len(everyone))
	}
	if none, err := s.Recommend().Watching(ctx(), "not-a-user"); err != nil || len(none) != 0 {
		t.Errorf("unknown user: %v, %v", none, err)
	}

	// Feedback.
	must(t, s.Recommend().SetFeedback(ctx(), alice.ID, aliens.ID, domain.FeedbackNotInterested, t0))
	must(t, s.Recommend().SetFeedback(ctx(), alice.ID, show.ID, domain.FeedbackNotInterested, t0.Add(time.Minute)))
	must(t, s.Recommend().SetFeedback(ctx(), alice.ID, aliens.ID, domain.FeedbackNotInterested, t0.Add(2*time.Minute))) // again: replaced
	fb, err := s.Recommend().Feedback(ctx(), alice.ID)
	must(t, err)
	if len(fb) != 2 || fb[0].ItemID != aliens.ID || !fb[0].At.Equal(t0.Add(2*time.Minute)) || fb[1].ItemID != show.ID ||
		fb[0].Feedback != domain.FeedbackNotInterested {
		t.Errorf("feedback = %+v", fb)
	}
	must(t, s.Recommend().DeleteFeedback(ctx(), alice.ID, show.ID))
	must(t, s.Recommend().DeleteFeedback(ctx(), alice.ID, "not-an-id"))
	if fb, err := s.Recommend().Feedback(ctx(), alice.ID); err != nil || len(fb) != 1 {
		t.Errorf("after delete: %+v, %v", fb, err)
	}
	if fb, err := s.Recommend().Feedback(ctx(), bob.ID); err != nil || len(fb) != 0 {
		t.Errorf("bob's feedback: %+v, %v", fb, err)
	}
	// Feedback goes with the title.
	must(t, s.Items().Delete(ctx(), aliens.ID))
	if fb, err := s.Recommend().Feedback(ctx(), alice.ID); err != nil || len(fb) != 0 {
		t.Errorf("feedback on a deleted title: %+v, %v", fb, err)
	}
}
