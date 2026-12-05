package storetest

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/smartpl"
)

// testSmartPlaylists: every rule field and operator, match all and any,
// every sort, both limits, wildcards and injection attempts in values,
// someone else's play data, library access, the age limit, and how a smart
// playlist is stored.
func testSmartPlaylists(t *testing.T, s db.Store) {
	c := ctx()
	now := db.Now()
	lib := newLibrary(t, s, domain.LibraryMusic, "/music")
	adult := newLibrary(t, s, domain.LibraryMusic, "/music-adult")
	ago := func(days int) time.Time { return now.Add(-time.Duration(days) * 24 * time.Hour) }
	ip := func(n int) *int { return &n }

	alpha := newItem(lib, domain.ItemArtist, "artist:alpha", "Alpha Band", "", "")
	beta := newItem(lib, domain.ItemArtist, "artist:beta", "Beta Band", "", "")
	explicit := newItem(adult, domain.ItemArtist, "artist:explicit", "Explicit", "", "")
	explicit.ContentRating = "R"
	a1 := newItem(lib, domain.ItemAlbum, "album:a1", "First Light", alpha.ID, alpha.ID)
	a1.Year = ip(1995)
	a2 := newItem(lib, domain.ItemAlbum, "album:a2", "Second Wind", alpha.ID, alpha.ID)
	a2.Year = ip(2005)
	b1 := newItem(lib, domain.ItemAlbum, "album:b1", "Bee Sides", beta.ID, beta.ID)
	b1.Year = ip(2015)
	b2 := newItem(lib, domain.ItemAlbum, "album:b2", "Wild_Card", beta.ID, beta.ID)
	x1 := newItem(adult, domain.ItemAlbum, "album:x1", "Adults Only", explicit.ID, explicit.ID)
	for _, it := range []*domain.Item{alpha, beta, explicit, a1, a2, b1, b2, x1} {
		it.AddedAt = ago(300)
		must(t, s.Items().Insert(c, it))
	}
	rate := *explicit
	rate.MatchState, rate.UpdatedAt = domain.MatchUnmatched, now
	must(t, s.Metadata().UpdateItem(c, &rate))

	type track struct {
		it     *domain.Item
		genres []string
		runSec int64 // 0: no length
		days   int   // added this many days ago
	}
	mk := func(l *domain.Library, key, title string, album, artist *domain.Item, year *int, number int, extra string) *domain.Item {
		it := newItem(l, domain.ItemTrack, key, title, album.ID, artist.ID)
		it.Year, it.IndexNumber = year, ip(number)
		if extra != "" {
			it.Extra = extra
		}
		return it
	}
	t1 := &track{mk(lib, "t:1", "Sunrise", a1, alpha, ip(1995), 1, ""), []string{"Rock"}, 200, 100}
	t2 := &track{mk(lib, "t:2", "Noon", a1, alpha, ip(1995), 2, ""), []string{"Rock"}, 180, 50}
	t3 := &track{mk(lib, "t:3", "Dusk", a2, alpha, ip(2005), 1, `{"artists":["Alpha Band","Guest Star"]}`), []string{"Jazz"}, 240, 10}
	t4 := &track{mk(lib, "t:4", "Night 50%", a2, alpha, nil, 2, ""), []string{"Pop Rock"}, 0, 1}
	t5 := &track{mk(lib, "t:5", "Buzz", b1, beta, ip(2015), 1, `{"artists":["Beta Band","Alpha Band"]}`), []string{"Pop"}, 120, 5}
	t8 := &track{mk(lib, "t:8", "Zed", b2, beta, nil, 1, ""), nil, 100, 200}
	t6 := &track{mk(adult, "t:6", "Forbidden", x1, explicit, ip(2001), 1, ""), []string{"Rock"}, 90, 3}
	t7 := &track{mk(lib, "t:7", "Gone", a1, alpha, ip(1995), 3, ""), []string{"Rock"}, 60, 2} // no file: unavailable
	names := map[string]string{}
	for _, tr := range []*track{t1, t2, t3, t4, t5, t8, t6, t7} {
		tr.it.AddedAt = ago(tr.days)
		must(t, s.Items().Insert(c, tr.it))
		names[tr.it.ID] = tr.it.Title
		if len(tr.genres) > 0 {
			must(t, s.Metadata().SetItemTags(c, tr.it.ID, "genre", tr.genres))
		}
		if tr != t7 {
			l := lib
			if tr == t6 {
				l = adult
			}
			addFile(t, s, l, tr.it, "/music/"+tr.it.ID, tr.it.ID)
		}
		if tr.runSec > 0 {
			ms := tr.runSec * 1000
			must(t, s.Items().SetRuntime(c, tr.it.ID, &ms))
		}
	}
	must(t, s.Items().RefreshAvailability(c, lib.ID))
	must(t, s.Items().RefreshAvailability(c, adult.ID))

	listener := newUser("smart-listener", domain.RoleUser)
	listener.AllLibraries = false
	other := newUser("smart-other", domain.RoleUser)
	wide := newUser("smart-wide", domain.RoleUser)
	kid := newUser("smart-kid", domain.RoleChild)
	age := 10
	kid.MaxAge = &age
	for _, u := range []*domain.User{listener, other, wide, kid} {
		must(t, s.Users().Create(c, u))
	}
	must(t, s.Users().SetLibraries(c, listener.ID, []string{lib.ID}))

	play := func(u *domain.User, tr *track, count int, last *time.Time, fav bool) {
		must(t, s.UserData().Upsert(c, &domain.UserItemData{UserID: u.ID, ItemID: tr.it.ID, Played: count > 0,
			PlayCount: count, LastPlayedAt: last, Favorite: fav, UpdatedAt: now}))
	}
	d2, d40 := ago(2), ago(40)
	play(listener, t1, 3, &d2, true)
	play(listener, t2, 1, &d40, false)
	// Someone else's plays and favourites must not count for the listener.
	d1 := ago(1)
	play(other, t3, 9, &d1, true)
	play(other, t8, 4, &d1, true)

	// Thumbs: the listener likes Noon and dislikes Dusk; the other person
	// likes Sunrise and Zed and dislikes Noon. Only the owner's count.
	thumb := func(u *domain.User, tr *track, v int) {
		must(t, s.Recommend().SetRating(c, u.ID, tr.it.ID, v, now))
	}
	thumb(listener, t2, 1)
	thumb(listener, t3, -1)
	thumb(other, t1, 1)
	thumb(other, t8, 1)
	thumb(other, t2, -1)

	run := func(u *domain.User, r domain.SmartRules) []string {
		t.Helper()
		hits, err := s.Playlists().Smart(c, u.ID, r, now)
		if err != nil {
			t.Fatalf("rules %+v: %v", r, err)
		}
		out := make([]string, len(hits))
		for i, h := range hits {
			out[i] = names[h.ID]
		}
		return out
	}
	rules := func(match string, rs ...domain.SmartRule) domain.SmartRules {
		return domain.SmartRules{Kind: "song", Match: match, Rules: rs, Sort: "title"}
	}
	rule := func(field, op string, v any, v2 ...any) domain.SmartRule {
		r := domain.SmartRule{Field: field, Op: op, Value: v}
		if len(v2) > 0 {
			r.Value2 = v2[0]
		}
		return r
	}
	one := func(r domain.SmartRule) []string { return run(listener, rules("all", r)) }
	same := func(label string, got []string, want ...string) {
		t.Helper()
		g, w := append([]string{}, got...), append([]string{}, want...)
		sort.Strings(g)
		sort.Strings(w)
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: got %v, want %v", label, got, want)
		}
	}
	// Titles of the base set; Gone has no file and Forbidden is in the other library.
	same("no rules", run(listener, rules("all")), "Sunrise", "Noon", "Dusk", "Night 50%", "Buzz", "Zed")

	// Text fields: is, is_not, contains, not_contains; case-blind, folded for genres.
	same("genre is", one(rule("genre", "is", "rock")), "Sunrise", "Noon")
	same("genre is caps", one(rule("genre", "is", "ROCK")), "Sunrise", "Noon")
	same("genre contains", one(rule("genre", "contains", "rock")), "Sunrise", "Noon", "Night 50%")
	same("genre is_not", one(rule("genre", "is_not", "rock")), "Dusk", "Night 50%", "Buzz", "Zed")
	same("genre not_contains", one(rule("genre", "not_contains", "rock")), "Dusk", "Buzz", "Zed")
	same("artist is", one(rule("artist", "is", "alpha band")), "Sunrise", "Noon", "Dusk", "Night 50%", "Buzz")
	same("artist is guest", one(rule("artist", "is", "GUEST STAR")), "Dusk")
	same("artist is beta", one(rule("artist", "is", "Beta Band")), "Buzz", "Zed")
	same("artist contains", one(rule("artist", "contains", "lph")), "Sunrise", "Noon", "Dusk", "Night 50%", "Buzz")
	same("artist is_not", one(rule("artist", "is_not", "Alpha Band")), "Zed")
	same("artist not_contains", one(rule("artist", "not_contains", "guest")), "Sunrise", "Noon", "Night 50%", "Buzz", "Zed")
	same("album artist is", one(rule("album_artist", "is", "Beta Band")), "Buzz", "Zed")
	same("album artist ignores guests", one(rule("album_artist", "is", "Guest Star")))
	same("album artist contains", one(rule("album_artist", "contains", "alpha")), "Sunrise", "Noon", "Dusk", "Night 50%")
	same("album is", one(rule("album", "is", "second wind")), "Dusk", "Night 50%")
	same("album contains", one(rule("album", "contains", "WIND")), "Dusk", "Night 50%")
	same("album is_not", one(rule("album", "is_not", "second wind")), "Sunrise", "Noon", "Buzz", "Zed")
	same("album not_contains", one(rule("album", "not_contains", "wind")), "Sunrise", "Noon", "Buzz", "Zed")

	// LIKE wildcards in a value are text, not wildcards.
	same("underscore matches itself", one(rule("album", "is", "Wild_Card")), "Zed")
	same("underscore is no wildcard", one(rule("album", "is", "Wild_Car")))
	same("percent is no wildcard", one(rule("album", "is", "Wild%Card")))
	same("percent in contains", one(rule("album", "contains", "d%C")))
	same("underscore in contains", one(rule("album", "contains", "d_C")), "Zed")
	same("percent alone", one(rule("album", "contains", "%")))
	same("backslash", one(rule("artist", "contains", `\`)))
	same("genre wildcard", one(rule("genre", "contains", "r%k")))

	// Numbers.
	same("year between", one(rule("year", "between", 1990, 2000)), "Sunrise", "Noon")
	same("year gte (album year fills in)", one(rule("year", "gte", 2005)), "Dusk", "Night 50%", "Buzz")
	same("year eq", one(rule("year", "eq", 2015)), "Buzz")
	same("year lt", one(rule("year", "lt", 2000)), "Sunrise", "Noon")
	same("year lte", one(rule("year", "lte", 2005)), "Sunrise", "Noon", "Dusk", "Night 50%")
	same("year gt", one(rule("year", "gt", 1995)), "Dusk", "Night 50%", "Buzz")
	same("year ne", one(rule("year", "ne", 1995)), "Dusk", "Night 50%", "Buzz")
	same("play count gt", one(rule("play_count", "gt", 0)), "Sunrise", "Noon")
	same("play count eq", one(rule("play_count", "eq", 0)), "Dusk", "Night 50%", "Buzz", "Zed")
	same("play count gte", one(rule("play_count", "gte", 3)), "Sunrise")
	same("play count lte", one(rule("play_count", "lte", 1)), "Noon", "Dusk", "Night 50%", "Buzz", "Zed")
	same("play count lt", one(rule("play_count", "lt", 1)), "Dusk", "Night 50%", "Buzz", "Zed")
	same("play count between", one(rule("play_count", "between", 1, 2)), "Noon")
	same("play count ne", one(rule("play_count", "ne", 3)), "Noon", "Dusk", "Night 50%", "Buzz", "Zed")
	same("length gt", one(rule("length", "gt", 200)), "Dusk")
	same("length gte", one(rule("length", "gte", 180)), "Sunrise", "Noon", "Dusk")
	same("length lte (unknown length never matches)", one(rule("length", "lte", 0)))
	same("length between", one(rule("length", "between", 100, 150)), "Buzz", "Zed")
	same("length eq", one(rule("length", "eq", 120)), "Buzz")
	same("length lt", one(rule("length", "lt", 120)), "Zed")
	same("length ne", one(rule("length", "ne", 120)), "Sunrise", "Noon", "Dusk", "Zed")

	// Time: added, played; "not played within" includes never played.
	same("added within", one(rule("added", "within", 7)), "Night 50%", "Buzz")
	same("added not within", one(rule("added", "not_within", 30)), "Sunrise", "Noon", "Zed")
	same("played within", one(rule("played", "within", 7)), "Sunrise")
	same("played not within", one(rule("played", "not_within", 7)), "Noon", "Dusk", "Night 50%", "Buzz", "Zed")
	same("played not within 30", one(rule("played", "not_within", 30)), "Noon", "Dusk", "Night 50%", "Buzz", "Zed")
	same("played within 60", one(rule("played", "within", 60)), "Sunrise", "Noon")
	same("favourite", one(rule("favorite", "is", true)), "Sunrise")
	same("not favourite", one(rule("favorite", "is", false)), "Noon", "Dusk", "Night 50%", "Buzz", "Zed")

	// Rating: the owner's thumbs only.
	same("rating up", one(rule("rating", "is", "up")), "Noon")
	same("rating down", one(rule("rating", "is", "down")), "Dusk")
	same("not rated", one(rule("rating", "is", "none")), "Sunrise", "Night 50%", "Buzz", "Zed")
	same("not thumbs down", one(rule("rating", "is_not", "down")), "Sunrise", "Noon", "Night 50%", "Buzz", "Zed")
	same("not thumbs up", one(rule("rating", "is_not", "up")), "Sunrise", "Dusk", "Night 50%", "Buzz", "Zed")
	same("rating and genre", run(listener, rules("all", rule("rating", "is_not", "down"), rule("genre", "is", "rock"))), "Sunrise", "Noon")
	same("other person's rating up", run(other, rules("all", rule("rating", "is", "up"))), "Sunrise", "Zed")
	same("other person's rating down", run(other, rules("all", rule("rating", "is", "down"))), "Noon")

	// Match any and all.
	same("any", run(listener, rules("any", rule("genre", "is", "jazz"), rule("favorite", "is", true))), "Sunrise", "Dusk")
	same("all", run(listener, rules("all", rule("genre", "contains", "rock"), rule("played", "not_within", 7))), "Noon", "Night 50%")
	same("any of one", run(listener, rules("any", rule("genre", "is", "pop"))), "Buzz")

	// The listener's own data only: the other person's plays and favourites are theirs.
	same("other person's data", run(other, rules("all", rule("play_count", "gt", 0))), "Dusk", "Zed")
	same("other person's favourite", run(other, rules("all", rule("favorite", "is", true))), "Dusk", "Zed")

	// Sorts.
	sorted := func(sortBy string, desc bool) []string {
		r := rules("all")
		r.Sort, r.Desc = sortBy, desc
		return run(listener, r)
	}
	eq := func(label string, got []string, want ...string) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", label, got, want)
		}
	}
	eq("title", sorted("title", false), "Buzz", "Dusk", "Night 50%", "Noon", "Sunrise", "Zed")
	eq("title desc", sorted("title", true), "Zed", "Sunrise", "Noon", "Night 50%", "Dusk", "Buzz")
	eq("added", sorted("added", false), "Zed", "Sunrise", "Noon", "Dusk", "Buzz", "Night 50%")
	eq("added desc", sorted("added", true), "Night 50%", "Buzz", "Dusk", "Noon", "Sunrise", "Zed")
	eq("year", sorted("year", false), "Zed", "Noon", "Sunrise", "Dusk", "Night 50%", "Buzz")
	eq("year desc", sorted("year", true), "Buzz", "Dusk", "Night 50%", "Noon", "Sunrise", "Zed")
	eq("artist", sorted("artist", false), "Sunrise", "Noon", "Dusk", "Night 50%", "Zed", "Buzz")
	eq("artist desc first", sorted("artist", true)[:2], "Zed", "Buzz")
	eq("played desc", sorted("played", true)[:2], "Sunrise", "Noon")
	eq("played asc last", sorted("played", false)[4:], "Noon", "Sunrise")
	eq("play count desc", sorted("play_count", true)[:2], "Sunrise", "Noon")
	eq("play count asc last", sorted("play_count", false)[4:], "Noon", "Sunrise")
	rnd := sorted("random", false)
	same("random keeps the set", rnd, "Sunrise", "Noon", "Dusk", "Night 50%", "Buzz", "Zed")
	differs := false
	for i := 0; i < 12 && !differs; i++ {
		differs = !reflect.DeepEqual(sorted("random", false), rnd)
	}
	if !differs {
		t.Error("random order never changed")
	}

	// Limits.
	r := rules("all")
	r.Limit = domain.SmartLimit{Count: 2}
	eq("count", run(listener, r), "Buzz", "Dusk")
	r.Sort, r.Limit = "added", domain.SmartLimit{Minutes: 6}
	eq("minutes", run(listener, r), "Zed", "Sunrise") // 100 s + 200 s; Noon would pass 360 s
	r.Limit = domain.SmartLimit{Minutes: 1}
	eq("minutes keeps one song", run(listener, r), "Zed")
	r.Limit = domain.SmartLimit{Count: 1, Minutes: 1}
	if _, err := s.Playlists().Smart(c, listener.ID, r, now); err == nil {
		t.Error("count and minutes together should be refused")
	}

	// Who sees what: library access and the age limit, with the same rules.
	rock := rules("all", rule("genre", "is", "rock"))
	same("listener (one library)", run(listener, rock), "Sunrise", "Noon")
	same("wide (every library)", run(wide, rock), "Sunrise", "Noon", "Forbidden")
	same("kid (age 10)", run(kid, rock), "Sunrise", "Noon")
	same("unknown person", run(&domain.User{ID: db.NewID()}, rules("all")))
	if got := run(&domain.User{ID: "not-an-id"}, rules("all")); len(got) != 0 {
		t.Errorf("malformed person id: %v", got)
	}

	// Injection: text is only ever a bound value; names and operators come from a fixed list.
	for _, v := range []string{`'; DROP TABLE items; --`, `" OR 1=1 --`, `x') OR ('1'='1`, "a\u0000b", `%' OR '1'='1`} {
		for _, f := range []string{"genre", "artist", "album_artist", "album"} {
			for _, op := range []string{"is", "contains", "is_not"} {
				_, err := s.Playlists().Smart(c, listener.ID, rules("all", rule(f, op, v)), now)
				var se *smartpl.Error
				if err != nil && !errors.As(err, &se) {
					t.Errorf("%s %s %q: %v", f, op, v, err)
				}
				if err == nil {
					if got := run(listener, rules("all", rule(f, op, v))); op != "is_not" && len(got) != 0 {
						t.Errorf("%s %s %q matched %v", f, op, v, got)
					}
				}
			}
		}
	}
	for _, bad := range []domain.SmartRules{
		rules("all", rule("title; DROP TABLE items", "is", "x")),
		rules("all", rule("genre", "is; DROP TABLE items", "x")),
		rules("all", rule("genre", "like", "x")),
		rules("all", rule("password_hash", "is", "x")),
		rules("all", rule("rating", "gt", 3)),
		rules("all", rule("year", "gt", "1990")),
		rules("all", rule("year", "gt", "1990; DROP TABLE items")),
		rules("all", rule("favorite", "is", "yes")),
	} {
		_, err := s.Playlists().Smart(c, listener.ID, bad, now)
		var se *smartpl.Error
		if !errors.As(err, &se) {
			t.Errorf("%+v: error %v, want a rule error", bad.Rules, err)
		}
	}
	badSort := rules("all")
	badSort.Sort = "i.id; DROP TABLE items"
	if _, err := s.Playlists().Smart(c, listener.ID, badSort, now); err == nil {
		t.Error("unknown sort accepted")
	}
	if n, err := s.Items().Get(c, t1.it.ID); err != nil || n.Title != "Sunrise" {
		t.Fatalf("items table damaged: %v", err)
	}

	// Storage: rules are kept in canonical form, a smart playlist has no entries,
	// and bad rules are refused before anything is written.
	stored := rules("any", rule("genre", "is", "  Rock  "), rule("year", "between", float64(1990), float64(2000)))
	stored.Limit = domain.SmartLimit{Count: 25}
	pl := &domain.Playlist{UserID: listener.ID, Name: "Smart", Rules: &stored}
	must(t, s.Playlists().Insert(c, pl))
	got, err := s.Playlists().Get(c, pl.ID)
	must(t, err)
	if got.Rules == nil || got.Rules.Match != "any" || got.Rules.Limit.Count != 25 || len(got.Rules.Rules) != 2 {
		t.Fatalf("stored rules: %+v", got.Rules)
	}
	if v, _ := got.Rules.Rules[0].Value.(string); v != "Rock" {
		t.Fatalf("text value kept as sent: %q", v)
	}
	same("stored rules run", run(listener, *got.Rules), "Sunrise", "Noon")
	es, err := s.Playlists().Entries(c, pl.ID)
	must(t, err)
	if len(es) != 0 {
		t.Fatalf("a smart playlist has entries: %v", es)
	}
	list, err := s.Playlists().ListByUser(c, listener.ID)
	must(t, err)
	if len(list) != 1 || list[0].Rules == nil {
		t.Fatalf("list: %+v", list)
	}
	manual := &domain.Playlist{UserID: listener.ID, Name: "Manual"}
	must(t, s.Playlists().Insert(c, manual))
	if g, _ := s.Playlists().Get(c, manual.ID); g.Rules != nil {
		t.Fatalf("a manual playlist has rules: %+v", g.Rules)
	}
	next := rules("all", rule("favorite", "is", true))
	must(t, s.Playlists().SetRules(c, pl.ID, next, db.Now()))
	if g, _ := s.Playlists().Get(c, pl.ID); g.Rules == nil || g.Rules.Match != "all" || len(g.Rules.Rules) != 1 {
		t.Fatalf("after SetRules: %+v", g.Rules)
	}
	var se *smartpl.Error
	if err := s.Playlists().SetRules(c, pl.ID, rules("all", rule("nope", "is", "x")), db.Now()); !errors.As(err, &se) {
		t.Fatalf("bad rules stored: %v", err)
	}
	if err := s.Playlists().Insert(c, &domain.Playlist{UserID: listener.ID, Name: "Bad", Rules: &domain.SmartRules{Kind: "movie"}}); !errors.As(err, &se) {
		t.Fatalf("bad kind stored: %v", err)
	}
	if err := s.Playlists().SetRules(c, db.NewID(), next, db.Now()); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("rules of a missing playlist: %v", err)
	}
	if g, _ := s.Playlists().Get(c, pl.ID); strings.Contains(g.Name, "Bad") || len(g.Rules.Rules) != 1 {
		t.Fatalf("playlist changed by refused rules: %+v", g)
	}
}

// testSmartUnicode: text rules ignore case for non-ASCII letters on both
// databases ("ÉDITH PIAF" is "Édith Piaf").
func testSmartUnicode(t *testing.T, s db.Store) {
	c := ctx()
	lib := newLibrary(t, s, domain.LibraryMusic, "/music")
	artist := newItem(lib, domain.ItemArtist, "artist:piaf", "Édith Piaf", "", "")
	album := newItem(lib, domain.ItemAlbum, "album:piaf", "Là-Bas, Ça Vaut Mieux", artist.ID, artist.ID)
	track := newItem(lib, domain.ItemTrack, "t:rose", "La Vie en Rose", album.ID, artist.ID)
	track.Extra = `{"artists":["Édith Piaf","Ñandú Özgür"]}`
	for _, it := range []*domain.Item{artist, album, track} {
		must(t, s.Items().Insert(c, it))
	}
	addFile(t, s, lib, track, "/music/rose", "h")
	must(t, s.Items().RefreshAvailability(c, lib.ID))
	u := newUser("unicode", domain.RoleUser)
	must(t, s.Users().Create(c, u))
	n := func(field, op, v string) int {
		hits, err := s.Playlists().Smart(c, u.ID, domain.SmartRules{Rules: []domain.SmartRule{{Field: field, Op: op, Value: v}}}, db.Now())
		must(t, err)
		return len(hits)
	}
	for _, tc := range []struct {
		field, op, v string
		want         int
	}{
		{"artist", "is", "ÉDITH PIAF", 1}, {"artist", "is", "édith piaf", 1}, {"artist", "contains", "ÑANDÚ", 1},
		{"artist", "contains", "özgür", 1}, {"artist", "is_not", "ÉDITH PIAF", 0}, {"album_artist", "is", "éDITH pIAF", 1},
		{"album", "contains", "ÇA VAUT", 1}, {"album", "is", "LÀ-BAS, ÇA VAUT MIEUX", 1}, {"album", "not_contains", "ÇA", 0},
		{"artist", "is", "Edith Piaf", 0},
	} {
		if got := n(tc.field, tc.op, tc.v); got != tc.want {
			t.Errorf("%s %s %q: %d songs, want %d", tc.field, tc.op, tc.v, got, tc.want)
		}
	}
}
