package playback

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/playback/markers"
)

// SegmentSettings are how intros and credits are found in the background.
type SegmentSettings struct {
	// Workers is how many files are analysed at once; 0 is automatic: half
	// the processor's threads, at most 8.
	Workers int `json:"workers"`
	// WhileWatching is what analysis does while anyone watches or listens:
	// "pause" (it stops at once and goes on when they stop) or "slow" (one
	// file at a time, on one thread).
	WhileWatching string `json:"whileWatching"`
	// From and To ("HH:MM", server time) limit analysis to those hours;
	// equal or empty is any time.
	From string `json:"from"`
	To   string `json:"to"`
	// FrameCredits finds credits in the picture: movies, and episodes whose
	// credits music differs each time.
	FrameCredits bool `json:"frameCredits"`
	// HWDecode decodes video on the graphics card where FFmpeg can.
	HWDecode bool `json:"hwDecode"`
}

// DefaultSegmentSettings are used until an admin changes them.
var DefaultSegmentSettings = SegmentSettings{WhileWatching: "pause", FrameCredits: true}

// Validate checks segment settings from an admin.
func (s SegmentSettings) Validate() error {
	if s.Workers < 0 || s.Workers > 32 {
		return errors.New("files analysed at once must be 0 (automatic) to 32")
	}
	if s.WhileWatching != "pause" && s.WhileWatching != "slow" {
		return errors.New(`while someone watches, analysis must "pause" or go "slow"`)
	}
	for _, t := range []string{s.From, s.To} {
		if _, err := clockMinutes(t); err != nil {
			return err
		}
	}
	return nil
}

// clockMinutes turns "HH:MM" into minutes after midnight; "" is -1.
func clockMinutes(s string) (int, error) {
	if s == "" {
		return -1, nil
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a time of day (HH:MM)", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// inWindow reports whether now lies within from–to (which may wrap past
// midnight); no window is always.
func inWindow(from, to string, now time.Time) bool {
	f, _ := clockMinutes(from)
	t, _ := clockMinutes(to)
	if f < 0 || t < 0 || f == t {
		return true
	}
	m := now.Hour()*60 + now.Minute()
	if f < t {
		return m >= f && m < t
	}
	return m >= f || m < t
}

// ── who is watching ─────────────────────────────────────────────────────

// Activity tracks whether anyone is watching or listening: every stream,
// progress report and HLS request touches it.
type Activity struct {
	// Quiet is how long after the last request people count as gone
	// (paused players send nothing for a while).
	Quiet time.Duration
	// Streams counts streams the server is converting.
	Streams func() int

	last    atomic.Int64 // unix nanoseconds
	mu      sync.Mutex
	started chan struct{} // closed when watching starts
	now     func() time.Time
}

func (a *Activity) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *Activity) quiet() time.Duration {
	if a.Quiet <= 0 {
		return 3 * time.Minute
	}
	return a.Quiet
}

// Touch records that someone is watching now. It is cheap: it runs on
// every media request.
func (a *Activity) Touch() {
	now := a.clock()
	prev := a.last.Swap(now.UnixNano())
	if now.Sub(time.Unix(0, prev)) < 5*time.Second {
		return // already known to be watching
	}
	a.mu.Lock()
	if a.started != nil {
		close(a.started)
		a.started = nil
	}
	a.mu.Unlock()
}

// Watching reports whether anyone watched within the quiet time, or a
// stream is being converted.
func (a *Activity) Watching() bool {
	if a.Streams != nil && a.Streams() > 0 {
		return true
	}
	last := a.last.Load()
	return last != 0 && a.clock().Sub(time.Unix(0, last)) < a.quiet()
}

// Started returns a channel closed by the next Touch after a quiet spell.
func (a *Activity) Started() <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started == nil {
		a.started = make(chan struct{})
	}
	return a.started
}

// ── the gate background analysis goes through ────────────────────────────

// segmentGate lets analysis work only when allowed, and as hard as allowed.
type segmentGate struct {
	s       *Service
	state   *atomic.Value // string, for the admin status
	waitFor time.Duration // how often a waiting gate looks again
}

func (g segmentGate) settings() SegmentSettings {
	st, err := g.s.LoadSettings(context.Background())
	if err != nil {
		return DefaultSegmentSettings
	}
	return st.Segments
}

func (g segmentGate) slowNow(st SegmentSettings) bool {
	return st.WhileWatching == "slow" && g.s.Activity.Watching()
}

func (g segmentGate) Workers() int {
	st := g.settings()
	if g.slowNow(st) {
		return 1
	}
	if st.Workers > 0 {
		return st.Workers
	}
	return autoWorkers()
}

func autoWorkers() int { return max(1, min(8, runtime.NumCPU()/2)) }

// AutoWorkers is how many files are analysed at once by default.
func AutoWorkers() int { return autoWorkers() }

func (g segmentGate) Threads() int {
	if g.slowNow(g.settings()) {
		return 1
	}
	return 0
}

func (g segmentGate) HW() bool { return g.settings().HWDecode }

// wait blocks until analysis is allowed: inside the hours, and (when it
// pauses) nobody watching.
func (g segmentGate) wait(ctx context.Context) error {
	for {
		st := g.settings()
		switch {
		case !inWindow(st.From, st.To, time.Now()):
			g.state.Store("outside_hours")
		case st.WhileWatching != "slow" && g.s.Activity.Watching():
			g.state.Store("paused")
		default:
			g.state.Store("running")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(g.waitFor):
		}
	}
}

// Do runs fn when allowed. In pause mode, watching that starts while fn
// runs cancels it; it runs again once people have stopped.
func (g segmentGate) Do(ctx context.Context, fn func(context.Context) error) error {
	for {
		if err := g.wait(ctx); err != nil {
			return err
		}
		if g.settings().WhileWatching == "slow" {
			return fn(ctx)
		}
		started := g.s.Activity.Started()
		if g.s.Activity.Watching() {
			continue
		}
		run, cancel := context.WithCancel(ctx)
		var interrupted atomic.Bool
		go func() {
			select {
			case <-started:
				interrupted.Store(true)
				cancel()
			case <-run.Done():
			}
		}()
		err := fn(run)
		cancel()
		if interrupted.Load() && ctx.Err() == nil {
			g.state.Store("paused")
			continue
		}
		return err
	}
}

// SegmentState is what background analysis is doing: "idle", "running",
// "paused" (someone is watching) or "outside_hours".
func (s *Service) SegmentState() string {
	if v, ok := s.segState.Load().(string); ok && v != "" {
		return v
	}
	return "idle"
}

func (s *Service) gate() segmentGate {
	return segmentGate{s: s, state: &s.segState, waitFor: 15 * time.Second}
}

// ── what to analyse ─────────────────────────────────────────────────────

// SegmentTarget is what one analysis job covers: a library, a title (show,
// season, episode or movie) or, with neither, every library.
type SegmentTarget struct {
	LibraryID string `json:"libraryId,omitempty"`
	ItemID    string `json:"itemId,omitempty"`
	// Force analyses again what was analysed already.
	Force bool `json:"force,omitempty"`
	// Now runs at once even while people watch (an admin's request for one
	// title); otherwise the gate decides.
	Now bool `json:"now,omitempty"`
}

func (s *Service) segmentOptions(ctx context.Context, t SegmentTarget) markers.Options {
	st, _ := s.LoadSettings(ctx)
	o := markers.Options{Force: t.Force, FrameCredits: st.Segments.FrameCredits}
	if t.Now {
		o.Gate = markers.Now{N: autoWorkers()}
	} else {
		o.Gate = s.gate()
	}
	return o
}

// AnalyseSegments analyses what a target covers and returns how many
// versions it analysed. progress gets 0…1.
func (s *Service) AnalyseSegments(ctx context.Context, t SegmentTarget, progress func(float64)) (int, error) {
	defer s.segState.Store("idle")
	o := s.segmentOptions(ctx, t)
	if t.ItemID != "" {
		return s.analyseItem(ctx, t.ItemID, o)
	}
	libs, err := s.Store.Libraries().List(ctx)
	if err != nil {
		return 0, err
	}
	var todo []*domain.Library
	for _, l := range libs {
		if t.LibraryID == "" || l.ID == t.LibraryID {
			todo = append(todo, l)
		}
	}
	total := 0
	for i, l := range todo {
		n, err := s.analyseLibrary(ctx, l.ID, o, func(f float64) {
			if progress != nil {
				progress((float64(i) + f) / float64(len(todo)))
			}
		})
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// analyseItem analyses a show (every season), a season, an episode (its
// season, that episode again) or a movie.
func (s *Service) analyseItem(ctx context.Context, id string, o markers.Options) (int, error) {
	it, err := s.Store.Items().Get(ctx, id)
	if err != nil {
		return 0, err
	}
	switch it.Kind {
	case domain.ItemShow:
		return s.analyseShow(ctx, it.ID, o)
	case domain.ItemSeason:
		return s.Markers.AnalyseSeason(ctx, it.ID, o)
	case domain.ItemEpisode:
		o.Only = it.ID
		return s.Markers.AnalyseSeason(ctx, it.ParentID, o)
	case domain.ItemMovie, domain.ItemHomeVideo:
		return s.Markers.AnalyseMovie(ctx, it.ID, o)
	}
	return 0, fmt.Errorf("%w: only shows, seasons, episodes and movies have intros and credits", db.ErrNotFound)
}

func (s *Service) analyseShow(ctx context.Context, showID string, o markers.Options) (int, error) {
	seasons, err := s.Store.Metadata().Children(ctx, showID)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, season := range seasons {
		if season.Kind != domain.ItemSeason {
			continue
		}
		n, err := s.Markers.AnalyseSeason(ctx, season.ID, o)
		total += n
		if err != nil {
			if ctx.Err() != nil {
				return total, err
			}
			s.warn("segment analysis failed", "season", season.ID, "err", err)
		}
	}
	return total, nil
}

// analyseLibrary analyses every show (by season) and movie of a library.
func (s *Service) analyseLibrary(ctx context.Context, libraryID string, o markers.Options, progress func(float64)) (int, error) {
	lib, err := s.Store.Libraries().Get(ctx, libraryID)
	if err != nil {
		return 0, err
	}
	switch lib.Kind {
	case domain.LibraryMusic, domain.LibraryBooks, domain.LibraryPhotos:
		return 0, nil
	}
	todo, err := s.segmentUnits(ctx, lib.ID)
	if err != nil {
		return 0, err
	}
	total := 0
	for i, u := range todo {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var n int
		var err error
		if u.season {
			n, err = s.Markers.AnalyseSeason(ctx, u.id, o)
		} else {
			n, err = s.Markers.AnalyseMovie(ctx, u.id, o)
		}
		total += n
		if err != nil {
			if ctx.Err() != nil {
				return total, err
			}
			s.warn("segment analysis failed", "item", u.id, "err", err)
		}
		if progress != nil {
			progress(float64(i+1) / float64(len(todo)))
		}
	}
	return total, nil
}

// segmentUnit is what one analysis covers: a season, or one movie.
type segmentUnit struct {
	id     string
	season bool
}

// segmentUnits lists a library's seasons and movies from its files: the
// listings for viewers filter by a user, and a background job has none.
func (s *Service) segmentUnits(ctx context.Context, libraryID string) ([]segmentUnit, error) {
	files, err := s.Store.Media().ListFilesByLibrary(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	var out []segmentUnit
	seen := map[string]bool{}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.MissingSince != nil || seen["v:"+f.VersionID] {
			continue
		}
		seen["v:"+f.VersionID] = true
		v, err := s.Store.Media().GetVersion(ctx, f.VersionID)
		if err != nil {
			continue // removed meanwhile
		}
		it, err := s.Store.Items().Get(ctx, v.ItemID)
		if err != nil {
			continue
		}
		u := segmentUnit{id: it.ID}
		switch it.Kind {
		case domain.ItemEpisode:
			u = segmentUnit{id: it.ParentID, season: true}
		case domain.ItemMovie, domain.ItemHomeVideo:
		default:
			continue
		}
		if u.id == "" || seen[u.id] {
			continue
		}
		seen[u.id] = true
		out = append(out, u)
	}
	return out, nil
}

func (s *Service) warn(msg string, args ...any) {
	if s.Log != nil {
		s.Log.Warn(msg, args...)
	}
}
