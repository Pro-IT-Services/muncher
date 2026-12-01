package storetest

import (
	"sort"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func titles(cards []*domain.ItemCard) []string {
	out := []string{}
	for _, c := range cards {
		out = append(out, c.Title)
	}
	sort.Strings(out)
	return out
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// testAccess: library grants and age limits apply to every way of listing,
// searching and opening titles.
func testAccess(t *testing.T, s db.Store) {
	movies := newLibrary(t, s, domain.LibraryMovies, "/movies")
	tv := newLibrary(t, s, domain.LibraryShows, "/tv")
	md := s.Metadata()
	rate := func(it *domain.Item, rating string) {
		it.ContentRating = rating
		it.UpdatedAt = db.Now()
		if it.MatchState == "" {
			it.MatchState = domain.MatchUnmatched
		}
		must(t, md.UpdateItem(ctx(), it))
	}
	r := insertTitled(t, s, movies, domain.ItemMovie, "movie:r", "Rated R", "", "")
	pg := insertTitled(t, s, movies, domain.ItemMovie, "movie:pg", "Rated PG", "", "")
	nr := insertTitled(t, s, movies, domain.ItemMovie, "movie:nr", "Unrated", "", "")
	show := insertTitled(t, s, tv, domain.ItemShow, "show:x", "Teen Show", "", "")
	season := insertTitled(t, s, tv, domain.ItemSeason, "show:x:1", "Season 1", show.ID, show.ID)
	ep := insertTitled(t, s, tv, domain.ItemEpisode, "show:x:1:1", "Pilot", season.ID, show.ID)
	rate(r, "R")
	rate(pg, "US:PG")
	rate(nr, "NR")
	rate(show, "TV-14")
	for _, it := range []*domain.Item{r, pg, nr, show, season, ep} {
		addFile(t, s, movies, it, "/f/"+it.ID, it.ID)
	}
	must(t, s.Items().RefreshAvailability(ctx(), movies.ID))
	must(t, s.Items().RefreshAvailability(ctx(), tv.ID))
	if got, _ := s.Items().Get(ctx(), r.ID); got.ContentAge == nil || *got.ContentAge != 17 {
		t.Fatalf("content age of R: %v", got.ContentAge)
	}
	if got, _ := s.Items().Get(ctx(), nr.ID); got.ContentAge != nil {
		t.Fatalf("NR should have no age: %v", *got.ContentAge)
	}

	ten, fourteen := 10, 14
	owner := newUser("owner", domain.RoleOwner)
	owner.AllLibraries = false // irrelevant for admins
	adult := newUser("adult", domain.RoleUser)
	kid := newUser("kid", domain.RoleChild)
	kid.AllLibraries, kid.MaxAge, kid.BlockUnrated, kid.MaxContentRating = false, &ten, true, "PG"
	teen := newUser("teen", domain.RoleUser)
	teen.AllLibraries, teen.MaxAge = false, &fourteen
	for _, u := range []*domain.User{owner, adult, kid, teen} {
		must(t, s.Users().Create(ctx(), u))
	}
	must(t, s.Users().SetLibraries(ctx(), kid.ID, []string{movies.ID}))
	must(t, s.Users().SetLibraries(ctx(), teen.ID, []string{tv.ID, movies.ID}))
	if libs, _ := s.Users().Libraries(ctx(), teen.ID); len(libs) != 2 {
		t.Fatalf("teen libraries: %v", libs)
	}
	gotKid, _ := s.Users().Get(ctx(), kid.ID)
	if gotKid.AllLibraries || gotKid.MaxAge == nil || *gotKid.MaxAge != 10 || !gotKid.BlockUnrated || gotKid.MaxContentRating != "PG" {
		t.Fatalf("kid: %+v", gotKid)
	}

	top := func(u *domain.User, lib *domain.Library) []string {
		c, err := s.Items().TopCards(ctx(), u.ID, lib.ID, db.SortTitle, "", 50, 0)
		must(t, err)
		n, err := s.Items().CountTop(ctx(), u.ID, lib.ID, "")
		must(t, err)
		if int(n) != len(c) {
			t.Fatalf("%s: count %d, cards %d", u.Username, n, len(c))
		}
		return titles(c)
	}
	cases := []struct {
		u    *domain.User
		lib  *domain.Library
		want []string
	}{
		{owner, movies, []string{"Rated PG", "Rated R", "Unrated"}},
		{adult, movies, []string{"Rated PG", "Rated R", "Unrated"}},
		{kid, movies, []string{"Rated PG"}},             // R too old, unrated blocked
		{teen, movies, []string{"Rated PG", "Unrated"}}, // unrated allowed
		{kid, tv, []string{}},                           // no access
		{teen, tv, []string{"Teen Show"}},
	}
	for _, c := range cases {
		if got := top(c.u, c.lib); !same(got, c.want) {
			t.Errorf("%s in %s: %v, want %v", c.u.Username, c.lib.Name, got, c.want)
		}
	}

	visible := func(u *domain.User, it *domain.Item) bool {
		ok, err := s.Items().Visible(ctx(), u.ID, it.ID)
		must(t, err)
		return ok
	}
	if !visible(teen, ep) || !visible(teen, season) || visible(kid, ep) || visible(kid, r) || !visible(kid, pg) ||
		!visible(owner, r) || visible(teen, r) {
		t.Fatal("item visibility")
	}
	if ok, _ := s.Items().Visible(ctx(), db.NewID(), pg.ID); ok {
		t.Fatal("an unknown user sees something")
	}
	for _, c := range []struct {
		u    *domain.User
		lib  *domain.Library
		want bool
	}{{owner, tv, true}, {adult, tv, true}, {kid, tv, false}, {kid, movies, true}, {teen, tv, true}} {
		if ok, _ := s.Users().LibraryVisible(ctx(), c.u.ID, c.lib.ID); ok != c.want {
			t.Errorf("%s sees %s: %v", c.u.Username, c.lib.Name, ok)
		}
	}
	// Episodes inherit their show's rating, in child lists too.
	if kids, _ := s.Items().ChildCards(ctx(), kid.ID, season.ID); len(kids) != 0 {
		t.Fatal("kid lists episodes of a show they cannot see")
	}
	if kids, _ := s.Items().ChildCards(ctx(), teen.ID, season.ID); len(kids) != 1 {
		t.Fatal("teen cannot list episodes")
	}
	// Home rows, search, people and genres apply the same rules.
	if recent, _ := s.Items().RecentlyAdded(ctx(), kid.ID, 50); !same(titles(recent), []string{"Rated PG"}) {
		t.Errorf("kid recently added: %v", titles(recent))
	}
	for _, it := range []*domain.Item{r, pg} {
		must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: kid.ID, ItemID: it.ID, PositionMs: 1000, UpdatedAt: db.Now()}))
	}
	if cw, _ := s.Items().ContinueWatching(ctx(), kid.ID, 10); !same(titles(cw), []string{"Rated PG"}) {
		t.Errorf("kid continue watching: %v", titles(cw))
	}
	if hits, _ := md.Search(ctx(), kid.ID, "rated", 10); !same(titles(hits), []string{"Rated PG"}) {
		t.Errorf("kid search: %v", titles(hits))
	}
	if hits, _ := md.Search(ctx(), adult.ID, "rated", 10); len(hits) != 2 {
		t.Errorf("adult search: %v", titles(hits))
	}
	star, err := md.UpsertPerson(ctx(), &domain.Person{Name: "Only In R", TmdbID: "9001"})
	must(t, err)
	must(t, md.SetItemCredits(ctx(), r.ID, []domain.Credit{{PersonID: star.ID, Role: "actor"}}))
	if p, _ := md.SearchPeople(ctx(), kid.ID, "only in", 5); len(p) != 0 {
		t.Error("kid finds a person known only from an R film")
	}
	if p, _ := md.SearchPeople(ctx(), adult.ID, "only in", 5); len(p) != 1 {
		t.Error("adult cannot find the person")
	}
	if pc, _ := md.PersonCards(ctx(), kid.ID, star.ID); len(pc) != 0 {
		t.Error("kid sees the person's R film")
	}
	must(t, md.SetItemTags(ctx(), r.ID, "genre", []string{"Horror"}))
	must(t, md.SetItemTags(ctx(), pg.ID, "genre", []string{"Family"}))
	if g, _ := md.LibraryGenres(ctx(), kid.ID, movies.ID); len(g) != 1 || g[0].Name != "Family" {
		t.Errorf("kid genres: %+v", g)
	}

	// Who is told about a new title.
	viewers, err := s.Items().ViewersOf(ctx(), r.ID)
	must(t, err)
	sort.Strings(viewers)
	want := []string{owner.ID, adult.ID}
	sort.Strings(want)
	if !same(viewers, want) {
		t.Errorf("viewers of R: %v", viewers)
	}
	adult.Disabled = true
	must(t, s.Users().Update(ctx(), adult))
	if v, _ := s.Items().ViewersOf(ctx(), r.ID); len(v) != 1 {
		t.Error("disabled users are notified")
	}

	// Updating limits takes effect at once.
	kid.MaxAge = nil
	kid.AllLibraries = true
	must(t, s.Users().Update(ctx(), kid))
	if got := top(kid, tv); !same(got, []string{"Teen Show"}) {
		t.Errorf("kid after lifting limits: %v", got)
	}
	wantErr(t, s.Users().Update(ctx(), &domain.User{ID: db.NewID(), Role: domain.RoleUser}), db.ErrNotFound)

	// Content ages for titles rated before ages existed.
	must(t, md.SetContentAge(ctx(), r.ID, nil))
	missing, err := md.ItemsMissingContentAge(ctx(), "", 10)
	must(t, err)
	if len(missing) != 2 { // R (just cleared) and NR (never understood)
		t.Fatalf("missing ages: %+v", missing)
	}
	seventeen := 17
	must(t, md.SetContentAge(ctx(), r.ID, &seventeen))

	// New titles since a time.
	added, err := s.Items().AddedSince(ctx(), movies.ID, db.Now().Add(-time.Hour))
	must(t, err)
	if len(added) != 3 {
		t.Fatalf("added since: %+v", added)
	}

	// Tokens of a user can all be revoked at once.
	dev := &domain.Device{ID: db.NewID(), UserID: teen.ID, ClientDeviceID: "tv", Name: "TV", Client: "c", CreatedAt: db.Now(), LastSeenAt: db.Now()}
	must(t, s.Devices().Insert(ctx(), dev))
	tok := &domain.Token{ID: db.NewID(), UserID: teen.ID, DeviceID: dev.ID, Kind: domain.TokenSession, Hash: "h-teen", CreatedAt: db.Now()}
	must(t, s.Tokens().Insert(ctx(), tok))
	must(t, s.Tokens().RevokeForUser(ctx(), teen.ID, db.Now()))
	if got, _ := s.Tokens().GetByHash(ctx(), "h-teen"); got.RevokedAt == nil {
		t.Fatal("token not revoked")
	}

	// Notifications.
	nf := s.Notifications()
	for i := range 3 {
		must(t, nf.Add(ctx(), &domain.Notification{UserID: teen.ID, Kind: "library.new", Title: "New", Link: "/x",
			CreatedAt: db.Now().Add(time.Duration(i) * time.Second)}))
	}
	list, err := nf.List(ctx(), teen.ID, 2)
	must(t, err)
	if len(list) != 2 || !list[0].CreatedAt.After(list[1].CreatedAt) {
		t.Fatalf("notifications: %+v", list)
	}
	if n, _ := nf.Unread(ctx(), teen.ID); n != 3 {
		t.Fatalf("unread %d", n)
	}
	must(t, nf.MarkAllRead(ctx(), teen.ID, db.Now()))
	if n, _ := nf.Unread(ctx(), teen.ID); n != 0 {
		t.Fatalf("unread after reading %d", n)
	}
	if n, _ := nf.DeleteBefore(ctx(), db.Now().Add(time.Hour)); n != 3 {
		t.Fatalf("deleted %d", n)
	}

	// History per user and since a time.
	must(t, s.Playback().StartPlay(ctx(), &domain.Play{UserID: teen.ID, ItemID: ep.ID, Method: "direct"}))
	must(t, s.Playback().StartPlay(ctx(), &domain.Play{UserID: kid.ID, ItemID: pg.ID, Method: "transcode"}))
	if p, _ := s.Playback().PlaysByUser(ctx(), teen.ID, 10); len(p) != 1 || p[0].ItemID != ep.ID {
		t.Fatalf("teen plays: %+v", p)
	}
	if p, _ := s.Playback().PlaysSince(ctx(), db.Now().Add(-time.Minute)); len(p) != 2 {
		t.Fatalf("plays since: %d", len(p))
	}

	// Deleting a user removes their grants, history and notifications.
	must(t, s.Users().Delete(ctx(), teen.ID))
	wantErr(t, s.Users().Delete(ctx(), teen.ID), db.ErrNotFound)
	if libs, _ := s.Users().Libraries(ctx(), teen.ID); len(libs) != 0 {
		t.Fatal("grants left behind")
	}
	if p, _ := s.Playback().PlaysByUser(ctx(), teen.ID, 10); len(p) != 0 {
		t.Fatal("history left behind")
	}
}
