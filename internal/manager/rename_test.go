package manager

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/library"
)

func TestRenderAndSanitize(t *testing.T) {
	f := map[string]string{"title": "Star Wars: Episode IV", "year": "1977"}
	if got := Render(DefaultTemplates.MovieFolder, f); got != "Star Wars - Episode IV (1977)" {
		t.Fatal(got)
	}
	if got := Render(DefaultTemplates.MovieFile, map[string]string{"title": "Heat"}); got != "Heat" {
		t.Fatal("optional parts must vanish:", got)
	}
	ep := map[string]string{"show": "Lost", "season": "1", "episode": "2", "episodeEnd": "3", "title": "Pilot?"}
	if got := Render(DefaultTemplates.EpisodeFile, ep); got != "Lost - S01E02-E03 - Pilot" {
		t.Fatal(got)
	}
	for in, want := range map[string]string{"a/b\\c": "a-b-c", "CON": "_CON", "end. ": "end", "tab\there": "tab here", `"x"`: "'x'"} {
		if got := Sanitize(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	bad := DefaultTemplates
	bad.MovieFile = "{title} {rating}"
	if bad.Validate() == nil {
		t.Fatal("unknown field accepted")
	}
	bad.MovieFile = "{title}/x"
	if bad.Validate() == nil {
		t.Fatal("slash accepted")
	}
	if DefaultTemplates.Validate() != nil {
		t.Fatal("defaults invalid")
	}
}

// messy builds a library the way real downloads look.
func messy(t *testing.T) (root, movies, tv string) {
	root = t.TempDir()
	movies, tv = filepath.Join(root, "Movies"), filepath.Join(root, "TV")
	files := map[string]string{
		"Movies/Alien.1979.1080p.BluRay.x264-GRP/Alien.1979.1080p.BluRay.x264-GRP.mkv":    "alien",
		"Movies/Alien.1979.1080p.BluRay.x264-GRP/Alien.1979.1080p.BluRay.x264-GRP.en.srt": "sub",
		"Movies/Alien.1979.1080p.BluRay.x264-GRP/poster.jpg":                              "poster",
		"Movies/Alien.1979.1080p.BluRay.x264-GRP/extras/notes.txt":                        "notes",
		"Movies/heat.1995.mkv":                                         "heat",
		"Movies/heat.1995.nfo":                                         "<movie/>",
		"Movies/Amélie (2001)/amelie.2001.mkv":                         "amelie",
		"Movies/Blade Runner 2049 (2017)/Blade Runner 2049 (2017).mkv": "br",
		"TV/lost/tvshow.nfo":                                           "<tvshow/>",
		"TV/lost/Season 1/lost.s01e01.720p.mkv":                        "e1",
		"TV/lost/Season 1/lost.s01e01.720p.en.srt":                     "e1sub",
		"TV/lost/Season 1/lost.s01e02.mkv":                             "e2",
		"TV/Severance.S01E01.mkv":                                      "sev",
	}
	for rel, content := range files {
		put(t, filepath.Join(root, filepath.FromSlash(rel)), content)
	}
	return root, movies, tv
}

type lib struct {
	store *sqlite.Store
	user  *domain.User
	libs  map[string]*domain.Library
}

func scanned(t *testing.T, movies, tv string) *lib {
	store, err := sqlite.Open(bg, filepath.Join(t.TempDir(), "m.db"))
	must(t, err)
	t.Cleanup(func() { store.Close() })
	must(t, store.Migrate(bg))
	now := db.Now()
	l := &lib{store: store, libs: map[string]*domain.Library{}}
	l.user = &domain.User{ID: db.NewID(), Username: "o", PasswordHash: "x", Role: domain.RoleOwner, CreatedAt: now, AllLibraries: true}
	must(t, store.Users().Create(bg, l.user))
	for name, path := range map[string]string{"movies": movies, "tv": tv} {
		kind := domain.LibraryMovies
		if name == "tv" {
			kind = domain.LibraryShows
		}
		lb := &domain.Library{ID: db.NewID(), Name: name, Kind: kind, WriteMode: "managed", Paths: []string{path}, CreatedAt: now, UpdatedAt: now}
		must(t, store.Libraries().Insert(bg, lb))
		l.libs[name] = lb
	}
	l.scan(t, false)
	return l
}

func (l *lib) scan(t *testing.T, quiet bool) {
	t.Helper()
	sc := &library.Scanner{Store: l.store, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for name, lb := range l.libs {
		res, err := sc.Scan(bg, lb.ID, nil)
		must(t, err)
		if quiet && (res.Added+res.Missing+res.Moved+res.Changed > 0) {
			t.Fatalf("%s: the catalogue did not follow the files: %+v", name, res)
		}
	}
}

// retitle gives items the names a metadata provider would.
func (l *lib) retitle(t *testing.T, libName, old, title string, year int) {
	t.Helper()
	cards, err := l.store.Items().TopCards(bg, l.user.ID, l.libs[libName].ID, db.SortTitle, "", 100, 0)
	must(t, err)
	for _, c := range cards {
		if strings.EqualFold(c.Title, old) {
			it, _ := l.store.Items().Get(bg, c.ID)
			it.Title = title
			if year > 0 {
				it.Year = &year
			}
			it.MatchState = domain.MatchMatched
			must(t, l.store.Metadata().UpdateItem(bg, it))
			return
		}
	}
	t.Fatalf("no %q in %s", old, libName)
}

func (l *lib) episodeTitles(t *testing.T, titles map[int]string) {
	cards, _ := l.store.Items().TopCards(bg, l.user.ID, l.libs["tv"].ID, db.SortTitle, "", 100, 0)
	for _, c := range cards {
		eps, _ := l.store.Metadata().ShowEpisodes(bg, c.ID)
		for _, ep := range eps {
			if title, ok := titles[*ep.IndexNumber]; ok && strings.EqualFold(c.Title, "lost") {
				ep.Title = title
				ep.MatchState = domain.MatchMatched
				must(t, l.store.Metadata().UpdateItem(bg, ep))
			}
		}
	}
}

func TestRenameLibraryAndUndo(t *testing.T) {
	root, movies, tv := messy(t)
	l := scanned(t, movies, tv)
	l.retitle(t, "movies", "amelie", "Amélie", 2001)
	l.retitle(t, "movies", "heat", "Heat", 1995)
	l.retitle(t, "tv", "lost", "Lost", 2004)
	l.retitle(t, "tv", "severance", "Severance", 0)
	l.episodeTitles(t, map[int]string{1: "Pilot (1)", 2: "Pilot (2)"})
	before := tree(t, root)

	j := &Journal{Store: l.store}
	for _, name := range []string{"movies", "tv"} {
		plan, err := PlanRename(bg, l.store, l.libs[name].ID, l.user.ID)
		must(t, err)
		if len(plan.Conflicts) > 0 {
			t.Fatalf("%s conflicts: %+v", name, plan.Conflicts)
		}
		must(t, plan.Save(bg, l.store))
		must(t, j.Apply(bg, plan.Batch.ID))
	}
	after := tree(t, root)
	want := []string{
		"Movies/Alien (1979)/Alien (1979).mkv",
		"Movies/Alien (1979)/Alien (1979).en.srt",
		"Movies/Alien (1979)/poster.jpg",
		"Movies/Alien (1979)/extras/notes.txt",
		"Movies/Heat (1995)/Heat (1995).mkv",
		"Movies/Heat (1995)/Heat (1995).nfo",
		"Movies/Amélie (2001)/Amélie (2001).mkv",
		"Movies/Blade Runner 2049 (2017)/Blade Runner 2049 (2017).mkv",
		"TV/Lost (2004)/tvshow.nfo",
		"TV/Lost (2004)/Season 01/Lost - S01E01 - Pilot (1).mkv",
		"TV/Lost (2004)/Season 01/Lost - S01E01 - Pilot (1).en.srt",
		"TV/Lost (2004)/Season 01/Lost - S01E02 - Pilot (2).mkv",
	}
	for _, w := range want {
		if _, ok := after[filepath.FromSlash(w)]; !ok {
			t.Errorf("missing %s", w)
		}
	}
	for k := range after {
		if strings.Contains(k, "Alien.1979") || strings.Contains(k, "heat.1995") || strings.Contains(k, "Season 1"+string(filepath.Separator)) {
			t.Errorf("left behind: %s", k)
		}
	}
	sev := false
	for k := range after {
		sev = sev || strings.HasPrefix(k, filepath.FromSlash("TV/Severance/Season 01/Severance - S01E01"))
	}
	if !sev || t.Failed() {
		t.Fatalf("after renaming:\n%s", diff(before, after))
	}
	// The catalogue followed: a scan finds nothing new, moved or missing.
	l.scan(t, true)

	// A second plan has nothing left to do.
	again, err := PlanRename(bg, l.store, l.libs["movies"].ID, l.user.ID)
	must(t, err)
	if len(again.Ops) != 0 {
		t.Fatalf("second plan: %d steps", len(again.Ops))
	}

	// Undo both, newest first: everything is as it was.
	for _, name := range []string{"tv", "movies"} {
		batches, _ := l.store.Manager().Batches(bg, l.libs[name].ID, 5)
		must(t, j.Undo(bg, batches[0].ID))
	}
	if d := diff(before, tree(t, root)); d != "" {
		t.Fatalf("undo left differences:\n%s", d)
	}
	l.scan(t, true)
}

func TestRenameConflicts(t *testing.T) {
	root, movies, tv := messy(t)
	// Something unrelated already has the name heat would get.
	put(t, filepath.Join(movies, "Heat (1995)", "Heat (1995).nfo"), "someone else's file")
	l := scanned(t, movies, tv)
	l.retitle(t, "movies", "heat", "Heat", 1995)
	plan, err := PlanRename(bg, l.store, l.libs["movies"].ID, l.user.ID)
	must(t, err)
	found := false
	for _, c := range plan.Conflicts {
		found = found || (strings.EqualFold(c.Title, "heat") && strings.Contains(c.Reason, "already exists"))
	}
	if !found {
		t.Fatalf("conflict not reported: %+v", plan.Conflicts)
	}
	for _, o := range plan.Ops {
		if strings.Contains(o.Src, "heat.1995") {
			t.Fatalf("a conflicting title still has steps: %+v", o)
		}
	}
	_ = root
	_ = os.Remove
}
