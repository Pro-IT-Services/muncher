package storetest

import (
	"errors"
	"reflect"
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// testMusic: music kinds, availability up the artist → album → track tree,
// album running times, age limits that leave music alone, and playlists.
func testMusic(t *testing.T, s db.Store) {
	c := ctx()
	lib := newLibrary(t, s, domain.LibraryMusic, "/music")
	artist := newItem(lib, domain.ItemArtist, "artist:a", "Artist", "", "")
	album := newItem(lib, domain.ItemAlbum, "album:a:b", "Album", artist.ID, artist.ID)
	one := newItem(lib, domain.ItemTrack, "track:1", "One", album.ID, artist.ID)
	two := newItem(lib, domain.ItemTrack, "track:2", "Two", album.ID, artist.ID)
	two.Extra = `{"artists":["Artist","Guest"]}`
	for _, it := range []*domain.Item{artist, album, one, two} {
		must(t, s.Items().Insert(c, it))
	}
	_, f1 := addFile(t, s, lib, one, "/music/a/b/1.flac", "h1")
	addFile(t, s, lib, two, "/music/a/b/2.flac", "h2")
	for id, ms := range map[string]int64{one.ID: 1000, two.ID: 2500} {
		ms := ms
		must(t, s.Items().SetRuntime(c, id, &ms))
	}
	must(t, s.Items().RefreshAvailability(c, lib.ID))
	got, err := s.Items().Get(c, album.ID)
	must(t, err)
	if !got.Available || got.RuntimeMs == nil || *got.RuntimeMs != 3500 {
		t.Fatalf("album after refresh: available %v runtime %v", got.Available, got.RuntimeMs)
	}
	if g, _ := s.Items().Get(c, two.ID); g.Extra != `{"artists":["Artist","Guest"]}` && g.Extra != `{"artists": ["Artist", "Guest"]}` {
		t.Fatalf("track extra: %s", g.Extra)
	}
	must(t, s.Items().SetExtra(c, two.ID, `{"artists":["Guest"]}`, db.Now()))

	// A child-safe account with "block unrated" still sees music.
	kid := newUser("kid", domain.RoleChild)
	age := 7
	kid.MaxAge, kid.BlockUnrated = &age, true
	must(t, s.Users().Create(c, kid))
	if vis, err := s.Items().Visible(c, kid.ID, one.ID); err != nil || !vis {
		t.Fatalf("music hidden by the age limit: %v %v", vis, err)
	}
	ids, _, err := s.Items().Query(c, domain.ItemQuery{UserID: kid.ID, ParentID: artist.ID, Recursive: true,
		Kinds: []domain.ItemKind{domain.ItemTrack}, Sort: domain.QuerySortIndex})
	must(t, err)
	if len(ids) != 2 {
		t.Fatalf("tracks under the artist: %v", ids)
	}

	// Playlists.
	owner := newUser("listener", domain.RoleUser)
	must(t, s.Users().Create(c, owner))
	pl := &domain.Playlist{UserID: owner.ID, Name: "Road trip"}
	must(t, s.Playlists().Insert(c, pl))
	other := &domain.Playlist{UserID: owner.ID, Name: "another"}
	must(t, s.Playlists().Insert(c, other))
	entries, err := s.Playlists().AddEntries(c, pl.ID, []string{two.ID, one.ID, two.ID}, db.Now())
	must(t, err)
	if len(entries) != 3 || entries[2].Position != 2 {
		t.Fatalf("added: %+v", entries)
	}
	more, err := s.Playlists().AddEntries(c, pl.ID, []string{one.ID}, db.Now())
	must(t, err)
	if more[0].Position != 3 {
		t.Fatalf("appended at %d", more[0].Position)
	}
	list, err := s.Playlists().ListByUser(c, owner.ID)
	must(t, err)
	if len(list) != 2 || list[0].Name != "another" || list[1].Count != 4 || list[1].DurationMs != 2500*2+1000*2 {
		t.Fatalf("playlists: %+v %+v", list[0], list[1])
	}
	must(t, s.Playlists().RemoveEntry(c, pl.ID, entries[0].ID, db.Now()))
	if err := s.Playlists().RemoveEntry(c, other.ID, entries[1].ID, db.Now()); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("removing another playlist's entry: %v", err)
	}
	must(t, s.Playlists().SetOrder(c, pl.ID, []string{more[0].ID, entries[2].ID, entries[1].ID}, db.Now()))
	es, err := s.Playlists().Entries(c, pl.ID)
	must(t, err)
	var order []string
	for _, e := range es {
		order = append(order, e.ItemID)
	}
	if !reflect.DeepEqual(order, []string{one.ID, two.ID, one.ID}) {
		t.Fatalf("order: %v", order)
	}
	// A track that goes missing leaves the counts but keeps its place.
	must(t, s.Media().MarkFileMissing(c, f1.ID, db.Now()))
	must(t, s.Items().RefreshAvailability(c, lib.ID))
	p, err := s.Playlists().Get(c, pl.ID)
	must(t, err)
	if p.Count != 1 || p.DurationMs != 2500 {
		t.Fatalf("counts with a missing track: %+v", p)
	}
	if n, _ := s.Playlists().CountEntries(c, pl.ID); n != 3 {
		t.Fatalf("entries with a missing track: %d", n)
	}
	must(t, s.Playlists().Rename(c, pl.ID, "Trip", db.Now()))
	// Deleting a track removes its entries; deleting the person, their playlists.
	must(t, s.Items().Delete(c, one.ID))
	if n, _ := s.Playlists().CountEntries(c, pl.ID); n != 1 {
		t.Fatalf("entries after deleting a track: %d", n)
	}
	must(t, s.Users().Delete(c, owner.ID))
	if _, err := s.Playlists().Get(c, pl.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("playlist of a deleted user: %v", err)
	}
	if err := s.Playlists().Delete(c, pl.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("deleting a gone playlist: %v", err)
	}
}

// testBooks: book kinds come from the kind tables (unknown kinds are
// refused), books credit authors and narrators, and a reader's place is kept.
func testBooks(t *testing.T, s db.Store) {
	c := ctx()
	lib := newLibrary(t, s, domain.LibraryBooks, "/books")
	if err := s.Libraries().Insert(c, &domain.Library{ID: db.NewID(), Name: "x", Kind: "nonsense", CreatedAt: db.Now(), UpdatedAt: db.Now()}); err == nil {
		t.Fatal("a library of an unknown kind was stored")
	}
	book := newItem(lib, domain.ItemBook, "book:a:b", "Book", "", "")
	audio := newItem(lib, domain.ItemAudiobook, "audiobook:a:b", "Audio", "", "")
	must(t, s.Items().Insert(c, book))
	must(t, s.Items().Insert(c, audio))
	if err := s.Items().Insert(c, newItem(lib, "nonsense", "x", "X", "", "")); err == nil {
		t.Fatal("an item of an unknown kind was stored")
	}
	p, err := s.Metadata().UpsertPerson(c, &domain.Person{Name: "Ursula K. Le Guin"})
	must(t, err)
	n, err := s.Metadata().UpsertPerson(c, &domain.Person{Name: "A Narrator"})
	must(t, err)
	must(t, s.Metadata().SetItemCredits(c, audio.ID, []domain.Credit{{PersonID: p.ID, Role: "author"}, {PersonID: n.ID, Role: "narrator"}}))
	addFile(t, s, lib, audio, "/books/a/1.mp3", "h1")
	must(t, s.Items().RefreshAvailability(c, lib.ID))
	admin := newUser("librarian", domain.RoleAdmin)
	must(t, s.Users().Create(c, admin))
	authors, err := s.Metadata().LibraryPeople(c, admin.ID, lib.ID, "author")
	must(t, err)
	if len(authors) != 1 || authors[0].Name != "Ursula K. Le Guin" || authors[0].Credits != 1 {
		t.Fatalf("authors: %+v", authors)
	}
	col, err := s.Metadata().UpsertCollection(c, &domain.Collection{LibraryID: lib.ID, Title: "Earthsea", TmdbID: "series:earthsea"})
	must(t, err)
	must(t, s.Metadata().SetItemCollections(c, audio.ID, []string{col.ID}))
	series, err := s.Metadata().LibraryCollections(c, admin.ID, lib.ID)
	must(t, err)
	if len(series) != 1 || series[0].Title != "Earthsea" || series[0].Items != 1 {
		t.Fatalf("series: %+v", series)
	}
	// A book rated above a child's limit shows neither its author nor its series.
	kid := newUser("bookkid", domain.RoleChild)
	age := 7
	kid.MaxAge = &age
	must(t, s.Users().Create(c, kid))
	must(t, s.Metadata().SetContentAge(c, audio.ID, &[]int{16}[0]))
	if got, _ := s.Metadata().LibraryPeople(c, kid.ID, lib.ID, "author"); len(got) != 0 {
		t.Fatalf("authors of a book a child may not see: %+v", got)
	}
	if got, _ := s.Metadata().LibraryCollections(c, kid.ID, lib.ID); len(got) != 0 {
		t.Fatalf("series of a book a child may not see: %+v", got)
	}
	u := newUser("reader", domain.RoleUser)
	must(t, s.Users().Create(c, u))
	must(t, s.UserData().Upsert(c, &domain.UserItemData{UserID: u.ID, ItemID: book.ID, Locator: `{"spine":3}`, UpdatedAt: db.Now()}))
	d, err := s.UserData().Get(c, u.ID, book.ID)
	must(t, err)
	if d.Locator != `{"spine":3}` && d.Locator != `{"spine": 3}` {
		t.Fatalf("locator: %q", d.Locator)
	}
}
