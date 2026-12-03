package recommend

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"muncher/internal/domain"
)

// A synthetic server: an anime library, western movies of several kinds,
// family animation, documentaries and a three-part film series.

var now = time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)

type lib struct {
	cat   domain.RecCatalog
	kind  map[string]string // item → group, for checks
	title map[string]string
	seed  uint32
}

func (l *lib) rnd(n int) int {
	l.seed = l.seed*1664525 + 1013904223
	return int(l.seed>>16) % n
}

type spec struct {
	group    string
	lib      domain.LibraryKind
	kind     domain.ItemKind
	lang     string
	genres   [][]string // one set is picked per title
	keywords []string
	studios  []string
	people   []string // directors to pick from
	actors   []string
	episodes int
}

func (l *lib) add(id, title string, sp spec, year int, rating float64, added time.Time, extra ...string) {
	l.cat.Items = append(l.cat.Items, domain.RecItem{ID: id, LibraryID: string(sp.lib), LibraryKind: sp.lib, Kind: sp.kind,
		Title: title, Year: year, Rating: rating, Language: sp.lang, AddedAt: added, Episodes: sp.episodes})
	l.kind[id], l.title[id] = sp.group, title
	tag := func(kind, name string) {
		l.cat.Tags = append(l.cat.Tags, domain.RecTag{ItemID: id, Kind: kind, Name: name})
	}
	for _, g := range sp.genres[l.rnd(len(sp.genres))] {
		tag("genre", g)
	}
	for k := 0; k < 3; k++ {
		tag("keyword", sp.keywords[l.rnd(len(sp.keywords))])
	}
	tag("studio", sp.studios[l.rnd(len(sp.studios))])
	role := "director"
	if sp.kind == domain.ItemShow {
		role = "creator"
	}
	d := sp.people[l.rnd(len(sp.people))]
	l.cat.Credits = append(l.cat.Credits, domain.RecCredit{ItemID: id, PersonID: d, Name: d, Role: role})
	for k := 0; k < 3; k++ {
		a := sp.actors[l.rnd(len(sp.actors))]
		l.cat.Credits = append(l.cat.Credits, domain.RecCredit{ItemID: id, PersonID: a, Name: a, Role: "actor", Order: k})
	}
	for _, e := range extra {
		tag("keyword", e)
	}
}

var (
	animeSpec = spec{group: "anime", lib: domain.LibraryAnime, kind: domain.ItemShow, lang: "ja", episodes: 12,
		genres:   [][]string{{"Animation", "Action", "Fantasy"}, {"Animation", "Comedy"}, {"Animation", "Drama", "Fantasy"}, {"Animation", "Action", "Adventure"}},
		keywords: []string{"anime", "based on manga", "shounen", "isekai", "magic", "school"},
		studios:  []string{"Mappa", "Madhouse", "Bones", "Ufotable"},
		people:   []string{"Hayao A", "Makoto B", "Mamoru C", "Satoshi D"},
		actors:   []string{"Kana H", "Yuki K", "Mamoru M", "Rie T", "Hiro S"}}
	actionSpec = spec{group: "action", lib: domain.LibraryMovies, kind: domain.ItemMovie, lang: "en",
		genres:   [][]string{{"Action", "Thriller"}, {"Crime", "Thriller"}, {"Action", "Crime"}},
		keywords: []string{"heist", "police", "revenge", "car chase", "assassin", "gang"},
		studios:  []string{"Warner Bros.", "Universal", "Lionsgate"},
		people:   []string{"Michael M", "David F", "Chad S", "Kathryn B"},
		actors:   []string{"Keanu R", "Tom H", "Charlize T", "Jason S", "Denzel W"}}
	romanceSpec = spec{group: "romance", lib: domain.LibraryMovies, kind: domain.ItemMovie, lang: "en",
		genres:   [][]string{{"Romance", "Drama"}, {"Romance", "Comedy"}, {"Drama"}},
		keywords: []string{"love", "wedding", "paris", "friendship", "small town", "letters"},
		studios:  []string{"Focus Features", "Working Title"},
		people:   []string{"Richard C", "Nora E", "Greta G"},
		actors:   []string{"Julia R", "Hugh G", "Emma S", "Ryan G", "Saoirse R"}}
	scifiSpec = spec{group: "scifi", lib: domain.LibraryMovies, kind: domain.ItemMovie, lang: "en",
		genres:   [][]string{{"Science Fiction", "Adventure"}, {"Science Fiction", "Thriller"}, {"Science Fiction", "Drama"}},
		keywords: []string{"space", "time travel", "alien", "robot", "dystopia", "future"},
		studios:  []string{"Legendary", "20th Century", "Paramount"},
		people:   []string{"Denis V", "Christopher N", "Ridley S"},
		actors:   []string{"Amy A", "Matthew M", "Sigourney W", "Oscar I", "Zendaya C"}}
	docSpec = spec{group: "doc", lib: domain.LibraryDocumentaries, kind: domain.ItemMovie, lang: "en",
		genres:   [][]string{{"Documentary"}, {"Documentary", "History"}},
		keywords: []string{"nature", "ocean", "war", "biography", "wildlife", "science"},
		studios:  []string{"BBC", "Netflix", "National Geographic"},
		people:   []string{"David A", "Werner H", "Ken B"},
		actors:   []string{"David A", "Narrator X", "Narrator Y"}}
	familySpec = spec{group: "family", lib: domain.LibraryMovies, kind: domain.ItemMovie, lang: "en",
		genres:   [][]string{{"Animation", "Family", "Comedy"}, {"Animation", "Family", "Adventure"}},
		keywords: []string{"talking animals", "toy", "friendship", "princess", "musical"},
		studios:  []string{"Pixar", "DreamWorks"},
		people:   []string{"Pete D", "Brad B", "Lee U"},
		actors:   []string{"Tom H", "Tim A", "Ellen D", "Mike M"}}
)

func newLib() *lib {
	l := &lib{kind: map[string]string{}, title: map[string]string{}, seed: 7}
	old := now.Add(-400 * day)
	for _, g := range []struct {
		sp spec
		n  int
	}{{animeSpec, 40}, {actionSpec, 30}, {romanceSpec, 25}, {scifiSpec, 20}, {docSpec, 20}, {familySpec, 15}} {
		for k := 0; k < g.n; k++ {
			id := fmt.Sprintf("%s-%02d", g.sp.group, k)
			l.add(id, strings.ToUpper(id[:1])+id[1:], g.sp, 1980+l.rnd(45), 5.5+float64(l.rnd(35))/10, old.Add(time.Duration(l.rnd(300))*day))
		}
	}
	// A film series: same director, same collection.
	saga := scifiSpec
	saga.people = []string{"Saga Director"}
	for k := 1; k <= 3; k++ {
		id := fmt.Sprintf("saga-%d", k)
		l.add(id, fmt.Sprintf("Saga Part %d", k), saga, 2000+k*3, 7.5, old)
		l.cat.Collections = append(l.cat.Collections, domain.RecCollection{ItemID: id, CollectionID: "saga", Title: "Saga Collection"})
	}
	// Just added.
	l.add("fresh-1", "Fresh One", romanceSpec, 2026, 6.8, now.Add(-2*day))
	return l
}

func (l *lib) index() *index { return buildIndex(&l.cat, now, 1) }

// Watch-history helpers.

func played(user, id string, at time.Time, count int) domain.WatchRow {
	return domain.WatchRow{UserID: user, ItemID: id, TopID: id, Kind: domain.ItemMovie, RuntimeMs: 6_000_000,
		Played: true, PlayCount: count, LastPlayedAt: &at, UpdatedAt: at}
}

func stopped(user, id string, at time.Time, positionMs int64) domain.WatchRow {
	return domain.WatchRow{UserID: user, ItemID: id, TopID: id, Kind: domain.ItemMovie, RuntimeMs: 6_000_000,
		PositionMs: positionMs, LastPlayedAt: &at, UpdatedAt: at}
}

// episodes: n episodes of a show finished, gap apart, the last at last.
func episodes(user, show string, n int, last time.Time, gap time.Duration) []domain.WatchRow {
	var out []domain.WatchRow
	for k := 0; k < n; k++ {
		at := last.Add(-time.Duration(n-1-k) * gap)
		out = append(out, domain.WatchRow{UserID: user, ItemID: fmt.Sprintf("%s/e%d", show, k+1), TopID: show,
			Kind: domain.ItemEpisode, RuntimeMs: 1_400_000, Played: true, PlayCount: 1, LastPlayedAt: &at, UpdatedAt: at})
	}
	return out
}

type world struct {
	ix   *index
	soc  *social
	rows []domain.WatchRow
}

func newWorld(l *lib, rows ...[]domain.WatchRow) *world {
	w := &world{ix: l.index()}
	for _, r := range rows {
		w.rows = append(w.rows, r...)
	}
	w.soc = buildSocial(w.ix, w.rows, now)
	return w
}

func (w *world) ranker(user string, dismissed ...string) *ranker {
	var mine []domain.WatchRow
	for _, r := range w.rows {
		if r.UserID == user {
			mine = append(mine, r)
		}
	}
	dis := map[int32]bool{}
	for _, id := range dismissed {
		dis[w.ix.pos[id]] = true
	}
	return &ranker{ix: w.ix, soc: w.soc, prof: buildProfile(w.ix, engagements(w.ix, mine, now), dis), user: user, now: now}
}

func rowOf(rows []Row, kind string) *Row {
	for k := range rows {
		if rows[k].Kind == kind {
			return &rows[k]
		}
	}
	return nil
}

func ids(ps []Pick) []string {
	out := make([]string, len(ps))
	for k, p := range ps {
		out[k] = p.ItemID
	}
	return out
}

func share(l *lib, ps []Pick, k int, group string) float64 {
	k = min(k, len(ps))
	n := 0
	for _, p := range ps[:k] {
		if l.kind[p.ItemID] == group {
			n++
		}
	}
	return float64(n) / float64(k)
}

func describe(l *lib, ps []Pick) string {
	var b strings.Builder
	for _, p := range ps {
		fmt.Fprintf(&b, "\n  %-10s %-8s %.3f %+v", p.ItemID, l.kind[p.ItemID], p.Score, p.Reason)
	}
	return b.String()
}

func TestAnimeFanGetsAnime(t *testing.T) {
	l := newLib()
	var hist [][]domain.WatchRow
	for k, show := range []string{"anime-00", "anime-03", "anime-07", "anime-11", "anime-15", "anime-21"} {
		// Binged: a whole season over a couple of evenings.
		hist = append(hist, episodes("fan", show, 12, now.Add(-time.Duration(k*5)*day), 2*time.Hour))
	}
	w := newWorld(l, hist...)
	rows := w.ranker("fan").home()
	fy := rowOf(rows, RowForYou)
	if fy == nil || len(fy.Picks) < 10 {
		t.Fatalf("no recommendations: %+v", rows)
	}
	if s := share(l, fy.Picks, 10, "anime"); s < 0.8 {
		t.Errorf("anime share of the top 10 = %.0f%%, want at least 80%%:%s", s*100, describe(l, fy.Picks[:10]))
	}
	if s := share(l, fy.Picks, 20, "anime"); s < 0.6 {
		t.Errorf("anime share of the top 20 = %.0f%%, want at least 60%%", s*100)
	}
	// Family animation shares a genre with anime, but not the rest.
	for _, p := range fy.Picks[:10] {
		if l.kind[p.ItemID] == "romance" || l.kind[p.ItemID] == "doc" {
			t.Errorf("%s in an anime fan's top 10", p.ItemID)
		}
	}
	for _, p := range fy.Picks {
		if slices.Contains([]string{"anime-00", "anime-03", "anime-07", "anime-11", "anime-15", "anime-21"}, p.ItemID) {
			t.Errorf("recommended %s, already watched", p.ItemID)
		}
		if p.Reason.Kind == "" {
			t.Errorf("%s has no reason", p.ItemID)
		}
	}
	b := rowOf(rows, RowBecause)
	if b == nil || b.SeedID != "anime-00" {
		t.Fatalf("want a 'because you watched' row for the latest show, anime-00; rows: %+v", rows)
	}
	if s := share(l, b.Picks, len(b.Picks), "anime"); s < 0.75 {
		t.Errorf("because-you-watched row is %.0f%% anime:%s", s*100, describe(l, b.Picks))
	}
	if g := rowOf(rows, RowGenre); g == nil || g.Genre != "Animation" {
		t.Errorf("genre row = %+v, want Animation", g)
	}
	seen := map[string]bool{}
	for _, r := range rows {
		for _, p := range r.Picks {
			if seen[p.ItemID] {
				t.Errorf("%s shown in two rows", p.ItemID)
			}
			seen[p.ItemID] = true
		}
	}
}

func TestColdStartGetsPopularAndNew(t *testing.T) {
	l := newLib()
	var hist [][]domain.WatchRow
	for u := 0; u < 5; u++ {
		user := fmt.Sprintf("u%d", u)
		hist = append(hist, []domain.WatchRow{
			played(user, "action-03", now.Add(-time.Duration(u+1)*day), 1),
			played(user, "scifi-04", now.Add(-time.Duration(u+3)*day), 1),
			played(user, fmt.Sprintf("doc-%02d", u), now.Add(-10*day), 1),
		})
	}
	w := newWorld(l, hist...)
	rows := w.ranker("newbie").home()
	if len(rows) != 1 || rows[0].Kind != RowForYou {
		t.Fatalf("a new person gets one row, recommended for them: %+v", rows)
	}
	top := ids(rows[0].Picks[:6])
	for _, want := range []string{"action-03", "scifi-04", "fresh-1"} {
		if !slices.Contains(top, want) {
			t.Errorf("%s not in a new person's top 6:%s", want, describe(l, rows[0].Picks[:10]))
		}
	}
	for _, p := range rows[0].Picks {
		switch p.ItemID {
		case "action-03", "scifi-04":
			if p.Reason.Kind != ReasonPopular {
				t.Errorf("%s reason = %+v, want popular", p.ItemID, p.Reason)
			}
		case "fresh-1":
			if p.Reason.Kind != ReasonNew {
				t.Errorf("fresh-1 reason = %+v, want new", p.Reason)
			}
		}
	}
	// Nobody watched anything: the best rated and newest still make a row.
	empty := newWorld(l).ranker("newbie").home()
	if len(empty) != 1 || len(empty[0].Picks) != forYouSize {
		t.Fatalf("empty server: %+v", empty)
	}
	if !slices.Contains(ids(empty[0].Picks[:3]), "fresh-1") {
		t.Errorf("newly added title not near the top on an empty server:%s", describe(l, empty[0].Picks[:5]))
	}
}

func TestNotInterestedAndWatchedAreLeftOut(t *testing.T) {
	l := newLib()
	hist := []domain.WatchRow{
		played("a", "action-00", now.Add(-day), 1),
		played("a", "action-01", now.Add(-2*day), 1),
		played("a", "action-02", now.Add(-3*day), 1),
		stopped("a", "action-05", now.Add(-time.Hour), 3_000_000), // in progress: Continue watching has it
	}
	w := newWorld(l, hist)
	before := w.ranker("a").home()
	fy := rowOf(before, RowForYou)
	first := fy.Picks[0].ItemID
	for _, r := range before {
		for _, p := range r.Picks {
			if slices.Contains([]string{"action-00", "action-01", "action-02", "action-05"}, p.ItemID) {
				t.Errorf("watched %s recommended in %s", p.ItemID, r.Kind)
			}
		}
	}
	after := w.ranker("a", first).home()
	for _, r := range after {
		if slices.Contains(ids(r.Picks), first) {
			t.Errorf("%s recommended after 'not interested' in %s", first, r.Kind)
		}
	}
	// More like this keeps watched titles (lower) but never dismissed ones.
	sim := w.ranker("a", first).similar(w.ix.pos["action-00"])
	if slices.Contains(ids(sim), first) {
		t.Errorf("dismissed %s in More like this", first)
	}
}

func TestDislikesSteerAway(t *testing.T) {
	l := newLib()
	base := []domain.WatchRow{
		played("a", "action-00", now.Add(-5*day), 1),
		played("a", "romance-00", now.Add(-6*day), 1),
		played("a", "scifi-00", now.Add(-7*day), 1),
	}
	romanceRank := func(rows []domain.WatchRow, dismissed ...string) float64 {
		w := newWorld(l, rows)
		fy := rowOf(w.ranker("a", dismissed...).home(), RowForYou)
		return share(l, fy.Picks, 15, "romance")
	}
	plain := romanceRank(base)
	// Gave up on three romances in their first minutes, a while ago.
	abandoned := append(slices.Clone(base),
		stopped("a", "romance-01", now.Add(-10*day), 240_000),
		stopped("a", "romance-02", now.Add(-12*day), 300_000),
		stopped("a", "romance-03", now.Add(-14*day), 120_000))
	if got := romanceRank(abandoned); got >= plain {
		t.Errorf("romance share %.2f after abandoning romances, %.2f before: abandoning should count against", got, plain)
	}
	if got := romanceRank(base, "romance-04", "romance-05", "romance-06"); got >= plain {
		t.Errorf("romance share %.2f after 'not interested' in romances, %.2f before", got, plain)
	}
}

func TestBecauseYouWatchedFollowsTheSeries(t *testing.T) {
	l := newLib()
	w := newWorld(l, []domain.WatchRow{
		played("a", "saga-1", now.Add(-day), 1),
		played("a", "action-00", now.Add(-20*day), 1),
	})
	rows := w.ranker("a").home()
	var because *Row
	for k := range rows {
		if rows[k].Kind == RowBecause && rows[k].SeedID == "saga-1" {
			because = &rows[k]
		}
	}
	fy := rowOf(rows, RowForYou)
	// The sequels are the closest titles there are: the top picks, or the
	// first of the row seeded by part one.
	for _, part := range []string{"saga-2", "saga-3"} {
		inTop := slices.Contains(ids(fy.Picks[:5]), part)
		inRow := because != nil && slices.Contains(ids(because.Picks[:min(3, len(because.Picks))]), part)
		if !inTop && !inRow {
			t.Errorf("%s neither in the top 5 nor first in 'because you watched Saga Part 1':%s", part, describe(l, fy.Picks[:5]))
		}
	}
	for _, p := range fy.Picks {
		if strings.HasPrefix(p.ItemID, "saga-") && p.Reason.Kind != ReasonWatched && p.Reason.Kind != ReasonCollection {
			t.Errorf("%s reason = %+v, want because of Saga Part 1 or its collection", p.ItemID, p.Reason)
		}
	}
}

func TestMoreLikeThis(t *testing.T) {
	l := newLib()
	w := newWorld(l)
	r := w.ranker("a")
	sim := r.similar(w.ix.pos["saga-1"])
	if len(sim) < 5 || !slices.Contains(ids(sim[:2]), "saga-2") || !slices.Contains(ids(sim[:2]), "saga-3") {
		t.Fatalf("More like Saga Part 1 should start with its sequels:%s", describe(l, sim))
	}
	if sim[0].Reason.Kind != ReasonCollection || sim[0].Reason.Name != "Saga Collection" {
		t.Errorf("reason = %+v, want the collection", sim[0].Reason)
	}
	an := r.similar(w.ix.pos["anime-05"])
	if s := share(l, an, 10, "anime"); s < 0.9 {
		t.Errorf("More like an anime show is %.0f%% anime:%s", s*100, describe(l, an))
	}
	if slices.Contains(ids(an), "anime-05") {
		t.Error("a title is not like itself")
	}
}

func TestPeopleWithTheSameTasteShare(t *testing.T) {
	l := newLib()
	common := func(u string) []domain.WatchRow {
		return []domain.WatchRow{
			played(u, "action-00", now.Add(-3*day), 1),
			played(u, "action-01", now.Add(-4*day), 1),
			played(u, "action-02", now.Add(-5*day), 1),
			played(u, "action-03", now.Add(-6*day), 1),
		}
	}
	// Three friends of action films also loved one documentary; another
	// person with other tastes watched other things.
	friend1 := append(common("f1"), played("f1", "doc-07", now.Add(-day), 2))
	friend2 := append(common("f2"), played("f2", "doc-07", now.Add(-2*day), 1))
	friend3 := append(common("f3"), played("f3", "doc-07", now.Add(-2*day), 1))
	other := []domain.WatchRow{played("o", "romance-00", now.Add(-day), 1), played("o", "doc-03", now.Add(-day), 1)}
	w := newWorld(l, common("me"), friend1, friend2, friend3, other)
	fy := rowOf(w.ranker("me").home(), RowForYou)
	k := slices.Index(ids(fy.Picks), "doc-07")
	if k < 0 || k >= 10 {
		t.Fatalf("doc-07, loved by people with the same taste, at %d:%s", k, describe(l, fy.Picks[:10]))
	}
	if r := fy.Picks[k].Reason.Kind; r != ReasonViewers {
		t.Errorf("doc-07 reason = %s, want viewers", r)
	}
	if j := slices.Index(ids(fy.Picks), "doc-03"); j >= 0 && j < k {
		t.Errorf("doc-03 (another taste) ranks above doc-07")
	}
	// Titles liked by the same people are related.
	co := w.soc.coWatched("me", w.ix.pos["action-01"], w.ix.n())
	if co[w.ix.pos["doc-07"]] <= 0 || co[w.ix.pos["doc-03"]] != 0 {
		t.Errorf("co-watching of action-01: doc-07 %.2f, doc-03 %.2f", co[w.ix.pos["doc-07"]], co[w.ix.pos["doc-03"]])
	}
}

func TestVisibility(t *testing.T) {
	l := newLib()
	w := newWorld(l, episodes("kid", "anime-00", 12, now, time.Hour))
	r := w.ranker("kid")
	r.visible = func(i int32) bool { return w.ix.items[i].libKind != domain.LibraryAnime }
	for _, row := range r.home() {
		for _, p := range row.Picks {
			if l.kind[p.ItemID] == "anime" {
				t.Errorf("%s from a library the person cannot see, in %s", p.ItemID, row.Kind)
			}
		}
	}
	for _, p := range r.similar(w.ix.pos["anime-00"]) {
		if l.kind[p.ItemID] == "anime" {
			t.Errorf("%s from a library the person cannot see, in More like this", p.ItemID)
		}
	}
}

func TestEngagement(t *testing.T) {
	ago := func(d int) time.Time { return now.Add(-time.Duration(d) * day) }
	eng := func(r domain.WatchRow) float64 { return movieEngagement(r, *r.LastPlayedAt, now).w }
	once := eng(played("u", "m", ago(1), 1))
	twice := eng(played("u", "m", ago(1), 3))
	if twice <= once || once <= 0 {
		t.Errorf("watched once %.2f, three times %.2f: re-watching should count more", once, twice)
	}
	if old := eng(played("u", "m", ago(400), 1)); old >= once || old <= 0 {
		t.Errorf("watched a year ago %.2f vs yesterday %.2f: taste fades, but stays", old, once)
	}
	if e := eng(stopped("u", "m", ago(10), 300_000)); e >= 0 {
		t.Errorf("stopped after five minutes ten days ago: %.2f, want negative", e)
	}
	if e := eng(stopped("u", "m", now.Add(-time.Hour), 300_000)); e <= 0 {
		t.Errorf("started an hour ago: %.2f, want a little positive", e)
	}
	fav := played("u", "m", ago(1), 1)
	fav.Favorite = true
	if e := eng(fav); e <= once {
		t.Errorf("favourite %.2f not above watched %.2f", e, once)
	}

	show := func(rows []domain.WatchRow, eps int) float64 {
		a := &showAcc{}
		for _, r := range rows {
			a.played++
			a.started++
			a.times = append(a.times, *r.LastPlayedAt)
			if r.LastPlayedAt.After(a.last) {
				a.last = *r.LastPlayedAt
			}
		}
		return showEngagement(a, eps, now).w
	}
	binged := show(episodes("u", "s", 10, ago(1), time.Hour), 20)
	slow := show(episodes("u", "s", 10, ago(1), 7*day), 20)
	if binged <= slow {
		t.Errorf("binged %.2f, watched weekly %.2f: a binge should count more", binged, slow)
	}
	if done := show(episodes("u", "s", 20, ago(1), 2*day), 20); done <= slow {
		t.Errorf("saw it through %.2f, half %.2f", done, slow)
	}
	if left := show(episodes("u", "s", 1, ago(60), 0), 20); left >= 0 {
		t.Errorf("one episode of twenty, two months ago: %.2f, want negative", left)
	}
	if binge([]time.Time{ago(3), ago(2), ago(2).Add(time.Hour), ago(2).Add(2 * time.Hour), ago(1).Add(3 * time.Hour)}) != 3 {
		t.Error("binge window")
	}
}

func TestIndexIgnoresUniqueFeatures(t *testing.T) {
	cat := &domain.RecCatalog{Items: []domain.RecItem{{ID: "a", Kind: domain.ItemMovie}, {ID: "b", Kind: domain.ItemMovie}},
		Tags: []domain.RecTag{{ItemID: "a", Kind: "keyword", Name: "only-a"}, {ItemID: "a", Kind: "genre", Name: "Drama"},
			{ItemID: "b", Kind: "genre", Name: "drama "}}}
	ix := buildIndex(cat, now, 1)
	for _, f := range ix.feats {
		if f.name == "only-a" {
			t.Error("a keyword only one title has is kept")
		}
	}
	na, nb := math.Sqrt(dot(ix.vecs[0], ix.vecs[0])), math.Sqrt(dot(ix.vecs[1], ix.vecs[1]))
	if s := dot(ix.vecs[0], ix.vecs[1]) / (na * nb); s < 0.99 {
		t.Errorf("titles sharing every kept feature: cosine %.3f, want 1 (genre names compared case-insensitively)", s)
	}
	// Two features of fullFeatures: we know little, so the vector is short.
	if want := math.Sqrt(2.0 / fullFeatures); math.Abs(na-want) > 0.01 {
		t.Errorf("length of a sparse title's vector %.3f, want %.3f", na, want)
	}
}

// A reason is only given when it is true: a title we know nothing about is
// there for variety, not "because you watched" or "popular".
func TestReasonsAreTrue(t *testing.T) {
	l := newLib()
	old := now.Add(-300 * day)
	l.cat.Items = append(l.cat.Items,
		domain.RecItem{ID: "bare", Kind: domain.ItemMovie, Title: "Bare", AddedAt: old},
		domain.RecItem{ID: "bare-rated", Kind: domain.ItemMovie, Title: "Bare but rated", Rating: 8.1, AddedAt: old})
	w := newWorld(l, []domain.WatchRow{
		played("a", "anime-00", now.Add(-2*day), 1), played("a", "anime-01", now.Add(-3*day), 1),
		played("b", "action-00", now.Add(-2*day), 1)})
	r := w.ranker("a")
	all := r.forYou()
	want := map[string]string{"bare": ReasonExplore, "bare-rated": ReasonRated}
	for _, s := range all {
		id := r.ix.items[s.item].id
		if k, ok := want[id]; ok {
			if got := r.reason(s, r.confidence(), r.wcf); got.Kind != k {
				t.Errorf("%s: reason %+v, want %s", id, got, k)
			}
			delete(want, id)
		}
	}
	if len(want) > 0 {
		t.Errorf("not scored: %v", want)
	}
}

// One other account's watching must not show through: with fewer than
// minCrowd others behind it, a title gets no social lift and no "viewers"
// reason.
func TestOneOtherViewerStaysPrivate(t *testing.T) {
	l := newLib()
	common := func(u string) []domain.WatchRow {
		return []domain.WatchRow{
			played(u, "action-00", now.Add(-3*day), 1),
			played(u, "action-01", now.Add(-4*day), 1),
		}
	}
	friend := append(common("f1"), played("f1", "doc-07", now.Add(-day), 2))
	w := newWorld(l, common("me"), friend)
	if fy := rowOf(w.ranker("me").home(), RowForYou); fy != nil {
		for _, p := range fy.Picks {
			if p.Reason.Kind == ReasonViewers {
				t.Errorf("%s explained by one other viewer", p.ItemID)
			}
		}
	}
	if co := w.soc.coWatched("me", w.ix.pos["action-01"], w.ix.n()); co[w.ix.pos["doc-07"]] != 0 {
		t.Errorf("co-watching from one other viewer: %.2f", co[w.ix.pos["doc-07"]])
	}
}
