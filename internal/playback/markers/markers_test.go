package markers

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
)

func TestFromChapters(t *testing.T) {
	ch := []*domain.Chapter{
		{StartMs: 0, Title: "Previously on"},
		{StartMs: 45_000, Title: "Opening"},
		{StartMs: 95_000, Title: "Chapter 3"},
		{StartMs: 2_500_000, EndMs: 2_600_000, Title: "End Credits"},
		{StartMs: 2_600_000, Title: "Next time on Lost"},
		{StartMs: 2_650_000, Title: "Intro"}, // second intro ignored
	}
	got := FromChapters(ch, 2_700_000)
	want := map[string][2]int64{
		domain.MarkerRecap: {0, 45_000}, domain.MarkerIntro: {45_000, 95_000},
		domain.MarkerCredits: {2_500_000, 2_600_000}, domain.MarkerPreview: {2_600_000, 2_650_000},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for _, m := range got {
		if w := want[m.Kind]; m.StartMs != w[0] || m.EndMs != w[1] || m.Source != domain.MarkerFromChapter || m.Confidence != 1 {
			t.Fatalf("%s: %+v", m.Kind, m)
		}
	}
	if len(FromChapters([]*domain.Chapter{{Title: "Chapter 1"}, {StartMs: 10, Title: "Introduction to physics"}}, 100)) != 0 {
		t.Fatal("ordinary chapter names must not become markers")
	}
	for title, kind := range map[string]string{
		"OP": domain.MarkerIntro, "Opening 2": domain.MarkerIntro, "02 - Opening": domain.MarkerIntro, "op1": domain.MarkerIntro,
		"ED": domain.MarkerCredits, "Ending Theme": domain.MarkerCredits, "3. End Credits": domain.MarkerCredits,
		"Previously on Lost": domain.MarkerRecap, "Next Episode Preview": domain.MarkerPreview,
		"Opening scene at the docks": "", "Edward": "", "Prologue": "",
	} {
		if got := ChapterKind(title); got != kind {
			t.Errorf("%q: %q, want %q", title, got, kind)
		}
	}
}

// synth makes fingerprints: random values around a shared stretch.
func synth(r *rand.Rand, shared []uint32, before, after int, noise int) []uint32 {
	var out []uint32
	for range before {
		out = append(out, r.Uint32())
	}
	for _, v := range shared {
		if noise > 0 && r.Intn(noise) == 0 {
			v ^= 1 << uint(r.Intn(32)) // a little noise
		}
		out = append(out, v)
	}
	for range after {
		out = append(out, r.Uint32())
	}
	return out
}

func randomValues(r *rand.Rand, n int) []uint32 {
	v := make([]uint32, n)
	for i := range v {
		v[i] = r.Uint32()
	}
	return v
}

func TestCompareSynthetic(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	shared := randomValues(r, 250) // ~31 s
	a, b := synth(r, shared, 100, 400, 10), synth(r, shared, 700, 50, 10)
	m, ok := Compare(a, b)
	if !ok || m.AStart != 100 || m.BStart != 700 || m.AEnd-m.AStart != 250 {
		t.Fatalf("%+v %v", m, ok)
	}
	if _, ok := Compare(a[:5], nil); ok {
		t.Fatal("empty input matched")
	}

	// Talk over the music: a second and a half of unrelated values in the
	// middle does not split the stretch.
	b2 := append([]uint32(nil), b...)
	for i := 700 + 100; i < 700+112; i++ {
		b2[i] = r.Uint32()
	}
	if m, ok := Compare(a, b2); !ok || m.AEnd-m.AStart != 250 {
		t.Fatalf("bridged: %+v %v", m, ok)
	}

	// Silence matches everything; it is not a shared intro.
	silence := make([]uint32, 300)
	for i := range silence {
		silence[i] = 0x256df977
	}
	a3, b3 := append(randomValues(r, 50), silence...), append(randomValues(r, 80), silence...)
	if m, ok := Compare(a3, b3); ok && m.Seconds() >= MinSeconds {
		t.Fatalf("silence matched: %+v", m)
	}
}

// TestShared: an episode's intro is the stretch most neighbours agree on,
// with the confidence growing with agreement; credits that a scene follows
// end where it starts.
func TestShared(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	theme, ending := randomValues(r, 240), randomValues(r, 200) // ~30 s, ~25 s
	other := randomValues(r, 240)                               // an opening only two episodes have
	var eps []*Episode
	for i := range 6 {
		pre := []int{10, 300, 40, 120, 5, 220}[i]
		head := synth(r, theme, pre, 2000, 12)
		if i == 5 {
			head = synth(r, other, pre, 2000, 12)
		}
		after := 16
		if i == 2 {
			after = 160 // a 20-second scene after the credits
		}
		tail := synth(r, ending, 1200, after, 12)
		dur := int64(1_500_000)
		eps = append(eps, &Episode{Key: fmt.Sprint(i), Order: 10000 + i + 1, DurationMs: dur,
			Prints: &Prints{Head: head, Tail: tail, TailStartMs: dur - itemMs(len(tail))}})
	}
	sp, ok := SharedIntro(eps[1], eps)
	if !ok || sp.Support != 4 || sp.Compared != 5 {
		t.Fatalf("intro: %+v %v", sp, ok)
	}
	if want := itemMs(300 + 240); sp.EndMs < want-200 || sp.EndMs > want+200 {
		t.Fatalf("intro end %d, want %d", sp.EndMs, want)
	}
	if sp.Confidence < 0.85 {
		t.Fatalf("confidence %.2f", sp.Confidence)
	}
	// The odd one out finds nothing shared by its neighbours.
	if sp, ok := SharedIntro(eps[5], eps); ok {
		t.Fatalf("odd opening matched: %+v", sp)
	}
	// Two episodes alone: found, but less sure.
	if sp, ok := SharedIntro(eps[0], eps[:2]); !ok || sp.Confidence >= 0.7 {
		t.Fatalf("pair: %+v %v", sp, ok)
	}
	// Credits: to the end of the file …
	c, ok := SharedCredits(eps[0], eps)
	if !ok || c.EndMs != eps[0].DurationMs {
		t.Fatalf("credits: %+v %v", c, ok)
	}
	// … or up to the scene after them.
	c, ok = SharedCredits(eps[2], eps)
	if want := eps[2].DurationMs - itemMs(160); !ok || c.EndMs < want-300 || c.EndMs > want+300 {
		t.Fatalf("credits before a scene: %+v %v, want end %d", c, ok, want)
	}
}

func TestClassifyAndCreditsRun(t *testing.T) {
	w, h := frameW, frameH
	frame := func(fill byte) []byte {
		px := make([]byte, w*h)
		for i := range px {
			px[i] = fill
		}
		return px
	}
	black := frame(16)
	credits := frame(16)
	for line := 10; line < 80; line += 6 { // lines of thin text
		for x := 50; x < 110; x++ {
			if x%3 != 0 {
				credits[line*w+x] = 200
			}
		}
	}
	night := frame(16)
	for y := 30; y < 60; y++ { // a lit window: a soft blob
		for x := 60; x < 100; x++ {
			night[y*w+x] = 180
		}
	}
	scene := frame(110)
	for i, k := range map[string]FrameKind{"black": FrameBlack, "credits": FrameCredits, "night": FrameScene, "scene": FrameScene} {
		px := map[string][]byte{"black": black, "credits": credits, "night": night, "scene": scene}[i]
		if got := ClassifyFrame(px, w, h); got != k {
			t.Errorf("%s: %v, want %v", i, got, k)
		}
	}

	// Scenes, credits from 100 s to 160 s (one flash in them), then a scene.
	var s []Sample
	for t := 0.0; t < 180; t += 2 {
		k := FrameScene
		if t >= 100 && t < 160 {
			k = FrameCredits
		}
		if t == 130 {
			k = FrameScene
		}
		s = append(s, Sample{t, k})
	}
	start, end, ok := CreditsRun(s, 45)
	if !ok || start != 100 || end != 160 {
		t.Fatalf("credits run %.0f–%.0f %v", start, end, ok)
	}
	// A short black stretch in a scene is not credits.
	var b []Sample
	for t := 0.0; t < 180; t += 2 {
		k := FrameScene
		if t >= 60 && t < 90 {
			k = FrameBlack
		}
		b = append(b, Sample{t, k})
	}
	if _, _, ok := CreditsRun(b, 20); ok {
		t.Fatal("black stretch taken for credits")
	}
}

// ── with FFmpeg ─────────────────────────────────────────────────────────

func needFFmpeg(t *testing.T) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("no ffmpeg")
	}
	return ffmpeg
}

// part is a stretch of a synthetic video.
type part struct {
	video, audio string
	dur          float64
}

const (
	vScene   = "testsrc2=s=320x180:r=10"
	vBlack   = "color=c=black:s=320x180:r=10"
	aSilence = "anullsrc=r=44100:cl=stereo"
	aTheme   = "aevalsrc=exprs='0.5*sin(2*PI*t*(330+110*floor(mod(t*3\\,7))))+0.3*sin(2*PI*t*(660+55*floor(mod(t*5\\,4))))':s=44100"
	aEnding  = "aevalsrc=exprs='0.4*sin(2*PI*t*(220+40*floor(mod(t*4\\,9))))+0.3*sin(2*PI*t*(880-60*floor(mod(t*2\\,5))))':s=44100"
)

// vCredits is black with lines of thin white "text".
func vCredits() string {
	var b strings.Builder
	b.WriteString(vBlack)
	for y := 20; y < 170; y += 12 {
		fmt.Fprintf(&b, ",drawbox=x=110:y=%d:w=100:h=2:color=white:t=fill", y)
	}
	return b.String()
}

func aNoise(seed int) string {
	return fmt.Sprintf("anoisesrc=c=pink:seed=%d:a=0.35", seed)
}

func makeVideo(t *testing.T, ffmpeg, path string, parts []part) {
	t.Helper()
	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	var graph strings.Builder
	for i, p := range parts {
		args = append(args, "-f", "lavfi", "-t", fmt.Sprint(p.dur), "-i", p.video+",format=yuv420p",
			"-f", "lavfi", "-t", fmt.Sprint(p.dur), "-i", p.audio+",aformat=sample_rates=44100:channel_layouts=stereo")
		fmt.Fprintf(&graph, "[%d:v][%d:a]", 2*i, 2*i+1)
	}
	fmt.Fprintf(&graph, "concat=n=%d:v=1:a=1[v][a]", len(parts))
	args = append(args, "-filter_complex", graph.String(), "-map", "[v]", "-map", "[a]",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "20", "-c:a", "aac", path)
	if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

// episodeParts: a cold open, a black second, the 30-second theme, a black
// second, the story, 25 seconds of credits with their own music, and
// either the end or a scene after the credits. 300 s in all.
func episodeParts(cold float64, seed int, sceneAfter float64) []part {
	after := []part{{vBlack, aSilence, 2}}
	if sceneAfter > 0 {
		after = []part{{vScene, aNoise(seed + 50), sceneAfter}}
	}
	tail := after[0].dur
	body := 300 - (cold + 1 + 30 + 1) - 25 - tail
	return append([]part{
		{vScene, aNoise(seed), cold},
		{vBlack, aSilence, 1},
		{vScene, aTheme, 30},
		{vBlack, aSilence, 1},
		{vScene, aNoise(seed + 20), body},
		{vCredits(), aEnding, 25},
	}, after...)
}

type testDB struct {
	store db.Store
	lib   *domain.Library
}

func newTestDB(t *testing.T, dir string) *testDB {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(dir, "m.db"))
	must(t, err)
	t.Cleanup(func() { store.Close() })
	must(t, store.Migrate(ctx))
	now := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "TV", Kind: domain.LibraryShows, Paths: []string{dir}, CreatedAt: now, UpdatedAt: now}
	must(t, store.Libraries().Insert(ctx, lib))
	return &testDB{store, lib}
}

func (x *testDB) item(t *testing.T, it *domain.Item) *domain.Item {
	now := db.Now()
	it.ID, it.LibraryID, it.AddedAt, it.UpdatedAt = db.NewID(), x.lib.ID, now, now
	if it.SortTitle == "" {
		it.SortTitle = strings.ToLower(it.Title)
	}
	must(t, x.store.Items().Insert(context.Background(), it))
	return it
}

// video adds a version with one file and returns the version id.
func (x *testDB) video(t *testing.T, it *domain.Item, path string, durMs int64) string {
	ctx, now := context.Background(), db.Now()
	st, err := os.Stat(path)
	must(t, err)
	v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: "v", DurationMs: &durMs, CreatedAt: now}
	must(t, x.store.Media().InsertVersion(ctx, v))
	must(t, x.store.Media().UpdateVersionMedia(ctx, v))
	must(t, x.store.Media().InsertFile(ctx, &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: x.lib.ID, PartIndex: 1,
		Path: path, Size: st.Size(), Mtime: st.ModTime(), ContentHash: path, CreatedAt: now, UpdatedAt: now}))
	return v.ID
}

func ptr(i int) *int { return &i }

// countingGate runs everything and counts how often it was asked.
type countingGate struct{ n atomic.Int32 }

func (g *countingGate) Do(ctx context.Context, fn func(context.Context) error) error {
	g.n.Add(1)
	return fn(ctx)
}
func (g *countingGate) Workers() int { return 4 }
func (g *countingGate) Threads() int { return 0 }
func (g *countingGate) HW() bool     { return false }

// TestDetectSeason builds a show whose episodes share an opening (after
// cold opens of different lengths) and credits music (one with a scene
// after the credits), plus a second season of one episode, and expects
// every intro and the credits found, accurately, and analysis to be
// incremental.
func TestDetectSeason(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	ctx := context.Background()
	if !Available(ctx, ffmpeg) {
		t.Skip("FFmpeg without Chromaprint")
	}
	dir := t.TempDir()
	x := newTestDB(t, dir)
	show := x.item(t, &domain.Item{Kind: domain.ItemShow, GroupKey: "s", Title: "S"})
	s1 := x.item(t, &domain.Item{Kind: domain.ItemSeason, ParentID: show.ID, ShowID: show.ID, GroupKey: "s:1", Title: "Season 1", IndexNumber: ptr(1)})
	s2 := x.item(t, &domain.Item{Kind: domain.ItemSeason, ParentID: show.ID, ShowID: show.ID, GroupKey: "s:2", Title: "Season 2", IndexNumber: ptr(2)})

	type ep struct {
		season     *domain.Item
		n          int
		cold, post float64
		version    string
		item       *domain.Item
	}
	eps := []*ep{
		{season: s1, n: 1, cold: 10}, {season: s1, n: 2, cold: 35, post: 15}, {season: s1, n: 3, cold: 4},
		{season: s2, n: 1, cold: 22},
	}
	for i, e := range eps {
		path := filepath.Join(dir, fmt.Sprintf("s%se%d.mkv", e.season.GroupKey[2:], e.n))
		makeVideo(t, ffmpeg, path, episodeParts(e.cold, 100+10*i, e.post))
		e.item = x.item(t, &domain.Item{Kind: domain.ItemEpisode, ParentID: e.season.ID, ShowID: show.ID,
			GroupKey: fmt.Sprintf("%s:%d", e.season.GroupKey, e.n), Title: fmt.Sprintf("E%d", e.n),
			IndexNumber: ptr(e.n), ParentIndexNumber: e.season.IndexNumber})
		e.version = x.video(t, e.item, path, 300_000)
	}

	det := &Detector{FFmpeg: ffmpeg, CacheDir: dir, Store: x.store}
	g := &countingGate{}
	o := Options{Gate: g}
	for _, s := range []*domain.Item{s1, s2} {
		if _, err := det.AnalyseSeason(ctx, s.ID, o); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range eps {
		ms, err := x.store.Playback().Markers(ctx, e.version)
		must(t, err)
		got := map[string]*domain.Marker{}
		for _, m := range ms {
			got[m.Kind] = m
		}
		intro := got[domain.MarkerIntro]
		if intro == nil {
			t.Fatalf("episode %d: no intro in %+v", i+1, ms)
		}
		// The theme plays from cold+1 to cold+31; a black second follows,
		// and skipping lands where the story starts.
		start, end := float64(intro.StartMs)/1000, float64(intro.EndMs)/1000
		if start < e.cold-0.6 || start > e.cold+2.5 || end < e.cold+30.5 || end > e.cold+32.6 {
			t.Errorf("episode %d: intro %.2f–%.2f s, want about %.0f–%.0f s (%s %.2f)", i+1, start, end, e.cold+1, e.cold+32, intro.Detail, intro.Confidence)
		}
		wantDetail := "season"
		if e.season == s2 {
			wantDetail = "show" // a season of one: compared with the other season
		}
		if intro.Detail != wantDetail || intro.Source != domain.MarkerDetected || intro.Confidence < 0.5 {
			t.Errorf("episode %d: intro %+v", i+1, intro)
		}
		credits := got[domain.MarkerCredits]
		if credits == nil {
			t.Fatalf("episode %d: no credits in %+v", i+1, ms)
		}
		tail := 2.0
		if e.post > 0 {
			tail = e.post
		}
		cs, ce := float64(credits.StartMs)/1000, float64(credits.EndMs)/1000
		t.Logf("episode %d: intro %.2f–%.2f (%s %.2f), credits %.2f–%.2f (%.2f)", i+1, start, end, intro.Detail, intro.Confidence,
			cs, ce, credits.Confidence)
		wantEnd := 300.0
		if e.post > 0 {
			wantEnd = 300 - e.post // up to the scene after the credits
		}
		if cs < 300-tail-25-1.5 || cs > 300-tail-25+2.5 || ce < wantEnd-1.5 || ce > wantEnd+1.5 {
			t.Errorf("episode %d: credits %.2f–%.2f s, want about %.0f–%.0f s (%s)", i+1, cs, ce, 300-tail-25, wantEnd, credits.Detail)
		}
		a, err := x.store.Playback().SegmentAnalysis(ctx, e.version)
		must(t, err)
		if a.Result != "credits,intro" {
			t.Errorf("episode %d: analysis %+v", i+1, a)
		}
	}
	if g.n.Load() == 0 {
		t.Fatal("work did not go through the gate")
	}

	// Nothing changed: nothing is decoded (FFmpeg is not even needed).
	det2 := &Detector{FFmpeg: "/nonexistent", CacheDir: dir, Store: x.store}
	if n, err := det2.AnalyseSeason(ctx, s1.ID, o); err != nil || n != 0 {
		t.Fatalf("unchanged season analysed: %d %v", n, err)
	}
	// Forced, the fingerprints come from the cache: the same result
	// without decoding audio again.
	if n, err := det.AnalyseSeason(ctx, s1.ID, Options{Gate: g, Force: true, Only: eps[0].item.ID}); err != nil || n != 1 {
		t.Fatalf("forced: %d %v", n, err)
	}

	// A manual marker is never replaced.
	must(t, x.store.Playback().SetMarker(ctx, &domain.Marker{VersionID: eps[2].version, Kind: domain.MarkerIntro,
		StartMs: 1000, EndMs: 20000, Source: domain.MarkerManual}))
	if _, err := det.AnalyseSeason(ctx, s1.ID, Options{Gate: g, Force: true}); err != nil {
		t.Fatal(err)
	}
	ms, _ := x.store.Playback().Markers(ctx, eps[2].version)
	for _, m := range ms {
		if m.Kind == domain.MarkerIntro && (m.Source != domain.MarkerManual || m.StartMs != 1000) {
			t.Fatalf("manual marker replaced: %+v", m)
		}
	}
}

// TestDetectMovieCredits: a movie whose credits (text on black) a scene
// follows; the credits are found in the picture and end where it starts.
func TestDetectMovieCredits(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	ctx := context.Background()
	dir := t.TempDir()
	x := newTestDB(t, dir)
	path := filepath.Join(dir, "movie.mkv")
	makeVideo(t, ffmpeg, path, []part{
		{vScene, aNoise(1), 160},
		{vBlack, aSilence, 2},
		{vCredits(), aNoise(2), 60},
		{vScene, aNoise(3), 18},
	})
	movie := x.item(t, &domain.Item{Kind: domain.ItemMovie, GroupKey: "m", Title: "M"})
	vid := x.video(t, movie, path, 240_000)
	det := &Detector{FFmpeg: ffmpeg, CacheDir: dir, Store: x.store}
	if n, err := det.AnalyseMovie(ctx, movie.ID, Options{FrameCredits: true}); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	ms, err := x.store.Playback().Markers(ctx, vid)
	must(t, err)
	if len(ms) != 1 || ms[0].Kind != domain.MarkerCredits || ms[0].Detail != "credits frames" {
		t.Fatalf("%+v", ms)
	}
	start, end := float64(ms[0].StartMs)/1000, float64(ms[0].EndMs)/1000
	if start < 159 || start > 161.5 || end < 221 || end > 223 {
		t.Fatalf("credits %.2f–%.2f s, want 160–222 s", start, end)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
