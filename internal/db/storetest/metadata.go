package storetest

import (
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

func insertTitled(t *testing.T, s db.Store, lib *domain.Library, kind domain.ItemKind, key, title string, parent, show string) *domain.Item {
	t.Helper()
	it := newItem(lib, kind, key, title, parent, show)
	it.SearchText = naming.SearchText(title)
	it.SortTitle = naming.SortTitle(title)
	must(t, s.Items().Insert(ctx(), it))
	return it
}

func testMetadataFields(t *testing.T, s db.Store) {
	lib := newLibrary(t, s, domain.LibraryMovies, "/m")
	it := insertTitled(t, s, lib, domain.ItemMovie, "movie:amelie:2001", "amelie", "", "")
	md := s.Metadata()

	rating, now := 7.9, db.Now()
	it.Title, it.OriginalTitle, it.SortTitle = "Amélie", "Le Fabuleux Destin d'Amélie Poulain", "amelie"
	it.Year, it.Overview, it.Tagline, it.ContentRating = ip(2001), "A shy waitress…", "She'll change your life.", "R"
	it.CommunityRating, it.Status, it.OriginalLanguage = &rating, "Released", "fr"
	it.LockedFields, it.MatchState = `["title","overview"]`, domain.MatchManual
	it.SearchText = naming.SearchText(it.Title, it.OriginalTitle)
	it.MetadataRefreshedAt, it.UpdatedAt = &now, now
	must(t, md.UpdateItem(ctx(), it))
	got, err := s.Items().Get(ctx(), it.ID)
	must(t, err)
	if got.Title != "Amélie" || got.OriginalLanguage != "fr" || *got.CommunityRating != 7.9 || got.MatchState != domain.MatchManual ||
		got.MetadataRefreshedAt == nil || !got.MetadataRefreshedAt.Equal(now) || got.Tagline == "" || got.ContentRating != "R" {
		t.Fatalf("metadata round trip: %+v", got)
	}
	jsonEqual(t, got.LockedFields, `["title","overview"]`)

	// Refresh bookkeeping.
	other := insertTitled(t, s, lib, domain.ItemMovie, "movie:x:0", "x", "", "")
	ids, err := md.ItemsNeedingRefresh(ctx(), lib.ID, now.Add(-time.Hour), 10)
	must(t, err)
	if len(ids) != 1 || ids[0] != other.ID {
		t.Fatalf("needing refresh: %v", ids)
	}
	ids, _ = md.ItemsNeedingRefresh(ctx(), lib.ID, now.Add(time.Hour), 10)
	if len(ids) != 2 {
		t.Fatalf("stale: %v", ids)
	}
	must(t, md.SetSearchText(ctx(), other.ID, ""))
	missing, err := md.ItemsMissingSearchText(ctx(), 10)
	must(t, err)
	if len(missing) != 1 || missing[0].ID != other.ID {
		t.Fatalf("missing search text: %+v", missing)
	}

	// External ids and lookup.
	must(t, md.SetExternalIDs(ctx(), it.ID, map[string]string{"tmdb": "194", "imdb": "tt0211915"}))
	must(t, md.SetExternalIDs(ctx(), it.ID, map[string]string{"tmdb": "194", "imdb": "tt0211915", "tvdb": ""}))
	ext, err := md.ExternalIDs(ctx(), it.ID)
	must(t, err)
	if len(ext) != 2 || ext["tmdb"] != "194" {
		t.Fatalf("external ids: %v", ext)
	}
	found, err := md.FindByExternalID(ctx(), lib.ID, domain.ItemMovie, "tmdb", "194", other.ID)
	must(t, err)
	if found != it.ID {
		t.Fatal("lookup by tmdb id")
	}
	_, err = md.FindByExternalID(ctx(), lib.ID, domain.ItemMovie, "tmdb", "194", it.ID)
	wantErr(t, err, db.ErrNotFound)
}

func testPeopleTagsCollections(t *testing.T, s db.Store) {
	lib := newLibrary(t, s, domain.LibraryMovies, "/m")
	user := newUser("u", domain.RoleUser)
	must(t, s.Users().Create(ctx(), user))
	md := s.Metadata()
	alien := insertTitled(t, s, lib, domain.ItemMovie, "movie:alien", "Alien", "", "")
	aliens := insertTitled(t, s, lib, domain.ItemMovie, "movie:aliens", "Aliens", "", "")
	addFile(t, s, lib, alien, "/m/alien.mkv", "a")
	addFile(t, s, lib, aliens, "/m/aliens.mkv", "b")
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))

	// People: by TMDb id, then by name for people without one.
	weaver, err := md.UpsertPerson(ctx(), &domain.Person{Name: "Sigourney Weaver", TmdbID: "10205"})
	must(t, err)
	again, err := md.UpsertPerson(ctx(), &domain.Person{Name: "Sigourney Weaver", TmdbID: "10205", Biography: "Actor."})
	must(t, err)
	if again.ID != weaver.ID || again.Biography != "Actor." {
		t.Fatalf("person upsert by tmdb: %+v", again)
	}
	scott1, _ := md.UpsertPerson(ctx(), &domain.Person{Name: "Ridley Scott"})
	scott2, _ := md.UpsertPerson(ctx(), &domain.Person{Name: "RIDLEY SCOTT"})
	if scott1.ID != scott2.ID {
		t.Fatal("people without TMDb ids should be matched by name")
	}
	must(t, md.SetItemCredits(ctx(), alien.ID, []domain.Credit{
		{PersonID: weaver.ID, Role: "actor", Character: "Ripley", Order: 0},
		{PersonID: scott1.ID, Role: "director"},
	}))
	must(t, md.SetItemCredits(ctx(), aliens.ID, []domain.Credit{{PersonID: weaver.ID, Role: "actor", Character: "Ripley"}}))
	must(t, md.ReplacePersonImages(ctx(), weaver.ID, []*domain.Image{{Kind: "profile", Source: "remote", URL: "u1", Provider: "tmdb", Selected: true}}))
	credits, err := md.ItemCredits(ctx(), alien.ID)
	must(t, err)
	if len(credits) != 2 || credits[0].Role != "director" || credits[1].Character != "Ripley" || credits[1].ImageID == "" {
		t.Fatalf("credits (directors first): %+v", credits)
	}
	cards, err := md.PersonCards(ctx(), user.ID, weaver.ID)
	must(t, err)
	if len(cards) != 2 {
		t.Fatalf("person cards: %d", len(cards))
	}
	hits, err := md.SearchPeople(ctx(), user.ID, "weav", 10)
	must(t, err)
	if len(hits) != 1 || hits[0].Credits != 2 || hits[0].ImageID == "" {
		t.Fatalf("people search: %+v", hits)
	}
	orphan, _ := md.UpsertPerson(ctx(), &domain.Person{Name: "Nobody"})
	n, err := md.DeleteOrphanPeople(ctx())
	must(t, err)
	if n != 1 {
		t.Fatalf("orphans deleted: %d", n)
	}
	_, err = md.GetPerson(ctx(), orphan.ID)
	wantErr(t, err, db.ErrNotFound)

	// Tags and genre browsing.
	must(t, md.SetItemTags(ctx(), alien.ID, "genre", []string{"Horror", "Science Fiction", "horror"}))
	must(t, md.SetItemTags(ctx(), aliens.ID, "genre", []string{"Action", "Science Fiction"}))
	must(t, md.SetItemTags(ctx(), alien.ID, "studio", []string{"20th Century Fox"}))
	tags, err := md.ItemTags(ctx(), alien.ID)
	must(t, err)
	if len(tags) != 3 {
		t.Fatalf("tags (deduplicated): %+v", tags)
	}
	genres, err := md.LibraryGenres(ctx(), user.ID, lib.ID)
	must(t, err)
	if len(genres) != 3 || genres[2].Name != "Science Fiction" || genres[2].Items != 2 {
		t.Fatalf("genres: %+v", genres)
	}
	horror, err := s.Items().TopCards(ctx(), user.ID, lib.ID, db.SortTitle, "Horror", 10, 0)
	must(t, err)
	total, _ := s.Items().CountTop(ctx(), user.ID, lib.ID, "Horror")
	if len(horror) != 1 || horror[0].ID != alien.ID || total != 1 {
		t.Fatalf("genre filter: %d", len(horror))
	}

	// Collections.
	coll, err := md.UpsertCollection(ctx(), &domain.Collection{LibraryID: lib.ID, Title: "Alien Collection", TmdbID: "8091"})
	must(t, err)
	same, _ := md.UpsertCollection(ctx(), &domain.Collection{LibraryID: lib.ID, Title: "The Alien Collection", TmdbID: "8091"})
	if same.ID != coll.ID {
		t.Fatal("collection upsert")
	}
	must(t, md.SetItemCollections(ctx(), alien.ID, []string{coll.ID}))
	must(t, md.SetItemCollections(ctx(), aliens.ID, []string{coll.ID}))
	cc, err := md.CollectionCards(ctx(), user.ID, coll.ID)
	must(t, err)
	if len(cc) != 2 {
		t.Fatalf("collection cards: %d", len(cc))
	}
	ic, _ := md.ItemCollections(ctx(), alien.ID)
	if len(ic) != 1 || ic[0].Title != "The Alien Collection" {
		t.Fatalf("item collections: %+v", ic)
	}
	must(t, md.SetItemCollections(ctx(), alien.ID, nil))
	must(t, md.SetItemCollections(ctx(), aliens.ID, nil))
	n, _ = md.DeleteEmptyCollections(ctx())
	if n != 1 {
		t.Fatalf("empty collections deleted: %d", n)
	}
}

func testImagesAndCardArt(t *testing.T, s db.Store) {
	lib := newLibrary(t, s, domain.LibraryShows, "/tv")
	user := newUser("u", domain.RoleUser)
	must(t, s.Users().Create(ctx(), user))
	md := s.Metadata()
	show := insertTitled(t, s, lib, domain.ItemShow, "show:lost", "Lost", "", "")
	season := insertTitled(t, s, lib, domain.ItemSeason, "season:1", "Season 1", show.ID, show.ID)
	ep := insertTitled(t, s, lib, domain.ItemEpisode, "ep:1", "Pilot", season.ID, show.ID)
	ep.IndexNumber, ep.ParentIndexNumber = ip(1), ip(1)
	addFile(t, s, lib, ep, "/tv/lost/s01e01.mkv", "h")
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))

	w := 780
	must(t, md.ReplaceItemImages(ctx(), show.ID, "tmdb", []*domain.Image{
		{Kind: "poster", Source: "remote", URL: "p1", Provider: "tmdb", Language: "en", Width: &w},
		{Kind: "poster", Source: "remote", URL: "p2", Provider: "tmdb", Selected: true},
		{Kind: "backdrop", Source: "remote", URL: "b1", Provider: "tmdb", Selected: true},
	}))
	must(t, md.ReplaceItemImages(ctx(), show.ID, "local", []*domain.Image{
		{Kind: "logo", Source: "local", Path: "/tv/lost/logo.png", Provider: "local", Selected: true},
	}))
	imgs, err := md.ItemImages(ctx(), show.ID)
	must(t, err)
	if len(imgs) != 4 {
		t.Fatalf("images: %d", len(imgs))
	}
	var selectedPoster, otherPoster *domain.Image
	for _, m := range imgs {
		if m.Kind == "poster" && m.Selected {
			selectedPoster = m
		} else if m.Kind == "poster" {
			otherPoster = m
		}
	}
	if selectedPoster == nil || selectedPoster.URL != "p2" || otherPoster.Width == nil || *otherPoster.Width != 780 {
		t.Fatalf("posters: %+v %+v", selectedPoster, otherPoster)
	}
	// Episodes and seasons inherit the show's art; the selected poster wins.
	cw, _ := s.Items().ChildCards(ctx(), user.ID, season.ID)
	if len(cw) != 1 || cw[0].PosterID != selectedPoster.ID || cw[0].BackdropID == "" {
		t.Fatalf("episode card art: %+v", cw)
	}
	must(t, md.SelectImage(ctx(), show.ID, "poster", otherPoster.ID))
	top, _ := s.Items().TopCards(ctx(), user.ID, lib.ID, db.SortTitle, "", 10, 0)
	if top[0].PosterID != otherPoster.ID {
		t.Fatal("selecting a poster did not change the card")
	}
	must(t, md.SetImagePath(ctx(), otherPoster.ID, "/cache/x.jpg"))
	got, _ := md.GetImage(ctx(), otherPoster.ID)
	if got.Path != "/cache/x.jpg" || got.ItemID != show.ID {
		t.Fatalf("image: %+v", got)
	}
	// Replacing one provider's images leaves the others.
	must(t, md.ReplaceItemImages(ctx(), show.ID, "tmdb", nil))
	imgs, _ = md.ItemImages(ctx(), show.ID)
	if len(imgs) != 1 || imgs[0].Kind != "logo" {
		t.Fatalf("after replacing tmdb images: %+v", imgs)
	}
	// Deleting the item removes its images.
	must(t, s.Items().Delete(ctx(), show.ID))
	_, err = md.GetImage(ctx(), imgs[0].ID)
	wantErr(t, err, db.ErrNotFound)
}

func testSearch(t *testing.T, s db.Store) {
	lib := newLibrary(t, s, domain.LibraryMovies, "/m")
	user := newUser("u", domain.RoleUser)
	must(t, s.Users().Create(ctx(), user))
	md := s.Metadata()
	add := func(key, title, original string) *domain.Item {
		it := newItem(lib, domain.ItemMovie, key, title, "", "")
		it.SortTitle = naming.SortTitle(title)
		it.SearchText = naming.SearchText(title, original)
		must(t, s.Items().Insert(ctx(), it))
		addFile(t, s, lib, it, "/m/"+key+".mkv", key)
		return it
	}
	amelie := add("amelie", "Amélie", "Le Fabuleux Destin d'Amélie Poulain")
	add("br", "Blade Runner", "")
	add("br2049", "Blade Runner 2049", "")
	hidden := add("gone", "Blade of Gone", "")
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))
	must(t, s.Media().MarkFileMissing(ctx(), mustFile(t, s, hidden.ID), db.Now()))
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))

	cases := []struct {
		q    string
		want int
		top  string
	}{
		{"amelie", 1, amelie.ID},     // accents ignored
		{"AMÉL", 1, amelie.ID},       // prefix, case and accents
		{"poulain", 1, amelie.ID},    // original title
		{"bla run", 2, ""},           // every word is a prefix
		{"blade runner 2049", 1, ""}, // all words required
		{"blade", 2, ""},             // missing files are not found
		{"zzz", 0, ""},               // nothing
		{"  ", 0, ""},                // empty
		{`" OR 1=1 --`, 0, ""},       // syntax characters are ignored
		{"runner*", 2, ""},           // wildcards typed by users are ignored
	}
	for _, c := range cases {
		got, err := md.Search(ctx(), user.ID, c.q, 10)
		must(t, err)
		if len(got) != c.want {
			t.Errorf("search %q: %d results, want %d", c.q, len(got), c.want)
			continue
		}
		if c.top != "" && got[0].ID != c.top {
			t.Errorf("search %q: top %s", c.q, got[0].Title)
		}
	}
	// A library's search box: only that library's own titles.
	other := newLibrary(t, s, domain.LibraryMovies, "/other")
	if got, _ := md.SearchLibrary(ctx(), user.ID, lib.ID, "blade", 10); len(got) != 2 {
		t.Errorf("library search: %d", len(got))
	}
	for _, id := range []string{other.ID, "not-an-id", ""} {
		if got, err := md.SearchLibrary(ctx(), user.ID, id, "blade", 10); err != nil || len(got) != 0 {
			t.Errorf("search in %q: %d, %v", id, len(got), err)
		}
	}
	// Renaming updates the index.
	amelie.Title, amelie.SearchText = "Amelia", naming.SearchText("Amelia")
	must(t, s.Items().UpdateNaming(ctx(), amelie))
	if got, _ := md.Search(ctx(), user.ID, "poulain", 10); len(got) != 0 {
		t.Fatal("search index not updated after rename")
	}
	if got, _ := md.Search(ctx(), user.ID, "amelia", 10); len(got) != 1 {
		t.Fatal("renamed item not found")
	}
}

func mustFile(t *testing.T, s db.Store, itemID string) string {
	t.Helper()
	_, f := firstFile(t, s, itemID)
	return f.ID
}
