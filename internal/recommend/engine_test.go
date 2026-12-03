package recommend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
)

// The engine against a real store: reads, caching, feedback and access.

type fixture struct {
	t     *testing.T
	s     db.Store
	lib   *domain.Library
	items map[string]*domain.Item
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) *fixture {
	ctx := context.Background()
	s, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	must(t, err)
	t.Cleanup(func() { s.Close() })
	must(t, s.Migrate(ctx))
	n := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "Movies", Kind: domain.LibraryMovies, CreatedAt: n, UpdatedAt: n, Paths: []string{"/m"}}
	must(t, s.Libraries().Insert(ctx, lib))
	return &fixture{t: t, s: s, lib: lib, items: map[string]*domain.Item{}}
}

func (f *fixture) movie(key string, genres ...string) *domain.Item {
	ctx, n := context.Background(), db.Now()
	it := &domain.Item{ID: db.NewID(), LibraryID: f.lib.ID, Kind: domain.ItemMovie, GroupKey: key, Title: key, SortTitle: key,
		AddedAt: n, UpdatedAt: n}
	must(f.t, f.s.Items().Insert(ctx, it))
	v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: key, CreatedAt: n}
	must(f.t, f.s.Media().InsertVersion(ctx, v))
	must(f.t, f.s.Media().InsertFile(ctx, &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: f.lib.ID, PartIndex: 1,
		Path: "/m/" + key + ".mkv", Size: 1, Mtime: n, ContentHash: key, CreatedAt: n, UpdatedAt: n}))
	must(f.t, f.s.Items().RefreshAvailability(ctx, f.lib.ID))
	must(f.t, f.s.Metadata().SetItemTags(ctx, it.ID, "genre", genres))
	f.items[key] = it
	return it
}

func (f *fixture) user(name string, all bool) *domain.User {
	u := &domain.User{ID: db.NewID(), Username: name, DisplayName: name, PasswordHash: "x", Role: domain.RoleUser,
		CreatedAt: db.Now(), AllLibraries: all}
	must(f.t, f.s.Users().Create(context.Background(), u))
	return u
}

func (f *fixture) watch(u *domain.User, key string) {
	n := db.Now()
	must(f.t, f.s.UserData().Upsert(context.Background(), &domain.UserItemData{UserID: u.ID, ItemID: f.items[key].ID,
		Played: true, PlayCount: 1, LastPlayedAt: &n, UpdatedAt: n}))
}

func homeIDs(t *testing.T, e *Engine, u *domain.User) []string {
	t.Helper()
	rows, err := e.Home(context.Background(), u.ID)
	must(t, err)
	var out []string
	for _, r := range rows {
		out = append(out, ids(r.Picks)...)
	}
	return out
}

func TestEngine(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for k := 0; k < 6; k++ {
		f.movie(fmt.Sprintf("crime%d", k), "Crime", "Thriller")
		f.movie(fmt.Sprintf("comedy%d", k), "Comedy", "Family")
	}
	me := f.user("me", true)
	locked := f.user("locked", false) // no libraries
	f.watch(me, "crime0")
	f.watch(me, "crime1")

	e := New(f.s, nil)
	got := homeIDs(t, e, me)
	if len(got) == 0 || got[0] == f.items["crime0"].ID || got[0] == f.items["crime1"].ID {
		t.Fatalf("home = %v", got)
	}
	k := func(id string) string {
		for key, it := range f.items {
			if it.ID == id {
				return key
			}
		}
		return id
	}
	if top := k(got[0]); top[:5] != "crime" {
		t.Errorf("first pick for a crime watcher is %s", top)
	}
	if slices.Contains(got, f.items["crime0"].ID) {
		t.Error("a watched title is recommended")
	}
	if ids := homeIDs(t, e, locked); len(ids) != 0 {
		t.Errorf("someone without libraries gets %v", ids)
	}

	// Not interested: gone at once, and back when taken back.
	first := f.items[k(got[0])]
	must(t, e.SetNotInterested(ctx, me.ID, first, true))
	if on, err := e.NotInterested(ctx, me.ID, first.ID); err != nil || !on {
		t.Errorf("NotInterested = %v, %v", on, err)
	}
	if slices.Contains(homeIDs(t, e, me), first.ID) {
		t.Error("still recommended after 'not interested'")
	}
	must(t, e.SetNotInterested(ctx, me.ID, first, false))
	if !slices.Contains(homeIDs(t, e, me), first.ID) {
		t.Error("not back after taking 'not interested' back")
	}
	season := &domain.Item{ID: "x", Kind: domain.ItemSeason}
	if err := e.SetNotInterested(ctx, me.ID, season, true); !errors.Is(err, ErrNotRecommendable) {
		t.Errorf("not interested in a season: %v", err)
	}

	// Watching something new changes the rows without waiting.
	f.watch(me, "crime2")
	if slices.Contains(homeIDs(t, e, me), f.items["crime2"].ID) {
		t.Error("just watched, still recommended")
	}

	// More like this.
	sim, err := e.Similar(ctx, me.ID, f.items["comedy0"].ID)
	must(t, err)
	if len(sim) == 0 || k(sim[0].ItemID)[:6] != "comedy" {
		t.Errorf("more like comedy0 = %+v", sim)
	}
	if sim, err := e.Similar(ctx, me.ID, "unknown"); err != nil || len(sim) != 0 {
		t.Errorf("more like an unknown title: %v, %v", sim, err)
	}

	// New titles show up once the index is rebuilt.
	fresh := f.movie("crime-new", "Crime", "Thriller")
	e.Changed()
	if _, _, err := e.rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(homeIDs(t, e, me), fresh.ID) {
		t.Error("a new crime title is not recommended after a rebuild")
	}
}
