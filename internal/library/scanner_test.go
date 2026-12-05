package library

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/probe"
	"muncher/internal/testmedia"
)

var bg = context.Background()

// fakeProber returns a fixed 1080p H.264 result; it counts calls.
type fakeProber struct{ calls atomic.Int32 }

func (f *fakeProber) Probe(_ context.Context, file string) (*probe.Result, error) {
	f.calls.Add(1)
	if filepath.Base(file) == "broken.mkv" {
		return nil, errors.New("invalid data")
	}
	w, h, ch := 1920, 1080, 2
	dur := int64(6_000_000)
	return &probe.Result{
		Raw: `{"format":{}}`, Container: "mkv", DurationMs: &dur,
		Streams: []*domain.Stream{
			{Index: 0, Kind: "video", Codec: "h264", Width: &w, Height: &h, Default: true},
			{Index: 1, Kind: "audio", Codec: "aac", Channels: &ch, Language: "eng"},
		},
	}, nil
}

type env struct {
	t     *testing.T
	store db.Store
	sc    *Scanner
	prob  *fakeProber
	root  string
	lib   *domain.Library
	user  *domain.User
}

func newEnv(t *testing.T, kind domain.LibraryKind) *env {
	t.Helper()
	store, err := sqlite.Open(bg, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(bg); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	now := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "Test", Kind: kind, CreatedAt: now, UpdatedAt: now, Paths: []string{root}}
	if err := store.Libraries().Insert(bg, lib); err != nil {
		t.Fatal(err)
	}
	user := &domain.User{ID: db.NewID(), Username: "u", PasswordHash: "x", Role: domain.RoleOwner, CreatedAt: now}
	if err := store.Users().Create(bg, user); err != nil {
		t.Fatal(err)
	}
	fp := &fakeProber{}
	sc := &Scanner{Store: store, Prober: fp, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return &env{t: t, store: store, sc: sc, prob: fp, root: root, lib: lib, user: user}
}

// write creates a file with distinct content (so fingerprints differ).
func (e *env) write(rel, content string) string {
	e.t.Helper()
	p := filepath.Join(e.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) move(from, to string) {
	e.t.Helper()
	dst := filepath.Join(e.root, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(e.root, filepath.FromSlash(from)), dst); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) scan() Result {
	e.t.Helper()
	r, err := e.sc.Scan(bg, e.lib.ID, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) top() []*domain.ItemCard {
	e.t.Helper()
	cards, err := e.store.Items().TopCards(bg, e.user.ID, e.lib.ID, db.SortTitle, "", 100, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	return cards
}

func (e *env) byTitle(title string) *domain.ItemCard {
	e.t.Helper()
	for _, c := range e.top() {
		if c.Title == title {
			return c
		}
	}
	e.t.Fatalf("no item %q in %v", title, titles(e.top()))
	return nil
}

func titles(cards []*domain.ItemCard) []string {
	out := []string{}
	for _, c := range cards {
		out = append(out, c.Title)
	}
	return out
}

func (e *env) versions(itemID string) []*domain.Version {
	vs, err := e.store.Media().ListVersions(bg, itemID)
	if err != nil {
		e.t.Fatal(err)
	}
	return vs
}

func (e *env) files(versionID string) []*domain.MediaFile {
	fs, err := e.store.Media().ListFilesByVersion(bg, versionID)
	if err != nil {
		e.t.Fatal(err)
	}
	return fs
}

func (e *env) watch(itemID string, pos int64) {
	e.t.Helper()
	if _, err := ReportProgress(bg, e.store, e.user.ID, itemID, pos, 0); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) position(itemID string) int64 {
	e.t.Helper()
	d, err := e.store.UserData().Get(bg, e.user.ID, itemID)
	if err != nil {
		e.t.Fatalf("watch state for %s: %v", itemID, err)
	}
	return d.PositionMs
}

func TestMovieLibraryScan(t *testing.T) {
	e := newEnv(t, domain.LibraryMovies)
	e.write("Alien (1979)/Alien (1979).mkv", "alien-1080")
	e.write("Alien (1979)/Alien (1979) - 2160p.mkv", "alien-2160")
	e.write("Alien (1979)/Alien (1979).en.srt", "1\n00:00:01,000 --> 00:00:02,000\nHi\n")
	e.write("Alien (1979)/Alien (1979).sk.forced.srt", "sub")
	e.write("Heat.1995.1080p.BluRay.x264.mkv", "heat")
	e.write("Gone with the Wind (1939)/Gone with the Wind (1939) - cd1.avi", "gone-1")
	e.write("Gone with the Wind (1939)/Gone with the Wind (1939) - cd2.avi", "gone-2")
	e.write("Gone with the Wind (1939)/Extras/Making of.mkv", "extra")
	e.write("Heat.1995.sample.mkv", "sample")
	e.write("@eaDir/thumb.mkv", "nas junk")
	e.write("notes.txt", "not media")
	e.write("broken.mkv", "garbage")

	r := e.scan()
	if r.Found != 6 || r.Added != 6 || r.Probed != 5 || r.ProbeErrors != 1 || r.Missing != 0 {
		t.Fatalf("first scan: %+v", r)
	}
	if got := titles(e.top()); len(got) != 4 {
		t.Fatalf("movies: %v", got)
	}

	alien := e.byTitle("Alien")
	if *alien.Year != 1979 || *alien.RuntimeMs != 6_000_000 {
		t.Fatalf("alien: %+v", alien)
	}
	vs := e.versions(alien.ID)
	if len(vs) != 2 || vs[0].Label != "1080p H.264" || vs[0].VideoCodec != "h264" || vs[0].AudioCodec != "aac" {
		t.Fatalf("alien versions: %+v", vs[0])
	}
	// Subtitles belong to the file whose name they match.
	var subs []*domain.Stream
	for _, v := range vs {
		for _, f := range e.files(v.ID) {
			st, _ := e.store.Media().ListStreams(bg, f.ID)
			for _, s := range st {
				if s.External {
					subs = append(subs, s)
				}
			}
		}
	}
	if len(subs) != 2 || subs[0].Language != "en" || subs[0].Codec != "subrip" || subs[1].Language != "sk" || !subs[1].Forced {
		t.Fatalf("external subtitles: %+v", subs)
	}

	gone := e.byTitle("Gone with the Wind")
	gvs := e.versions(gone.ID)
	if len(gvs) != 1 || len(e.files(gvs[0].ID)) != 2 || *gone.RuntimeMs != 12_000_000 {
		t.Fatalf("multi-part: %d versions, runtime %v", len(gvs), *gone.RuntimeMs)
	}
	if e.byTitle("Heat").Year == nil {
		t.Fatal("heat year")
	}

	// Nothing changed: nothing happens, nothing is probed again.
	calls := e.prob.calls.Load()
	r = e.scan()
	if r.Changes() || e.prob.calls.Load() != calls {
		t.Fatalf("rescan changed things: %+v, probes %d→%d", r, calls, e.prob.calls.Load())
	}

	// A subtitle added later is picked up without re-probing.
	e.write("Heat.1995.1080p.BluRay.x264.cs.srt", "titulky")
	e.scan()
	heat := e.versions(e.byTitle("Heat").ID)[0]
	st, _ := e.store.Media().ListStreams(bg, e.files(heat.ID)[0].ID)
	if len(st) != 3 || !st[2].External || st[2].Language != "cs" || e.prob.calls.Load() != calls {
		t.Fatalf("added subtitle: %d streams, probes %d", len(st), e.prob.calls.Load())
	}

	// A changed file is probed again.
	e.write("Heat.1995.1080p.BluRay.x264.mkv", "heat, but re-encoded")
	r = e.scan()
	if r.Changed != 1 || e.prob.calls.Load() != calls+1 {
		t.Fatalf("changed file: %+v", r)
	}
}

func TestMovesKeepWatchState(t *testing.T) {
	e := newEnv(t, domain.LibraryMovies)
	e.write("Heat.1995.1080p.mkv", "heat")
	e.write("Arrival (2016).mkv", "arrival")
	e.scan()
	heat := e.byTitle("Heat")
	e.watch(heat.ID, 1_800_000)
	fileID := e.files(e.versions(heat.ID)[0].ID)[0].ID

	// Tidy rename: same movie, new folder and name.
	e.move("Heat.1995.1080p.mkv", "Heat (1995)/Heat (1995).mkv")
	r := e.scan()
	if r.Moved != 1 || r.Added != 0 || r.Missing != 1 {
		t.Fatalf("move: %+v", r)
	}
	again := e.byTitle("Heat")
	if again.ID != heat.ID || e.position(heat.ID) != 1_800_000 {
		t.Fatal("moving a file lost its item or watch state")
	}
	if f := e.files(e.versions(heat.ID)[0].ID); len(f) != 1 || f[0].ID != fileID || f[0].MissingSince != nil {
		t.Fatalf("file row not kept: %+v", f)
	}

	// Fixing a wrong name moves the file to another movie; the watch state follows.
	arrival := e.byTitle("Arrival")
	e.watch(arrival.ID, 2_000_000)
	// Thumbs, a hidden flag and a watchlist entry are the person's too.
	if err := e.store.Recommend().SetRating(bg, e.user.ID, arrival.ID, domain.RatingUp, db.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UserData().SetHidden(bg, e.user.ID, arrival.ID, true, db.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.store.Watchlist().Add(bg, &domain.WatchlistEntry{UserID: e.user.ID, Kind: domain.ItemMovie, ItemID: arrival.ID, TmdbID: 329865}, 0); err != nil {
		t.Fatal(err)
	}
	e.move("Arrival (2016).mkv", "Arrival Fixed (2016)/Arrival Fixed (2016).mkv")
	r = e.scan()
	if r.Moved != 1 {
		t.Fatalf("rename: %+v", r)
	}
	fixed := e.byTitle("Arrival Fixed")
	if e.position(fixed.ID) != 2_000_000 {
		t.Fatal("watch state did not follow the renamed file")
	}
	if n, err := e.store.Recommend().Rating(bg, e.user.ID, fixed.ID); err != nil || n != domain.RatingUp {
		t.Fatalf("thumb after the rename: %d, %v", n, err)
	}
	if h, err := e.store.UserData().Hidden(bg, e.user.ID, fixed.ID); err != nil || !h {
		t.Fatalf("hidden flag after the rename: %v, %v", h, err)
	}
	if has, err := e.store.Watchlist().Has(bg, e.user.ID, fixed.ID); err != nil || !has {
		t.Fatalf("watchlist entry after the rename: %v, %v", has, err)
	}
	if len(e.top()) != 2 {
		t.Fatalf("old empty item left behind: %v", titles(e.top()))
	}
}

func TestMissingFilesAndOfflineDrives(t *testing.T) {
	e := newEnv(t, domain.LibraryMovies)
	e.write("Heat (1995).mkv", "heat")
	e.write("Alien (1979).mkv", "alien")
	e.scan()
	heat := e.byTitle("Heat")
	e.watch(heat.ID, 1_000_000)

	// A deleted file: the item disappears from browsing but nothing is lost.
	if err := os.Rename(filepath.Join(e.root, "Heat (1995).mkv"), filepath.Join(t.TempDir(), "away.mkv")); err != nil {
		t.Fatal(err)
	}
	r := e.scan()
	if r.Missing != 1 || len(e.top()) != 1 {
		t.Fatalf("missing: %+v, %v", r, titles(e.top()))
	}
	c, _ := e.store.Libraries().Counts(bg, e.lib.ID)
	if c.MissingFiles != 1 {
		t.Fatalf("counts: %+v", c)
	}
	// It comes back: same item, same watch state.
	e.write("Heat (1995).mkv", "heat")
	r = e.scan()
	if r.Moved+r.Restored != 1 || e.byTitle("Heat").ID != heat.ID || e.position(heat.ID) != 1_000_000 {
		t.Fatalf("return: %+v", r)
	}

	// The drive is unplugged: the root is gone. Nothing may be marked missing.
	offline := e.root + "-unplugged"
	if err := os.Rename(e.root, offline); err != nil {
		t.Fatal(err)
	}
	r = e.scan()
	if r.Missing != 0 || len(r.SkippedRoot) != 1 || len(e.top()) != 2 {
		t.Fatalf("unplugged drive: %+v, %v", r, titles(e.top()))
	}
	// The mount point exists but is empty (drive not mounted): same rule.
	if err := os.MkdirAll(e.root, 0o755); err != nil {
		t.Fatal(err)
	}
	r = e.scan()
	if r.Missing != 0 || len(r.SkippedRoot) != 1 || len(e.top()) != 2 {
		t.Fatalf("empty mount point: %+v", r)
	}
	// Plugged back in: everything is there, nothing was lost.
	os.Remove(e.root)
	if err := os.Rename(offline, e.root); err != nil {
		t.Fatal(err)
	}
	r = e.scan()
	if r.Changes() || len(e.top()) != 2 || e.position(heat.ID) != 1_000_000 {
		t.Fatalf("back online: %+v", r)
	}

	// Removing a folder from the library marks its files missing, nothing more.
	other := t.TempDir()
	if err := e.store.Libraries().SetPaths(bg, e.lib.ID, []string{other}); err != nil {
		t.Fatal(err)
	}
	r = e.scan()
	if r.Missing != 2 || len(e.top()) != 0 {
		t.Fatalf("folder removed: %+v", r)
	}
	if _, err := e.store.Items().Get(bg, heat.ID); err != nil {
		t.Fatal("item deleted by a scan")
	}
}

func TestShowLibraryScan(t *testing.T) {
	e := newEnv(t, domain.LibraryShows)
	e.write("Lost (2004)/Season 01/Lost - S01E01 - Pilot (1).mkv", "l11")
	e.write("Lost (2004)/Season 01/Lost - S01E02 - Pilot (2).mkv", "l12")
	e.write("Lost (2004)/Season 02/Lost - S02E01E02 - Man of Science.mkv", "l21")
	e.write("Lost (2004)/Specials/Lost - S00E01 - Recap.mkv", "l01")
	e.write("Breaking.Bad.S05E14.Ozymandias.1080p.mkv", "bb")
	e.write("The Daily Show/The Daily Show 2024-03-15.mp4", "tds")
	e.write("Random Show/notes about stuff.mkv", "?")

	r := e.scan()
	if r.Found != 7 || r.Added != 6 || len(r.Unparsed) != 1 {
		t.Fatalf("scan: %+v", r)
	}
	shows := e.top()
	if got := titles(shows); len(got) != 3 || got[0] != "Breaking Bad" || got[1] != "The Daily Show" || got[2] != "Lost" {
		t.Fatalf("shows (sorted, ignoring 'The'): %v", got)
	}
	lost := e.byTitle("Lost")
	if lost.EpisodeCount != 4 || lost.UnplayedCount != 4 || *lost.Year != 2004 {
		t.Fatalf("lost: %+v", lost)
	}
	seasons, _ := e.store.Items().ChildCards(bg, e.user.ID, lost.ID)
	if len(seasons) != 3 || seasons[0].Title != "Specials" || seasons[1].Title != "Season 1" || seasons[1].EpisodeCount != 2 {
		t.Fatalf("seasons: %v", titles(seasons))
	}
	eps, _ := e.store.Items().ChildCards(bg, e.user.ID, seasons[1].ID)
	if len(eps) != 2 || eps[0].Title != "Pilot (1)" || *eps[1].IndexNumber != 2 || *eps[1].ParentIndexNumber != 1 {
		t.Fatalf("episodes: %+v", eps)
	}
	s2, _ := e.store.Items().ChildCards(bg, e.user.ID, seasons[2].ID)
	full, _ := e.store.Items().Get(bg, s2[0].ID)
	if *full.IndexNumber != 1 || full.IndexNumberEnd == nil || *full.IndexNumberEnd != 2 {
		t.Fatalf("multi-episode: %+v", full)
	}

	// Watching an episode updates the show's unplayed count; marking the
	// whole show watched covers every episode.
	e.watch(eps[0].ID, 6_000_000)
	if c := e.byTitle("Lost"); c.UnplayedCount != 3 {
		t.Fatalf("after watching: %+v", c)
	}
	if err := SetPlayed(bg, e.store, e.user.ID, lost.ID, true); err != nil {
		t.Fatal(err)
	}
	if c := e.byTitle("Lost"); c.UnplayedCount != 0 {
		t.Fatalf("after marking the show watched: %+v", c)
	}
	if err := SetPlayed(bg, e.store, e.user.ID, seasons[1].ID, false); err != nil {
		t.Fatal(err)
	}
	if c := e.byTitle("Lost"); c.UnplayedCount != 2 {
		t.Fatalf("after unmarking a season: %+v", c)
	}
}

func TestWatchRules(t *testing.T) {
	e := newEnv(t, domain.LibraryMovies)
	e.write("Heat (1995).mkv", "heat") // fake runtime 6 000 000 ms
	e.scan()
	heat := e.byTitle("Heat")

	e.watch(heat.ID, 10_000) // too early to resume
	if e.position(heat.ID) != 0 {
		t.Fatal("tiny position saved")
	}
	e.watch(heat.ID, 3_000_000)
	cw, _ := e.store.Items().ContinueWatching(bg, e.user.ID, 10)
	if e.position(heat.ID) != 3_000_000 || len(cw) != 1 {
		t.Fatal("resume position not saved")
	}
	e.watch(heat.ID, 5_500_000) // past 90 %
	d, _ := e.store.UserData().Get(bg, e.user.ID, heat.ID)
	if !d.Played || d.PlayCount != 1 || d.PositionMs != 0 {
		t.Fatalf("finished: %+v", d)
	}
	cw, _ = e.store.Items().ContinueWatching(bg, e.user.ID, 10)
	if len(cw) != 0 {
		t.Fatal("finished movie still in continue watching")
	}
	show := &domain.Item{ID: db.NewID(), LibraryID: e.lib.ID, Kind: domain.ItemShow, GroupKey: "x", Title: "x",
		SortTitle: "x", AddedAt: db.Now(), UpdatedAt: db.Now()}
	if err := e.store.Items().Insert(bg, show); err != nil {
		t.Fatal(err)
	}
	if _, err := ReportProgress(bg, e.store, e.user.ID, show.ID, 1000, 0); !errors.Is(err, ErrNotPlayable) {
		t.Fatalf("progress on a show: %v", err)
	}
}

func TestRealFilesWithFFprobe(t *testing.T) {
	testmedia.Require(t)
	e := newEnv(t, domain.LibraryMovies)
	path, err := probe.Find("")
	if err != nil {
		t.Fatal(err)
	}
	e.sc.Prober = probe.New(path)
	testmedia.Make(t, filepath.Join(e.root, "Clip (2024)", "Clip (2024).mp4"), testmedia.Options{Seconds: 2, Audio: true, Chapters: true})
	testmedia.Make(t, filepath.Join(e.root, "Clip (2024)", "Clip (2024) - 4K.mkv"), testmedia.Options{VideoCodec: "libx265", HDR10: true, Size: "3840x2160", Seconds: 0.5})
	r := e.scan()
	if r.Added != 2 || r.Probed != 2 || r.ProbeErrors != 0 {
		t.Fatalf("scan: %+v", r)
	}
	clip := e.byTitle("Clip")
	vs := e.versions(clip.ID)
	if len(vs) != 2 || vs[0].Label != "4K HDR10 HEVC" || vs[1].Label != "SD H.264" || vs[1].Container != "mp4" {
		t.Fatalf("versions: %q %q", vs[0].Label, vs[1].Label)
	}
	ch, _ := e.store.Media().ListChapters(bg, e.files(vs[1].ID)[0].ID)
	if len(ch) != 2 {
		t.Fatalf("chapters: %+v", ch)
	}
}

func TestContentHashSeesMovesNotEdits(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	big := make([]byte, 400<<10)
	for i := range big {
		big[i] = byte(i * 7)
	}
	os.WriteFile(a, big, 0o644)
	h1, _ := ContentHash(a, int64(len(big)))
	b := filepath.Join(dir, "b")
	os.Rename(a, b)
	h2, _ := ContentHash(b, int64(len(big)))
	big[len(big)/2] ^= 0xff // an edit in the sampled middle
	os.WriteFile(b, big, 0o644)
	h3, _ := ContentHash(b, int64(len(big)))
	if h1 != h2 || h1 == h3 {
		t.Fatalf("hashes: %s %s %s", h1, h2, h3)
	}
	_ = time.Now
}

// Anime and documentary libraries hold films and series together: a file is
// an episode when its name says so, and a film otherwise, even inside a
// series' folder.
func TestMixedLibraryScan(t *testing.T) {
	e := newEnv(t, domain.LibraryAnime)
	e.write("Naruto/Season 01/Naruto - S01E01.mkv", "n1")
	e.write("Naruto/Season 01/Naruto - S01E02.mkv", "n2")
	e.write("Naruto/Naruto the Movie (2004).mkv", "nm")
	e.write("Frieren/[SubsPlease] Sousou no Frieren - 01 (1080p).mkv", "f1")
	e.write("Frieren/[SubsPlease] Sousou no Frieren - 02 (1080p).mkv", "f2")
	e.write("[SubsPlease] Dandadan - 03 (1080p) [ABCD1234].mkv", "d3")
	e.write("Spirited Away (2001)/Spirited Away (2001).mkv", "sa")
	e.write("[Group] Kimi no Na wa (2016) [1080p].mkv", "kn")

	r := e.scan()
	if r.Found != 8 || r.Added != 8 || len(r.Unparsed) != 0 {
		t.Fatalf("scan: %+v", r)
	}
	kinds := map[string]domain.ItemKind{}
	for _, c := range e.top() {
		kinds[c.Title] = c.Kind
	}
	want := map[string]domain.ItemKind{
		"Naruto": domain.ItemShow, "Naruto the Movie": domain.ItemMovie, "Frieren": domain.ItemShow,
		"Dandadan": domain.ItemShow, "Spirited Away": domain.ItemMovie, "Kimi no Na wa": domain.ItemMovie,
	}
	if len(kinds) != len(want) {
		t.Fatalf("top-level items: %v", kinds)
	}
	for title, k := range want {
		if kinds[title] != k {
			t.Errorf("%s: %s, want %s (all: %v)", title, kinds[title], k, kinds)
		}
	}
	if c := e.byTitle("Frieren"); c.EpisodeCount != 2 {
		t.Fatalf("frieren: %+v", c)
	}
}

// A show folder the way tinyMediaManager or Kodi leave it: a trailer next to
// the seasons is not a film, and a film in the show's folder keeps its own
// name rather than the show's.
func TestMixedLibraryExtrasAndFilmsInShows(t *testing.T) {
	e := newEnv(t, domain.LibraryAnime)
	e.write("Am I Actually the Strongest (2023)/Season 1/Am I Actually the Strongest - S01E01.mkv", "a1")
	e.write("Am I Actually the Strongest (2023)/Season 1/Am I Actually the Strongest - S01E02.mkv", "a2")
	e.write("Am I Actually the Strongest (2023)/tvshow-trailer.mp4", "trailer")
	e.write("Am I Actually the Strongest (2023)/Trailers/Teaser 1.mp4", "teaser")
	e.write("Demon Slayer (2019)/Season 1/Demon Slayer - S01E01.mkv", "d1")
	e.write("Demon Slayer (2019)/Demon Slayer Mugen Train.mkv", "mt")
	e.write("Spirited Away (2001)/Spirited Away.mkv", "sa")
	e.write("Spirited Away (2001)/Spirited Away-trailer.mkv", "sat")

	r := e.scan()
	if r.Found != 5 || len(r.Unparsed) != 0 {
		t.Fatalf("scan: %+v", r)
	}
	kinds := map[string]domain.ItemKind{}
	for _, c := range e.top() {
		kinds[c.Title] = c.Kind
	}
	want := map[string]domain.ItemKind{
		"Am I Actually the Strongest": domain.ItemShow, "Demon Slayer": domain.ItemShow,
		"Demon Slayer Mugen Train": domain.ItemMovie, "Spirited Away": domain.ItemMovie,
	}
	if len(kinds) != len(want) {
		t.Fatalf("top-level items: %v", kinds)
	}
	for title, k := range want {
		if kinds[title] != k {
			t.Errorf("%s: %s, want %s (all: %v)", title, kinds[title], k, kinds)
		}
	}
	// Spirited Away has no year in its file name: its folder's year stands.
	if c := e.byTitle("Spirited Away"); c.Year == nil || *c.Year != 2001 {
		t.Fatalf("spirited away: %+v", c)
	}
}
