package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muncher/internal/activity"
	"muncher/internal/db"
	"muncher/internal/db/pgtest"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/jobs"
)

var bg = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// syncBuffer collects log output from several goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// env is a store with a small catalogue, three accounts and an import
// service running its jobs.
type env struct {
	t       *testing.T
	store   db.Store
	dbPath  string // SQLite only
	svc     *Service
	logs    *syncBuffer
	forgot  []string
	ids     map[string]string // title → item id
	owner   *domain.User
	ann     *domain.User
	bob     *domain.User
	forgotM sync.Mutex
}

func openStore(t *testing.T, postgres bool) (db.Store, string) {
	t.Helper()
	if postgres {
		s := pgtest.OpenTemp(t)
		must(t, s.Migrate(bg))
		return s, ""
	}
	path := filepath.Join(t.TempDir(), "muncher.db")
	s, err := sqlite.Open(bg, path)
	must(t, err)
	t.Cleanup(func() { s.Close() })
	must(t, s.Migrate(bg))
	return s, path
}

func newEnv(t *testing.T, postgres bool) *env {
	t.Helper()
	s, path := openStore(t, postgres)
	e := &env{t: t, store: s, dbPath: path, logs: &syncBuffer{}, ids: map[string]string{}}
	log := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	runner := jobs.NewRunner(s, nil, log)
	e.svc = &Service{Store: s, Runner: runner, Activity: activity.New(s, nil, log), Log: log,
		Forget: func(id string) { e.forgotM.Lock(); e.forgot = append(e.forgot, id); e.forgotM.Unlock() }}
	e.svc.Register(runner)
	ctx, cancel := context.WithCancel(bg)
	must(t, runner.Start(ctx))
	t.Cleanup(func() { cancel(); runner.Stop(5 * time.Second) })

	mk := func(name string, role domain.Role, all bool) *domain.User {
		u := &domain.User{ID: db.NewID(), Username: name, DisplayName: name, PasswordHash: "x", Role: role,
			CreatedAt: db.Now(), AllLibraries: all}
		must(t, s.Users().Create(bg, u))
		return u
	}
	e.owner = mk("owner", domain.RoleOwner, true)
	e.ann = mk("ann", domain.RoleUser, false)
	e.bob = mk("Bob", domain.RoleUser, true)
	lib := func(kind domain.LibraryKind, path string) *domain.Library {
		now := db.Now()
		l := &domain.Library{ID: db.NewID(), Name: string(kind) + path, Kind: kind, CreatedAt: now, UpdatedAt: now, Paths: []string{path}}
		must(t, s.Libraries().Insert(bg, l))
		return l
	}
	movies := lib(domain.LibraryMovies, "/media/movies")
	shows := lib(domain.LibraryShows, "/media/tv")
	music := lib(domain.LibraryMusic, "/media/music")
	secret := lib(domain.LibraryMovies, "/media/secret")
	must(t, s.Users().SetLibraries(bg, e.ann.ID, []string{movies.ID, shows.ID, music.ID}))

	item := func(l *domain.Library, kind domain.ItemKind, name, title string, year int, parent, show string, ids map[string]string, path string) *domain.Item {
		now := db.Now()
		it := &domain.Item{ID: db.NewID(), LibraryID: l.ID, Kind: kind, ParentID: parent, ShowID: show, GroupKey: name,
			Title: title, SortTitle: title, AddedAt: now, UpdatedAt: now, Available: true}
		if year > 0 {
			it.Year = &year
		}
		if name == "alien" {
			rt := int64(alienRuntime)
			it.RuntimeMs = &rt
		}
		must(t, s.Items().Insert(bg, it))
		if len(ids) > 0 {
			must(t, s.Metadata().SetExternalIDs(bg, it.ID, ids))
		}
		if path != "" {
			v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: path, CreatedAt: now}
			must(t, s.Media().InsertVersion(bg, v))
			must(t, s.Media().InsertFile(bg, &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: l.ID, PartIndex: 1,
				Path: path, Size: 1, Mtime: now, ContentHash: name, CreatedAt: now, UpdatedAt: now}))
		}
		e.ids[name] = it.ID
		return it
	}
	item(movies, domain.ItemMovie, "heat", "Heat", 1995, "", "", map[string]string{"tmdb": "949", "imdb": "tt0113277"}, "/media/movies/Heat (1995)/Heat.mkv")
	item(movies, domain.ItemMovie, "alien", "Alien", 1979, "", "", nil, "/media/movies/Alien/Alien.mkv")
	item(movies, domain.ItemMovie, "arrival", "Arrival", 2016, "", "", nil, "/media/movies/Arrival (2016).mkv")
	item(movies, domain.ItemMovie, "twins1", "Twins", 1988, "", "", nil, "/media/movies/Twins/a.mkv")
	item(movies, domain.ItemMovie, "twins2", "Twins", 1988, "", "", nil, "/media/movies/Twins/b.mkv")
	item(secret, domain.ItemMovie, "hidden", "Hidden Film", 2001, "", "", map[string]string{"tmdb": "777"}, "/media/secret/h.mkv")
	show := item(shows, domain.ItemShow, "show", "The Show", 2010, "", "", map[string]string{"tvdb": "100"}, "")
	season := item(shows, domain.ItemSeason, "s1", "Season 1", 0, show.ID, show.ID, nil, "")
	for _, ep := range []struct {
		name string
		n    int
	}{{"s1e1", 1}, {"s1e2", 2}} {
		now := db.Now()
		n, one := ep.n, 1
		it := &domain.Item{ID: db.NewID(), LibraryID: shows.ID, Kind: domain.ItemEpisode, ParentID: season.ID, ShowID: show.ID,
			GroupKey: ep.name, Title: "Episode " + ep.name, SortTitle: ep.name, IndexNumber: &n, ParentIndexNumber: &one,
			AddedAt: now, UpdatedAt: now, Available: true}
		must(t, s.Items().Insert(bg, it))
		e.ids[ep.name] = it.ID
	}
	item(music, domain.ItemTrack, "songA", "Song A", 0, "", "", map[string]string{"musicbrainz": "1f8b8e0c-aaaa-4bbb-8ccc-000000000001"}, "/media/music/a.flac")
	item(music, domain.ItemTrack, "songB", "Song B", 0, "", "", nil, "/media/music/b.flac")
	return e
}

// wait waits for a run to leave state.
func (e *env) wait(id, state string) *domain.ImportRun {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, err := e.store.Imports().GetRun(bg, id)
		must(e.t, err)
		if r.State != state {
			return r
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("run %s still %s", id, state)
	return nil
}

func (e *env) preview(req Request) (*domain.ImportRun, *Report) {
	e.t.Helper()
	run, err := e.svc.Preview(bg, e.owner.ID, req)
	must(e.t, err)
	run = e.wait(run.ID, domain.ImportPreviewing)
	if run.State != domain.ImportPreviewed {
		e.t.Fatalf("preview: %s %s", run.State, run.Error)
	}
	var rep Report
	must(e.t, json.Unmarshal([]byte(run.Report), &rep))
	return run, &rep
}

func (e *env) apply(id, key string, users map[string]string) (*domain.ImportRun, *Report) {
	e.t.Helper()
	run, err := e.svc.Apply(bg, e.owner.ID, id, key, users)
	must(e.t, err)
	run = e.wait(run.ID, domain.ImportApplying)
	if run.State != domain.ImportApplied {
		e.t.Fatalf("apply: %s %s", run.State, run.Error)
	}
	var rep Report
	must(e.t, json.Unmarshal([]byte(run.Report), &rep))
	return run, &rep
}

func (e *env) data(user *domain.User, name string) domain.UserItemData {
	e.t.Helper()
	d, err := e.store.UserData().Get(bg, user.ID, e.ids[name])
	if errors.Is(err, db.ErrNotFound) {
		return domain.UserItemData{}
	}
	must(e.t, err)
	return *d
}

func (e *env) rating(user *domain.User, name string) int {
	e.t.Helper()
	r, err := e.store.Recommend().Rating(bg, user.ID, e.ids[name])
	must(e.t, err)
	return r
}

// playlists lists a person's playlists by name with their songs' item ids.
func (e *env) playlists(user *domain.User) map[string][]string {
	e.t.Helper()
	list, err := e.store.Playlists().ListByUser(bg, user.ID)
	must(e.t, err)
	out := map[string][]string{}
	for _, p := range list {
		entries, err := e.store.Playlists().Entries(bg, p.ID)
		must(e.t, err)
		out[p.Name] = []string{}
		for _, en := range entries {
			out[p.Name] = append(out[p.Name], en.ItemID)
		}
	}
	return out
}

func (r *Report) user(name string) *UserReport {
	for _, u := range r.Users {
		if u.Name == name {
			return u
		}
	}
	return nil
}

// mediaFixture fills a fake Jellyfin or Emby server with the household's data.
func mediaFixture(f *fakeServer) {
	f.users = []map[string]any{
		{"Id": "u-ann", "Name": "Ann", "Policy": map[string]any{"IsDisabled": false}},
		{"Id": "u-bob", "Name": "bob", "Policy": map[string]any{"IsDisabled": false}},
		{"Id": "u-carol", "Name": "Carol", "Policy": map[string]any{"IsDisabled": true}},
		{"Id": "../etc", "Name": "Bad id"},
	}
	played := func(date string) *mbUserData { return &mbUserData{Played: true, PlayCount: 1, LastPlayedDate: date} }
	heat := mbItem{ID: "m-heat", Name: "Heat", Type: "Movie", ProductionYear: 1995, Path: "/data/movies/Heat/Heat.mkv",
		ProviderIDs: map[string]string{"Tmdb": "949"},
		UserData:    &mbUserData{Played: true, PlayCount: 2, LastPlayedDate: "2024-01-02T20:00:00.0000000Z", IsFavorite: true, Likes: bptr(true)}}
	alien := mbItem{ID: "m-alien", Name: "Alien", Type: "Movie", ProductionYear: 1979, Path: `/data/movies/Alien/Alien.mkv`,
		UserData: &mbUserData{PlaybackPositionTicks: 600_000_000, LastPlayedDate: "2024-03-01T10:00:00.0000000Z"}}
	arrival := mbItem{ID: "m-arrival", Name: "Arrival", Type: "Movie", ProductionYear: 2016, Path: "/elsewhere/arrival.mkv",
		UserData: &mbUserData{Played: true, PlayCount: 1, Likes: bptr(false)}}
	twins := mbItem{ID: "m-twins", Name: "Twins", Type: "Movie", ProductionYear: 1988, UserData: played("2020-01-01T00:00:00Z")}
	nope := mbItem{ID: "m-nope", Name: "Nope\x1b[31m", Type: "Movie", ProductionYear: 2022, UserData: played("")}
	hidden := mbItem{ID: "m-hidden", Name: "Hidden Film", Type: "Movie", ProductionYear: 2001,
		ProviderIDs: map[string]string{"Tmdb": "777"}, UserData: played("2021-01-01T00:00:00Z")}
	ep := mbItem{ID: "e-2", Name: "Second", Type: "Episode", SeriesID: "s-show", SeriesName: "The Show",
		ParentIndexNumber: iptr(1), IndexNumber: iptr(2), UserData: played("2024-02-02T00:00:00Z")}
	song := mbItem{ID: "a-song", Name: "Song A", Type: "Audio",
		ProviderIDs: map[string]string{"MusicBrainzRecording": "1F8B8E0C-AAAA-4BBB-8CCC-000000000001"},
		UserData:    &mbUserData{IsFavorite: true, PlayCount: 7}}
	f.items["u-ann"] = []mbItem{heat, alien, arrival, twins, nope, hidden, ep, song}
	bobHeat := heat
	bobHeat.UserData = &mbUserData{PlaybackPositionTicks: 18_000_000_000, LastPlayedDate: "2023-01-01T00:00:00Z"}
	f.items["u-bob"] = []mbItem{bobHeat}
	f.series["s-show"] = mbItem{ID: "s-show", Name: "The Show", Type: "Series", ProductionYear: 2010, ProviderIDs: map[string]string{"Tvdb": "100"}}
	f.lists["u-ann"] = []mbItem{{ID: "p-road", Name: "Road trip", Type: "Playlist"}, {ID: "p-films", Name: "Films", Type: "Playlist"}}
	songB := mbItem{ID: "a-b", Name: "Song B", Type: "Audio", Path: "/data/music/b.flac"}
	unknown := mbItem{ID: "a-x", Name: "Unknown song", Type: "Audio"}
	f.listed["p-road"] = []mbItem{song, songB, heat, unknown, song}
	f.listed["p-films"] = []mbItem{heat, alien}
}

const testKey = "5f0c7e1d9a3b4c2e8f6a1b0d7c9e3f21"

// alienRuntime is how long Alien runs in the catalogue (117 minutes).
const alienRuntime = 117 * 60 * 1000

var rewrites = []Rewrite{{From: "/data/movies", To: "/media/movies"}, {From: "/data/music/", To: "/media/music"}}

func TestJellyfinAndEmby(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		for _, kind := range []string{domain.ImportJellyfin, domain.ImportEmby} {
			name := kind + "/sqlite"
			if postgres {
				name = kind + "/postgres"
			}
			t.Run(name, func(t *testing.T) { runMediaBrowser(t, kind, postgres) })
		}
	}
}

func runMediaBrowser(t *testing.T, kind string, postgres bool) {
	e := newEnv(t, postgres)
	f := newFake(t, kind, testKey)
	mediaFixture(f)

	// Muncher already knows some things about Ann and Bob.
	later := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	must(t, e.store.UserData().Upsert(bg, &domain.UserItemData{UserID: e.ann.ID, ItemID: e.ids["arrival"], PlayCount: 3,
		PositionMs: 1000, LastPlayedAt: &later, UpdatedAt: later}))
	must(t, e.store.Recommend().SetRating(bg, e.ann.ID, e.ids["arrival"], domain.RatingUp, later))
	must(t, e.store.UserData().Upsert(bg, &domain.UserItemData{UserID: e.bob.ID, ItemID: e.ids["heat"], PositionMs: 60_000,
		LastPlayedAt: &later, UpdatedAt: later}))

	run, rep := e.preview(Request{Source: kind, Address: f.srv.URL, APIKey: testKey, Rewrites: rewrites})
	if run.SourceKey != kind+":"+f.id || run.Label == "" || !strings.HasPrefix(f.srv.URL, "http://"+run.Label) {
		t.Fatalf("run: %+v", run)
	}
	if len(rep.Users) != 3 {
		t.Fatalf("users (the one with a bad id is left out): %+v", rep.Users)
	}
	ann, bob, carol := rep.user("Ann"), rep.user("bob"), rep.user("Carol")
	if ann.Suggested != e.ann.ID || bob.Suggested != e.bob.ID || carol.Suggested != "" || !carol.Disabled {
		t.Fatalf("suggestions: %+v %+v %+v", ann, bob, carol)
	}
	if ann.Found.Played != 6 || ann.Found.InProgress != 1 || ann.Found.Favorites != 2 || ann.Found.Ratings != 2 ||
		ann.Found.Playlists != 2 || ann.Found.Entries != 7 || ann.Found.Unmatched != 2 || ann.Found.Matched != 6 {
		t.Fatalf("ann found: %+v", ann.Found)
	}
	if rep.Types["movie"].Total != 6 || rep.Types["movie"].Matched != 4 || rep.Types["episode"].Matched != 1 ||
		rep.Types["track"].Total != 3 || rep.Types["track"].Matched != 2 {
		t.Fatalf("types: %+v %+v %+v", rep.Types["movie"], rep.Types["episode"], rep.Types["track"])
	}
	if rep.Rules[RuleID] < 2 || rep.Rules[RulePath] < 2 || rep.Rules[RuleTitle] < 2 {
		t.Fatalf("rules: %+v", rep.Rules)
	}
	reasons := map[string]string{}
	for _, u := range rep.Unmatched {
		reasons[u.Title] = u.Reason
	}
	if reasons["Twins"] != ReasonAmbiguous || reasons["Nope [31m"] != ReasonNoMatch || reasons["Unknown song"] != ReasonNoMatch {
		t.Fatalf("unmatched: %+v", rep.Unmatched)
	}
	// A preview writes nothing.
	if d := e.data(e.ann, "heat"); d.Played {
		t.Fatal("the preview wrote watch state")
	}

	// Without a key or a mapping, apply is refused.
	if _, err := e.svc.Apply(bg, e.owner.ID, run.ID, "", map[string]string{"u-ann": e.ann.ID}); err == nil {
		t.Fatal("applied without the key")
	}
	var in *InputError
	if _, err := e.svc.Apply(bg, e.owner.ID, run.ID, testKey, map[string]string{"u-zed": e.ann.ID}); !errors.As(err, &in) {
		t.Fatalf("unknown source person: %v", err)
	}
	if _, err := e.svc.Apply(bg, e.owner.ID, run.ID, testKey, map[string]string{"u-ann": db.NewID()}); !errors.As(err, &in) {
		t.Fatalf("unknown account: %v", err)
	}

	users := map[string]string{"u-ann": e.ann.ID, "u-bob": e.bob.ID, "u-carol": ""}
	_, rep = e.apply(run.ID, testKey, users)
	check := func(rep *Report, first bool) {
		t.Helper()
		// Heat: played, count 2, favourite, thumbs up.
		if d := e.data(e.ann, "heat"); !d.Played || d.PlayCount != 2 || !d.Favorite || d.LastPlayedAt == nil ||
			!d.LastPlayedAt.Equal(time.Date(2024, 1, 2, 20, 0, 0, 0, time.UTC)) {
			t.Fatalf("ann heat: %+v", d)
		}
		if e.rating(e.ann, "heat") != domain.RatingUp {
			t.Fatal("ann's thumbs on heat")
		}
		// Alien (by path after rewriting): the position, as she had none.
		if d := e.data(e.ann, "alien"); d.PositionMs != 60_000 || d.Played {
			t.Fatalf("ann alien: %+v", d)
		}
		// Arrival (by title and year): played; Muncher's later position,
		// larger count and own thumbs stay.
		if d := e.data(e.ann, "arrival"); !d.Played || d.PlayCount != 3 || d.PositionMs != 1000 || !d.LastPlayedAt.Equal(later) {
			t.Fatalf("ann arrival: %+v", d)
		}
		if e.rating(e.ann, "arrival") != domain.RatingUp {
			t.Fatal("a source rating replaced Muncher's")
		}
		// The episode, by show and number.
		if d := e.data(e.ann, "s1e2"); !d.Played {
			t.Fatalf("ann s1e2: %+v", d)
		}
		if d := e.data(e.ann, "s1e1"); d.Played {
			t.Fatal("the wrong episode")
		}
		// Neither twin, and not the film she may not see.
		for _, n := range []string{"twins1", "twins2", "hidden"} {
			if d := e.data(e.ann, n); d.Played {
				t.Fatalf("ann %s: %+v", n, d)
			}
		}
		// The song (by MusicBrainz id): favourite and plays.
		if d := e.data(e.ann, "songA"); !d.Favorite || d.PlayCount != 7 {
			t.Fatalf("ann song: %+v", d)
		}
		// Bob's older position does not replace Muncher's newer one.
		if d := e.data(e.bob, "heat"); d.PositionMs != 60_000 || !d.LastPlayedAt.Equal(later) {
			t.Fatalf("bob heat: %+v", d)
		}
		pls := e.playlists(e.ann)
		if len(pls) != 1 || len(pls["Road trip"]) != 2 || pls["Road trip"][0] != e.ids["songA"] || pls["Road trip"][1] != e.ids["songB"] {
			t.Fatalf("ann playlists: %+v", pls)
		}
		if len(e.playlists(e.bob)) != 0 || len(e.playlists(e.owner)) != 0 {
			t.Fatal("playlists for someone else")
		}
		a := rep.user("Ann")
		if a.UserID != e.ann.ID || a.Applied == nil || rep.user("Carol").Applied != nil {
			t.Fatalf("applied: %+v %+v", a, rep.user("Carol"))
		}
		if first {
			if a.Applied.Played != 3 || a.Applied.Favorites != 2 || a.Applied.Ratings != 1 || a.Applied.NotVisible != 1 ||
				a.Applied.Positions != 1 || a.Applied.PlaylistsCreated != 1 || a.Applied.EntriesAdded != 2 ||
				a.Applied.PlaylistsSkipped != 1 || a.Applied.EntriesSkipped != 4 {
				t.Fatalf("ann applied: %+v", a.Applied)
			}
		} else if a.Applied.Played != 0 || a.Applied.Favorites != 0 || a.Applied.Ratings != 0 || a.Applied.Positions != 0 ||
			a.Applied.PlaylistsCreated != 0 || a.Applied.EntriesAdded != 0 {
			t.Fatalf("second apply changed things: %+v", a.Applied)
		}
	}
	check(rep, true)

	// Applying again changes nothing and makes no second playlist.
	_, rep = e.apply(run.ID, testKey, users)
	check(rep, false)

	// A song added on the source goes into the playlist made before.
	f.listed["p-road"] = append(f.listed["p-road"], mbItem{ID: "a-c", Name: "Song B again", Type: "Audio", Path: "/data/music/b.flac"},
		mbItem{ID: "a-a2", Name: "Song A", Type: "Audio", Path: "/media/music/a.flac"})
	_, rep = e.apply(run.ID, testKey, users)
	if pls := e.playlists(e.ann); len(pls) != 1 || len(pls["Road trip"]) != 2 {
		t.Fatalf("after a rerun: %+v", pls)
	}

	e.forgotM.Lock()
	if len(e.forgot) == 0 {
		t.Error("recommendations were not refreshed")
	}
	e.forgotM.Unlock()

	// The key is nowhere: not in the database, the logs, the runs or the
	// URLs the server was asked for.
	for _, r := range f.requests() {
		if strings.Contains(r.URL.String(), testKey) {
			t.Fatalf("key in a URL: %s", r.URL)
		}
	}
	if strings.Contains(e.logs.String(), testKey) {
		t.Fatal("key in the logs")
	}
	runs, err := e.store.Imports().ListRuns(bg, 10)
	must(t, err)
	for _, r := range runs {
		raw, _ := json.Marshal(r)
		if strings.Contains(string(raw), testKey) {
			t.Fatal("key in a run")
		}
	}
	acts, err := e.store.Activity().List(bg, 100)
	must(t, err)
	kinds := map[string]bool{}
	for _, a := range acts {
		kinds[a.Kind] = true
		if strings.Contains(a.Message+a.Data, testKey) {
			t.Fatal("key in the activity log")
		}
	}
	if !kinds[KindPreview] || !kinds[KindApply] {
		t.Fatalf("activity: %v", kinds)
	}
	if !postgres {
		// Everything the database holds, in its files.
		e.svc.Runner.Stop(5 * time.Second)
		e.store.(*sqlite.Store).Close()
		for _, p := range []string{e.dbPath, e.dbPath + "-wal"} {
			if raw, err := os.ReadFile(p); err == nil && bytes.Contains(raw, []byte(testKey)) {
				t.Fatalf("key in %s", filepath.Base(p))
			}
		}
	}
}

// A wrong key is reported as such, and the run fails.
func TestKeyRefused(t *testing.T) {
	e := newEnv(t, false)
	f := newFake(t, domain.ImportJellyfin, testKey)
	mediaFixture(f)
	run, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportJellyfin, Address: f.srv.URL, APIKey: "0000000000000000"})
	must(t, err)
	run = e.wait(run.ID, domain.ImportPreviewing)
	if run.State != domain.ImportFailed || !strings.Contains(run.Error, "API key") {
		t.Fatalf("run: %+v", run)
	}
	acts, _ := e.store.Activity().List(bg, 10)
	if len(acts) == 0 || acts[0].Kind != KindPreview || acts[0].Severity != "warn" {
		t.Fatalf("activity: %+v", acts)
	}
}

// Requests go only to the address entered: a redirect to another host is
// refused, and that host never sees the key.
func TestRedirectToAnotherHost(t *testing.T) {
	e := newEnv(t, false)
	other := newFake(t, domain.ImportJellyfin, testKey)
	mediaFixture(other)
	f := newFake(t, domain.ImportJellyfin, testKey)
	f.srv.Config.Handler = redirectTo(other.srv.URL)
	run, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportJellyfin, Address: f.srv.URL, APIKey: testKey})
	must(t, err)
	run = e.wait(run.ID, domain.ImportPreviewing)
	if run.State != domain.ImportFailed || !strings.Contains(run.Error, "another host") {
		t.Fatalf("run: %+v", run)
	}
	if n := len(other.requests()); n != 0 {
		t.Fatalf("the other host was asked %d times", n)
	}
}

// Answers past the size limit and runs past the item limit stop the run.
func TestLimits(t *testing.T) {
	for _, c := range []struct {
		name  string
		page  int64
		items int
		want  string
	}{{"answer size", 64, MaxItems, "16 MiB"}, {"items", MaxPage, 3, "500,000"}} {
		t.Run(c.name, func(t *testing.T) {
			p, n := maxPage, maxItems
			t.Cleanup(func() { maxPage, maxItems = p, n }) // after the runner stops
			maxPage, maxItems = c.page, c.items
			e := newEnv(t, false)
			f := newFake(t, domain.ImportEmby, testKey)
			mediaFixture(f)
			run, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportEmby, Address: f.srv.URL, APIKey: testKey})
			must(t, err)
			if run = e.wait(run.ID, domain.ImportPreviewing); run.State != domain.ImportFailed || !strings.Contains(run.Error, c.want) {
				t.Fatalf("%+v", run)
			}
		})
	}
}

// redirectTo sends every request on to another server.
func redirectTo(target string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusFound)
	})
}

// Requests are checked before anything runs.
func TestValidate(t *testing.T) {
	dir := t.TempDir()
	notDB := filepath.Join(dir, "notes.db")
	os.WriteFile(notDB, bytes.Repeat([]byte("x"), 1024), 0o600)
	for _, c := range []struct {
		name string
		req  Request
	}{
		{"unknown source", Request{Source: "kodi"}},
		{"no address", Request{Source: domain.ImportJellyfin, APIKey: testKey}},
		{"address with credentials", Request{Source: domain.ImportJellyfin, Address: "http://a:b@127.0.0.1:8096", APIKey: testKey}},
		{"ftp", Request{Source: domain.ImportEmby, Address: "ftp://127.0.0.1", APIKey: testKey}},
		{"plain http outside", Request{Source: domain.ImportEmby, Address: "http://example.com", APIKey: testKey}},
		{"no key", Request{Source: domain.ImportJellyfin, Address: "http://127.0.0.1:8096"}},
		{"key with a newline", Request{Source: domain.ImportJellyfin, Address: "http://127.0.0.1:8096", APIKey: "abcdefgh\r\nX: y"}},
		{"relative plex path", Request{Source: domain.ImportPlex, Path: "library.db"}},
		{"plex folder", Request{Source: domain.ImportPlex, Path: dir}},
		{"plex not sqlite", Request{Source: domain.ImportPlex, Path: notDB}},
		{"plex missing", Request{Source: domain.ImportPlex, Path: filepath.Join(dir, "none.db")}},
		{"plex path with a query", Request{Source: domain.ImportPlex, Path: notDB + "?mode=rw"}},
		{"too many rewrites", Request{Source: domain.ImportJellyfin, Address: "http://127.0.0.1:8096", APIKey: testKey,
			Rewrites: make([]Rewrite, MaxRewrites+1)}},
		{"empty rewrite", Request{Source: domain.ImportJellyfin, Address: "http://127.0.0.1:8096", APIKey: testKey,
			Rewrites: []Rewrite{{From: "/a"}}}},
	} {
		var in *InputError
		if _, err := validate(c.req); !errors.As(err, &in) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if st, err := validate(Request{Source: domain.ImportJellyfin, Address: "http://127.0.0.1:8096/", APIKey: testKey}); err != nil ||
		st.Address != "http://127.0.0.1:8096" {
		t.Fatalf("good request: %+v %v", st, err)
	}
}

// Each merge rule: Muncher's data is never lowered or overwritten by older data.
func TestMerge(t *testing.T) {
	t0 := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	for _, c := range []struct {
		name string
		cur  domain.UserItemData
		src  State
		kind domain.ItemKind
		want domain.UserItemData
	}{
		{"played stays played", domain.UserItemData{Played: true, PlayCount: 3}, State{PlayCount: 1}, domain.ItemMovie,
			domain.UserItemData{Played: true, PlayCount: 3}},
		{"played is taken", domain.UserItemData{}, State{Played: true, PlayCount: 2, LastPlayed: &t0}, domain.ItemMovie,
			domain.UserItemData{Played: true, PlayCount: 2, LastPlayedAt: &t0}},
		{"the later last play", domain.UserItemData{LastPlayedAt: &t1}, State{LastPlayed: &t0}, domain.ItemEpisode,
			domain.UserItemData{LastPlayedAt: &t1}},
		{"position when there is none", domain.UserItemData{}, State{PositionMs: 500}, domain.ItemMovie,
			domain.UserItemData{PositionMs: 500}},
		{"position when the source is later", domain.UserItemData{PositionMs: 100, LastPlayedAt: &t0},
			State{PositionMs: 500, LastPlayed: &t1}, domain.ItemMovie, domain.UserItemData{PositionMs: 500, LastPlayedAt: &t1}},
		{"no position when the source is older", domain.UserItemData{PositionMs: 100, LastPlayedAt: &t1},
			State{PositionMs: 500, LastPlayed: &t0}, domain.ItemMovie, domain.UserItemData{PositionMs: 100, LastPlayedAt: &t1}},
		{"no undated position over a dated one", domain.UserItemData{LastPlayedAt: &t1}, State{PositionMs: 500}, domain.ItemMovie,
			domain.UserItemData{LastPlayedAt: &t1}},
		{"finished later on the source", domain.UserItemData{PositionMs: 100, LastPlayedAt: &t0},
			State{Played: true, PlayCount: 1, LastPlayed: &t1}, domain.ItemEpisode,
			domain.UserItemData{Played: true, PlayCount: 1, LastPlayedAt: &t1}},
		{"favourites are added", domain.UserItemData{}, State{Favorite: true}, domain.ItemShow, domain.UserItemData{Favorite: true}},
		{"favourites are never removed", domain.UserItemData{Favorite: true}, State{}, domain.ItemTrack, domain.UserItemData{Favorite: true}},
		{"shows keep only favourites", domain.UserItemData{}, State{Played: true, PlayCount: 4, PositionMs: 9, LastPlayed: &t0},
			domain.ItemShow, domain.UserItemData{}},
		{"songs have no position", domain.UserItemData{}, State{PositionMs: 9, PlayCount: 4}, domain.ItemTrack,
			domain.UserItemData{PlayCount: 4}},
	} {
		got, _ := merge(c.cur, c.src, c.kind)
		if changed(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if freeName("Mix", []*domain.Playlist{{Name: "Mix"}, {Name: "Mix (2)"}}) != "Mix (3)" {
		t.Error("free name")
	}
	if n := freeName(strings.Repeat("a", 200), []*domain.Playlist{{Name: strings.Repeat("a", 200)}}); len([]rune(n)) != 200 ||
		!strings.HasSuffix(n, " (2)") {
		t.Errorf("long free name: %q", n)
	}
}

// Imported text is cleaned: control characters out, length capped.
func TestClean(t *testing.T) {
	if got := clean("a\x00b\u2028c\x1b[0m"); got != "a b c [0m" {
		t.Errorf("clean: %q", got)
	}
	if got := clean(strings.Repeat("é", 300)); len([]rune(got)) != maxText {
		t.Errorf("length %d", len([]rune(got)))
	}
	if got := clean("ok\xffok"); got != "ok\uFFFDok" {
		t.Errorf("utf8: %q", got)
	}
	if got := clean("evil‮gnp.exe⁦x‏y"); got != "evilgnp.exexy" {
		t.Errorf("bidi: %q", got)
	}
}

// Matching: each rule, ambiguous ids fall through to the next rule, and
// nothing fuzzier than exact title and year.
func TestMatcher(t *testing.T) {
	y := func(n int) *int { return &n }
	cat := &domain.ImportCatalog{
		Items: []domain.ImportCatalogItem{
			{ID: "m1", Kind: domain.ItemMovie, Title: "Dune", Year: y(2021)},
			{ID: "m2", Kind: domain.ItemMovie, Title: "Dune", Year: y(1984)},
			{ID: "m3", Kind: domain.ItemMovie, Title: "Solaris", OriginalTitle: "Солярис", Year: y(1972)},
			{ID: "m4", Kind: domain.ItemMovie, Title: "Copy", Year: y(2000)},
			{ID: "m5", Kind: domain.ItemMovie, Title: "Copy", Year: y(2000)},
			{ID: "sh", Kind: domain.ItemShow, Title: "Show", Year: y(2010)},
			{ID: "e1", Kind: domain.ItemEpisode, ShowID: "sh", Season: y(1), Episode: y(1), EpisodeEnd: y(2)},
		},
		ExternalIDs: []domain.ImportExternalID{
			{ItemID: "m4", Provider: "tmdb", Value: "1"}, {ItemID: "m5", Provider: "tmdb", Value: "1"},
			{ItemID: "sh", Provider: "tvdb", Value: "100"},
		},
		Paths: []domain.ImportPath{{ItemID: "m4", Path: "/m/copy-a.mkv"}, {ItemID: "m5", Path: "/m/copy-b.mkv"}},
	}
	m := NewMatcher(cat, []Rewrite{{From: `D:\Films`, To: "/m"}, {From: "D:", To: "/nowhere"}})
	items := map[string]*Item{"show": {ID: "show", Kind: domain.ItemShow, IDs: map[string]string{"tvdb": "100"}}}
	for _, c := range []struct {
		it   Item
		want Result
	}{
		{Item{ID: "a", Kind: domain.ItemMovie, Title: "Dune", Year: 2021}, Result{ItemID: "m1", Rule: RuleTitle}},
		{Item{ID: "b", Kind: domain.ItemMovie, Title: "DUNE!", Year: 1984}, Result{ItemID: "m2", Rule: RuleTitle}},
		{Item{ID: "c", Kind: domain.ItemMovie, Title: "Dune", Year: 2020}, Result{Reason: ReasonNoMatch}},
		{Item{ID: "d", Kind: domain.ItemMovie, Title: "Dune"}, Result{Reason: ReasonNoMatch}},
		{Item{ID: "e", Kind: domain.ItemMovie, Title: "солярис", Year: 1972}, Result{ItemID: "m3", Rule: RuleTitle}},
		// The same id twice, told apart by the path (Windows style, rewritten).
		{Item{ID: "f", Kind: domain.ItemMovie, Title: "Copy", Year: 2000, IDs: map[string]string{"tmdb": "1"},
			Paths: []string{`D:\Films\copy-b.mkv`}}, Result{ItemID: "m5", Rule: RulePath}},
		{Item{ID: "g", Kind: domain.ItemMovie, Title: "Copy", Year: 2000, IDs: map[string]string{"tmdb": "1"}}, Result{Reason: ReasonAmbiguous}},
		// The second number of a file with two episodes.
		{Item{ID: "h", Kind: domain.ItemEpisode, SeriesID: "show", Season: 1, Episode: 2, HasNumbers: true}, Result{ItemID: "e1", Rule: RuleTitle}},
		{Item{ID: "i", Kind: domain.ItemEpisode, ShowIDs: map[string]string{"tvdb": "100"}, Season: 1, Episode: 1, HasNumbers: true},
			Result{ItemID: "e1", Rule: RuleTitle}},
		{Item{ID: "j", Kind: domain.ItemEpisode, SeriesID: "nope", Season: 1, Episode: 1, HasNumbers: true}, Result{Reason: ReasonNoShow}},
		{Item{ID: "k", Kind: domain.ItemEpisode, SeriesID: "show", Season: 2, Episode: 1, HasNumbers: true}, Result{Reason: ReasonNoMatch}},
		{Item{ID: "l", Kind: "", Title: "Trailer"}, Result{Reason: ReasonUnsupported}},
		// Ids of another kind do not count.
		{Item{ID: "n", Kind: domain.ItemMovie, Title: "X", Year: 1, IDs: map[string]string{"tvdb": "100"}}, Result{Reason: ReasonNoMatch}},
	} {
		it := c.it
		if got := m.Match(&it, items); got != c.want {
			t.Errorf("%s: %+v, want %+v", it.ID, got, c.want)
		}
	}
	if got := m.Rewrite("D:/Films"); got != "/m" {
		t.Errorf("rewrite the prefix itself: %q", got)
	}
	if got := m.Rewrite("/data/FilmsX/a"); got != "/data/FilmsX/a" {
		t.Errorf("rewrite only on a boundary: %q", got)
	}
}

// A run whose job ended without it (cancelled while queued) is failed, its
// key dropped, and it can be deleted.
func TestEndedJob(t *testing.T) {
	e := newEnv(t, false)
	now := time.Now().UTC()
	job := &domain.Job{ID: db.NewID(), Kind: "test.never", Payload: "{}", State: domain.JobQueued, RunAt: now.Add(time.Hour),
		MaxAttempts: 1, CreatedAt: now}
	must(t, e.store.Jobs().Insert(bg, job))
	must(t, e.store.Jobs().Cancel(bg, job.ID, now))
	run := &domain.ImportRun{ID: db.NewID(), SourceKind: domain.ImportJellyfin, Label: "den", Settings: "{}",
		State: domain.ImportPreviewing, JobID: job.ID, CreatedAt: now, UpdatedAt: now}
	must(t, e.store.Imports().InsertRun(bg, run))
	e.svc.keys = map[string]string{run.ID: testKey}
	if err := e.svc.Delete(bg, run.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(e.svc.keys) != 0 {
		t.Fatal("key kept")
	}
	run.ID, run.State = db.NewID(), domain.ImportApplying
	must(t, e.store.Imports().InsertRun(bg, run))
	list, err := e.svc.List(bg, 10)
	must(t, err)
	if len(list) != 1 || list[0].State != domain.ImportFailed || list[0].Error == "" || list[0].FinishedAt == nil {
		t.Fatalf("list: %+v", list)
	}
}

// Episodes whose "show" is another episode, pointing back, end matching
// instead of recursing until the stack runs out.
func TestMatcherCycle(t *testing.T) {
	y := func(n int) *int { return &n }
	cat := &domain.ImportCatalog{Items: []domain.ImportCatalogItem{
		{ID: "sh", Kind: domain.ItemShow, Title: "Show", Year: y(2010)},
		{ID: "e1", Kind: domain.ItemEpisode, ShowID: "sh", Season: y(1), Episode: y(1)},
	}}
	m := NewMatcher(cat, nil)
	items := map[string]*Item{
		"a": {ID: "a", Kind: domain.ItemEpisode, SeriesID: "b", Season: 1, Episode: 1, HasNumbers: true},
		"b": {ID: "b", Kind: domain.ItemEpisode, SeriesID: "a", Season: 1, Episode: 1, HasNumbers: true},
		// A show whose own "series" is an episode of it.
		"s": {ID: "s", Kind: domain.ItemShow, SeriesID: "c"},
		"c": {ID: "c", Kind: domain.ItemEpisode, SeriesID: "s", Season: 1, Episode: 1, HasNumbers: true},
	}
	for _, id := range []string{"a", "b", "c", "s"} {
		if r := m.Match(items[id], items); r.ItemID != "" {
			t.Fatalf("%s matched %+v", id, r)
		}
	}
}

// A server answering two episodes that name each other as their show
// fails nothing and crashes nothing: the preview completes.
func TestEpisodeCycleFromServer(t *testing.T) {
	e := newEnv(t, false)
	f := newFake(t, domain.ImportJellyfin, testKey)
	f.users = []map[string]any{{"Id": "u1", "Name": "ann"}}
	played := &mbUserData{Played: true, PlayCount: 1}
	f.items["u1"] = []mbItem{
		{ID: "a", Type: "Episode", SeriesID: "b", ParentIndexNumber: iptr(1), IndexNumber: iptr(1), UserData: played},
		{ID: "b", Type: "Episode", SeriesID: "a", ParentIndexNumber: iptr(1), IndexNumber: iptr(1), UserData: played},
	}
	_, rep := e.preview(Request{Source: domain.ImportJellyfin, Address: f.srv.URL, APIKey: testKey})
	if u := rep.user("ann"); u == nil || u.Found.Matched != 0 || u.Found.Unmatched != 2 {
		t.Fatalf("report: %+v", rep.Users)
	}
}
