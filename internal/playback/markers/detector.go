package markers

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"muncher/internal/fsroot"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Gate decides when and how hard analysis may work. The playback service's
// gate pauses it while anyone watches; Now runs at once.
type Gate interface {
	// Do runs fn when work is allowed. If fn is interrupted because people
	// started watching, it is run again once they stop.
	Do(ctx context.Context, fn func(context.Context) error) error
	// Workers is how many FFmpeg runs may go at once now.
	Workers() int
	// Threads is FFmpeg's -threads per run; 0 lets FFmpeg choose.
	Threads() int
	// HW: decode video on the graphics card where FFmpeg can.
	HW() bool
}

// Now is a Gate that runs everything at once, N at a time (an admin's
// "analyse now" for one title).
type Now struct{ N int }

func (n Now) Do(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func (n Now) Workers() int                                                 { return max(1, n.N) }
func (n Now) Threads() int                                                 { return 0 }
func (n Now) HW() bool                                                     { return false }

// Options adjust one analysis.
type Options struct {
	// Force analyses again versions already analysed and unchanged.
	Force bool
	// Only limits a season's analysis to one episode (item id); the others
	// are still compared with it.
	Only string
	// FrameCredits looks for credits in the picture when the audio finds
	// none (and for movies).
	FrameCredits bool
	Gate         Gate
}

func (o Options) gate() Gate {
	if o.Gate == nil {
		return Now{N: 2}
	}
	return o.Gate
}

// Detector analyses seasons and movies and stores their markers.
type Detector struct {
	FFmpeg   string
	CacheDir string
	Store    db.Store
	Log      *slog.Logger

	once sync.Once
	fp   bool
}

// algorithm is part of each analysis' signature: a better algorithm
// analyses everything again.
const algorithm = "a2"

// Fingerprinting reports whether this FFmpeg makes Chromaprint fingerprints.
func (d *Detector) Fingerprinting(ctx context.Context) bool {
	d.once.Do(func() { d.fp = Available(ctx, d.FFmpeg) })
	return d.fp
}

// title is one version of an episode or movie being analysed.
type title struct {
	item    *domain.Item
	version *domain.Version
	file    *domain.MediaFile
	sig     string
	ep      *Episode
	manual  map[string]bool // kinds an admin set by hand: not detected again
	found   map[string]*domain.Marker
}

func (t *title) has(kind string) bool { return t.manual[kind] || t.found[kind] != nil }

// load returns the first available file of an item's first version.
func (d *Detector) load(ctx context.Context, it *domain.Item, order int) (*title, error) {
	versions, err := d.Store.Media().ListVersions(ctx, it.ID)
	if err != nil || len(versions) == 0 {
		return nil, err
	}
	v := versions[0]
	files, err := d.Store.Media().ListFilesByVersion(ctx, v.ID)
	if err != nil || len(files) == 0 || files[0].MissingSince != nil {
		return nil, err
	}
	f := files[0]
	// FFmpeg reads the file's real path, checked to lie inside its library:
	// a symlinked file must not lead the analysis outside it.
	lib, err := d.Store.Libraries().Get(ctx, f.LibraryID)
	if err != nil {
		return nil, err
	}
	fh, real, err := fsroot.OpenIn(lib.Paths, f.Path)
	if err != nil {
		return nil, nil
	}
	fh.Close()
	fc := *f
	fc.Path = real
	f = &fc
	t := &title{item: it, version: v, file: f, manual: map[string]bool{}, found: map[string]*domain.Marker{},
		sig: fmt.Sprintf("%s:%s:%d:%d", algorithm, f.ID, f.Size, f.Mtime.UnixMilli())}
	t.ep = &Episode{Key: v.ID, Order: order}
	if v.DurationMs != nil {
		t.ep.DurationMs = *v.DurationMs
	} else if f.DurationMs != nil {
		t.ep.DurationMs = *f.DurationMs
	}
	return t, nil
}

// due reports whether a title needs analysing: never analysed, changed,
// or incomplete while there are now more episodes to compare it with.
func (d *Detector) due(ctx context.Context, t *title, partners int, force bool) (bool, error) {
	if force {
		return true, nil
	}
	a, err := d.Store.Playback().SegmentAnalysis(ctx, t.version.ID)
	if errors.Is(err, db.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if a.Signature != t.sig {
		return true, nil
	}
	complete := strings.Contains(a.Result, domain.MarkerIntro) && strings.Contains(a.Result, domain.MarkerCredits)
	return !complete && partners > a.Partners, nil
}

func order(it *domain.Item) int {
	s, e := 0, 0
	if it.ParentIndexNumber != nil {
		s = *it.ParentIndexNumber
	}
	if it.IndexNumber != nil {
		e = *it.IndexNumber
	}
	return s*10000 + e
}

// episodes lists a season's episodes that have a file.
func (d *Detector) episodes(ctx context.Context, seasonID string) ([]*title, error) {
	children, err := d.Store.Metadata().Children(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	var out []*title
	for _, it := range children {
		if it.Kind != domain.ItemEpisode {
			continue
		}
		t, err := d.load(ctx, it, order(it))
		if err != nil {
			return nil, err
		}
		if t != nil {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ep.Order < out[j].ep.Order })
	return out, nil
}

// AnalyseSeason finds intros and credits of a season's new and changed
// episodes and returns how many were analysed.
func (d *Detector) AnalyseSeason(ctx context.Context, seasonID string, o Options) (int, error) {
	eps, err := d.episodes(ctx, seasonID)
	if err != nil {
		return 0, err
	}
	var targets []*title
	for _, t := range eps {
		if o.Only != "" && t.item.ID != o.Only {
			continue
		}
		due, err := d.due(ctx, t, len(eps)-1, o.Force)
		if err != nil {
			return 0, err
		}
		if due {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return 0, nil
	}
	for _, t := range targets {
		if err := d.prepare(ctx, t); err != nil {
			return 0, err
		}
	}

	needFP := false
	for _, t := range targets {
		needFP = needFP || !t.has(domain.MarkerIntro) || !t.has(domain.MarkerCredits)
	}
	if needFP && d.Fingerprinting(ctx) {
		if err := d.prints(ctx, o, eps); err != nil {
			return 0, err
		}
		partners := make([]*Episode, len(eps))
		for i, t := range eps {
			partners[i] = t.ep
		}
		for _, t := range targets {
			d.fromPrints(t, partners, "season", 1)
		}
		// Nothing in the season (a single episode, a season with another
		// opening, specials): the show's other seasons.
		var lacking []*title
		for _, t := range targets {
			if !t.has(domain.MarkerIntro) || !t.has(domain.MarkerCredits) {
				lacking = append(lacking, t)
			}
		}
		if len(lacking) > 0 {
			if err := d.showFallback(ctx, o, seasonID, lacking); err != nil {
				return 0, err
			}
		}
	}
	if o.FrameCredits {
		if err := d.frameCredits(ctx, o, targets, false); err != nil {
			return 0, err
		}
	}
	if err := d.refine(ctx, o, targets); err != nil {
		return 0, err
	}
	for _, t := range targets {
		if err := d.save(ctx, t, len(eps)-1); err != nil {
			return 0, err
		}
	}
	return len(targets), nil
}

// AnalyseMovie finds the credits of a movie (or any single video) that is
// new or changed: chapter names, else credits in the picture.
func (d *Detector) AnalyseMovie(ctx context.Context, itemID string, o Options) (int, error) {
	it, err := d.Store.Items().Get(ctx, itemID)
	if err != nil {
		return 0, err
	}
	t, err := d.load(ctx, it, 0)
	if err != nil || t == nil {
		return 0, err
	}
	if due, err := d.due(ctx, t, 0, o.Force); err != nil || !due {
		return 0, err
	}
	if err := d.prepare(ctx, t); err != nil {
		return 0, err
	}
	if o.FrameCredits {
		if err := d.frameCredits(ctx, o, []*title{t}, true); err != nil {
			return 0, err
		}
	}
	if err := d.refine(ctx, o, []*title{t}); err != nil {
		return 0, err
	}
	return 1, d.save(ctx, t, 0)
}

// prepare stores a title's chapter markers and notes what is already
// known: chapter and manual markers are not detected again.
func (d *Detector) prepare(ctx context.Context, t *title) error {
	existing, err := d.Store.Playback().Markers(ctx, t.version.ID)
	if err != nil {
		return err
	}
	for _, m := range existing {
		if m.Source == domain.MarkerManual {
			t.manual[m.Kind] = true
		}
	}
	chapters, err := d.Store.Media().ListChapters(ctx, t.file.ID)
	if err != nil {
		return err
	}
	ms := FromChapters(chapters, t.ep.DurationMs)
	if err := d.Store.Playback().DeleteMarkers(ctx, t.version.ID, domain.MarkerFromChapter); err != nil {
		return err
	}
	for i := range ms {
		ms[i].VersionID = t.version.ID
		if err := d.Store.Playback().SetMarker(ctx, &ms[i]); err != nil {
			return err
		}
		t.found[ms[i].Kind] = &ms[i]
	}
	return nil
}

// fromPrints adds what comparing a title with partners finds.
func (d *Detector) fromPrints(t *title, partners []*Episode, detail string, weight float64) {
	if !t.has(domain.MarkerIntro) {
		if sp, ok := SharedIntro(t.ep, partners); ok {
			t.found[domain.MarkerIntro] = &domain.Marker{Kind: domain.MarkerIntro, StartMs: sp.StartMs, EndMs: sp.EndMs,
				Source: domain.MarkerDetected, Confidence: round2(sp.Confidence * weight), Detail: detail}
		}
	}
	if !t.has(domain.MarkerCredits) {
		if sp, ok := SharedCredits(t.ep, partners); ok {
			t.found[domain.MarkerCredits] = &domain.Marker{Kind: domain.MarkerCredits, StartMs: sp.StartMs, EndMs: sp.EndMs,
				Source: domain.MarkerDetected, Confidence: round2(sp.Confidence * weight), Detail: detail}
		}
	}
}

// showFallback compares titles with the nearest episodes of the show's
// other seasons.
func (d *Detector) showFallback(ctx context.Context, o Options, seasonID string, lacking []*title) error {
	season, err := d.Store.Items().Get(ctx, seasonID)
	if err != nil {
		return err
	}
	showID := season.ShowID
	if showID == "" {
		showID = season.ParentID
	}
	if showID == "" {
		return nil
	}
	seasons, err := d.Store.Metadata().Children(ctx, showID)
	if err != nil {
		return err
	}
	var others []*title
	for _, s := range seasons {
		if s.ID == seasonID || s.Kind != domain.ItemSeason {
			continue
		}
		eps, err := d.episodes(ctx, s.ID)
		if err != nil {
			return err
		}
		others = append(others, eps...)
	}
	if len(others) == 0 {
		return nil
	}
	// The nearest few to any title lacking something.
	want := map[*title]bool{}
	for _, t := range lacking {
		sort.SliceStable(others, func(i, j int) bool {
			return abs(others[i].ep.Order-t.ep.Order) < abs(others[j].ep.Order-t.ep.Order)
		})
		for _, x := range others[:min(len(others), maxPartners)] {
			want[x] = true
		}
	}
	var pick []*title
	for x := range want {
		pick = append(pick, x)
	}
	if err := d.prints(ctx, o, pick); err != nil {
		return err
	}
	partners := make([]*Episode, len(pick))
	for i, x := range pick {
		partners[i] = x.ep
	}
	for _, t := range lacking {
		d.fromPrints(t, partners, "show", 0.9)
	}
	return nil
}

// frameCredits looks for credits in the picture of titles still without.
func (d *Detector) frameCredits(ctx context.Context, o Options, ts []*title, movie bool) error {
	var todo []*title
	for _, t := range ts {
		if !t.has(domain.MarkerCredits) && t.ep.DurationMs >= 120_000 {
			todo = append(todo, t)
		}
	}
	g := o.gate()
	return d.each(ctx, g, len(todo), func(ctx context.Context, i int) error {
		t := todo[i]
		dur := float64(t.ep.DurationMs) / 1000
		tail, minLen := clampf(dur*0.25, 180, 480), 20.0
		if movie {
			tail, minLen = clampf(dur*0.2, 360, 900), 45
		}
		tail = min(tail, dur)
		samples, err := ScanFrames(ctx, d.FFmpeg, t.file.Path, dur-tail, tail, true, 0, g.HW(), g.Threads())
		if err != nil && g.HW() && ctx.Err() == nil {
			samples, err = ScanFrames(ctx, d.FFmpeg, t.file.Path, dur-tail, tail, true, 0, false, g.Threads())
		}
		if err != nil {
			return d.warn(ctx, "credits frames", t, err)
		}
		// Sparse keyframes (long GOPs): every second frame instead.
		if len(samples) < int(tail/15) {
			if samples, err = ScanFrames(ctx, d.FFmpeg, t.file.Path, dur-tail, tail, false, 0.5, g.HW(), g.Threads()); err != nil {
				return d.warn(ctx, "credits frames", t, err)
			}
		}
		start, end, ok := CreditsRun(samples, minLen)
		if !ok {
			return nil
		}
		// Sharpen the edges with every frame around them.
		if fine, err := ScanFrames(ctx, d.FFmpeg, t.file.Path, start-12, 16, false, 4, false, g.Threads()); err == nil {
			if s, ok := RunStart(fine); ok {
				start = s
			}
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		if dur-end < endSlackMs/1000 {
			end = dur
		} else if fine, err := ScanFrames(ctx, d.FFmpeg, t.file.Path, end-4, 16, false, 4, false, g.Threads()); err == nil {
			if e, ok := RunEnd(fine); ok {
				end = e
			}
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		if end-start < minLen/2 {
			return nil
		}
		conf := 0.7
		if movie {
			conf = 0.75
		}
		t.found[domain.MarkerCredits] = &domain.Marker{Kind: domain.MarkerCredits, StartMs: int64(start * 1000),
			EndMs: int64(end * 1000), Source: domain.MarkerDetected, Confidence: conf, Detail: "credits frames"}
		return nil
	})
}

// refine moves detected edges to the nearest cut (black picture, else
// silence) a second or two away.
func (d *Detector) refine(ctx context.Context, o Options, ts []*title) error {
	type job struct {
		t      *title
		m      *domain.Marker
		atEnd  bool
		second float64
	}
	var jobs []job
	for _, t := range ts {
		for _, m := range t.found {
			if m.Source != domain.MarkerDetected || m.Detail == "credits frames" {
				continue // frame credits are exact already
			}
			jobs = append(jobs, job{t: t, m: m, second: float64(m.StartMs) / 1000})
			if m.EndMs < t.ep.DurationMs-1000 {
				jobs = append(jobs, job{t: t, m: m, atEnd: true, second: float64(m.EndMs) / 1000})
			}
		}
	}
	var mu sync.Mutex
	g := o.gate()
	return d.each(ctx, g, len(jobs), func(ctx context.Context, i int) error {
		j := jobs[i]
		black, silence, err := Edges(ctx, d.FFmpeg, j.t.file.Path, j.second-3, 6, g.Threads())
		if err != nil {
			return d.warn(ctx, "edges", j.t, err)
		}
		mu.Lock()
		defer mu.Unlock()
		if j.atEnd {
			if v, ok := SnapEnd(j.second, black, silence, 2.5); ok && int64(v*1000) > j.m.StartMs+MinSeconds*1000/2 {
				j.m.EndMs = int64(v * 1000)
				j.m.Confidence = min(0.98, round2(j.m.Confidence+0.05))
			}
		} else if v, ok := SnapStart(j.second, black, silence, 2.5); ok && int64(v*1000) < j.m.EndMs-MinSeconds*1000/2 {
			j.m.StartMs = max(0, int64(v*1000))
		}
		return nil
	})
}

// save replaces a title's detected markers and records the analysis.
func (d *Detector) save(ctx context.Context, t *title, partners int) error {
	pb := d.Store.Playback()
	if err := pb.DeleteMarkers(ctx, t.version.ID, domain.MarkerDetected); err != nil {
		return err
	}
	var kinds []string
	for kind, m := range t.found {
		kinds = append(kinds, kind)
		if m.Source != domain.MarkerDetected {
			continue
		}
		m.VersionID = t.version.ID
		if t.ep.DurationMs > 0 {
			m.EndMs = min(m.EndMs, t.ep.DurationMs)
		}
		if m.EndMs <= m.StartMs {
			continue
		}
		if err := pb.SetMarker(ctx, m); err != nil {
			return err
		}
	}
	for kind := range t.manual {
		if t.found[kind] == nil {
			kinds = append(kinds, kind)
		}
	}
	sort.Strings(kinds)
	result := strings.Join(kinds, ",")
	if result == "" {
		result = "none"
	}
	return pb.SetSegmentAnalysis(ctx, &domain.SegmentAnalysis{VersionID: t.version.ID, Signature: t.sig,
		Partners: partners, Result: result})
}

// each runs fn for 0…n-1, as many at once as the gate allows, each through
// the gate. Failures of one title are logged by fn; only the context ends
// it early.
func (d *Detector) each(ctx context.Context, g Gate, n int, fn func(context.Context, int) error) error {
	done := make(chan struct{}, n)
	running := 0
	for i := 0; i < n && ctx.Err() == nil; i++ {
		for running >= max(1, g.Workers()) && ctx.Err() == nil {
			select {
			case <-done:
				running--
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			break
		}
		running++
		go func(i int) {
			defer func() { done <- struct{}{} }()
			_ = g.Do(ctx, func(ctx context.Context) error { return fn(ctx, i) })
		}(i)
	}
	for ; running > 0; running-- {
		<-done
	}
	return ctx.Err()
}

// warn logs a title's failure; it does not stop the others.
func (d *Detector) warn(ctx context.Context, what string, t *title, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d.Log != nil {
		d.Log.Warn("segment analysis: "+what+" failed", "item", t.item.ID, "file", t.file.Path, "err", err)
	}
	return nil
}

// ── fingerprints, cached per file ───────────────────────────────────────

// Windows: intros are looked for in the first quarter (5 to 15 minutes),
// credits in the last quarter (3 to 10 minutes); in short videos, never
// more than half the video, so the two do not meet.
func windows(durMs int64) (head, tail int) {
	dur := float64(durMs) / 1000
	if dur <= 0 {
		return 600, 0
	}
	head = int(min(clampf(dur*0.25, 300, 900), dur/2))
	if dur >= 240 {
		tail = int(min(clampf(dur*0.25, 180, 600), dur*0.4))
	}
	return head, tail
}

func clampf(v, lo, hi float64) float64 { return max(lo, min(hi, v)) }

// prints makes sure each title has fingerprints: from the cache, else
// made (through the gate, in parallel).
func (d *Detector) prints(ctx context.Context, o Options, ts []*title) error {
	var todo []*title
	for _, t := range ts {
		if t.ep.Prints != nil {
			continue
		}
		if p := d.cached(t); p != nil {
			t.ep.Prints = p
			continue
		}
		todo = append(todo, t)
	}
	g := o.gate()
	return d.each(ctx, g, len(todo), func(ctx context.Context, i int) error {
		t := todo[i]
		head, tail := windows(t.ep.DurationMs)
		p := &Prints{}
		var err error
		if p.Head, err = Fingerprint(ctx, d.FFmpeg, t.file.Path, head, false, g.Threads()); err != nil {
			return d.warn(ctx, "fingerprint", t, err)
		}
		if tail > 0 {
			if p.Tail, err = Fingerprint(ctx, d.FFmpeg, t.file.Path, tail, true, g.Threads()); err != nil {
				return d.warn(ctx, "fingerprint", t, err)
			}
			p.TailStartMs = t.ep.DurationMs - int64(tail)*1000
		}
		t.ep.Prints = p
		d.store(t, p)
		return nil
	})
}

const printsMagic = "MFP2"

func (d *Detector) printsPath(t *title) string {
	return filepath.Join(d.CacheDir, "segments", "prints", t.file.ID+".bin")
}

type printsHeader struct {
	Size, MtimeMs, DurMs, TailStartMs int64
	NHead, NTail                      uint32
}

func (d *Detector) cached(t *title) *Prints {
	raw, err := os.ReadFile(d.printsPath(t))
	if err != nil || len(raw) < 4 || string(raw[:4]) != printsMagic {
		return nil
	}
	r := bytes.NewReader(raw[4:])
	var h printsHeader
	if binary.Read(r, binary.LittleEndian, &h) != nil || h.Size != t.file.Size || h.MtimeMs != t.file.Mtime.UnixMilli() ||
		h.DurMs != t.ep.DurationMs || int(h.NHead+h.NTail)*4 != r.Len() {
		return nil
	}
	p := &Prints{Head: make([]uint32, h.NHead), Tail: make([]uint32, h.NTail), TailStartMs: h.TailStartMs}
	if binary.Read(r, binary.LittleEndian, p.Head) != nil || binary.Read(r, binary.LittleEndian, p.Tail) != nil {
		return nil
	}
	return p
}

func (d *Detector) store(t *title, p *Prints) {
	var b bytes.Buffer
	b.WriteString(printsMagic)
	h := printsHeader{Size: t.file.Size, MtimeMs: t.file.Mtime.UnixMilli(), DurMs: t.ep.DurationMs, TailStartMs: p.TailStartMs,
		NHead: uint32(len(p.Head)), NTail: uint32(len(p.Tail))}
	_ = binary.Write(&b, binary.LittleEndian, h)
	_ = binary.Write(&b, binary.LittleEndian, p.Head)
	_ = binary.Write(&b, binary.LittleEndian, p.Tail)
	path := d.printsPath(t)
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b.Bytes(), 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// Forget removes a file's cached fingerprints.
func (d *Detector) Forget(fileID string) {
	_ = os.Remove(filepath.Join(d.CacheDir, "segments", "prints", fileID+".bin"))
}
