package recommend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
)

// How fresh things are kept.
const (
	// indexMaxAge: the catalogue index is rebuilt at least this often, and
	// after library changes once they have been quiet for rebuildQuiet (or
	// have gone on for rebuildLongest).
	indexMaxAge    = 6 * time.Hour
	rebuildQuiet   = 5 * time.Second
	rebuildLongest = 5 * time.Minute
	// socialMaxAge: everyone's watching (popularity, co-watching).
	socialMaxAge = 5 * time.Minute
	// A person's rows are kept while their watching is unchanged, up to resultMaxAge.
	resultMaxAge = 30 * time.Minute
	// Which titles a person may see is read again after visibleMaxAge.
	visibleMaxAge = 5 * time.Minute
)

// ErrNotRecommendable is returned for feedback on anything but a movie or show.
var ErrNotRecommendable = errors.New("only movies and shows are recommended")

// Engine serves recommendations. The catalogue index and everyone's watching
// are built in the background and shared; each person's rows are computed
// on request and cached until their watching changes.
type Engine struct {
	store db.Store
	log   *slog.Logger
	now   func() time.Time
	ctx   context.Context // for builds that outlive a request

	idx     atomic.Pointer[index]
	soc     atomic.Pointer[social]
	seq     atomic.Uint64
	buildMu sync.Mutex
	socMu   sync.Mutex

	dirty      atomic.Bool
	dirtySince atomic.Int64
	lastChange atomic.Int64

	mu    sync.Mutex
	users map[string]*userState
}

type userState struct {
	key      string
	at       time.Time
	prof     *profile
	rows     []Row
	visSeq   uint64
	visAt    time.Time
	visible  []bool
	visError error
}

// New returns an engine; call Start to keep it fresh in the background.
func New(store db.Store, log *slog.Logger) *Engine {
	if log == nil {
		log = slog.Default()
	}
	return &Engine{store: store, log: log, now: func() time.Time { return time.Now().UTC() },
		ctx: context.Background(), users: map[string]*userState{}}
}

// Start builds the index soon after startup and rebuilds it after library
// changes and every few hours, until ctx ends.
func (e *Engine) Start(ctx context.Context, bus *events.Bus) {
	e.ctx = ctx
	var sub *events.Sub
	if bus != nil {
		sub = bus.Subscribe(64)
	}
	go func() {
		if sub != nil {
			defer sub.Close()
		}
		var c <-chan events.Event
		if sub != nil {
			c = sub.C
		}
		first := time.NewTimer(10 * time.Second)
		defer first.Stop()
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-c:
				if !ok {
					return
				}
				if ev.Type == "library.updated" || ev.Type == "item.updated" || sub.TakeDropped() {
					e.Changed()
				}
			case <-first.C:
				if e.idx.Load() == nil {
					e.rebuild(ctx)
				}
			case <-tick.C:
				now := e.now()
				if e.dirty.Load() && (now.Sub(time.UnixMilli(e.lastChange.Load())) >= rebuildQuiet ||
					now.Sub(time.UnixMilli(e.dirtySince.Load())) >= rebuildLongest) {
					e.rebuild(ctx)
				} else if ix := e.idx.Load(); ix != nil && now.Sub(ix.built) >= indexMaxAge {
					e.rebuild(ctx)
				}
			}
		}
	}()
}

// Changed marks the catalogue changed; the index is rebuilt once changes stop.
func (e *Engine) Changed() {
	now := e.now().UnixMilli()
	if !e.dirty.Swap(true) {
		e.dirtySince.Store(now)
	}
	e.lastChange.Store(now)
}

// rebuild reads the catalogue and everyone's watching and swaps in a new
// index. Concurrent calls wait for one build.
func (e *Engine) rebuild(ctx context.Context) (*index, *social, error) {
	asked := e.now()
	e.buildMu.Lock()
	defer e.buildMu.Unlock()
	if ix := e.idx.Load(); ix != nil && !ix.built.Before(asked) && !e.dirty.Load() {
		return ix, e.soc.Load(), nil // built while we waited
	}
	e.dirty.Store(false)
	start := time.Now()
	cat, err := e.store.Recommend().Catalog(ctx)
	if err != nil {
		e.dirty.Store(true)
		return nil, nil, fmt.Errorf("read the catalogue: %w", err)
	}
	ix := buildIndex(cat, e.now(), e.seq.Add(1))
	soc, err := e.buildSocial(ctx, ix)
	if err != nil {
		return nil, nil, err
	}
	e.idx.Store(ix)
	e.soc.Store(soc)
	e.log.Debug("recommendation index built", "titles", ix.n(), "features", len(ix.feats), "took", time.Since(start))
	return ix, soc, nil
}

func (e *Engine) buildSocial(ctx context.Context, ix *index) (*social, error) {
	rows, err := e.store.Recommend().Watching(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("read watching: %w", err)
	}
	ratings, err := e.store.Recommend().Ratings(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("read ratings: %w", err)
	}
	return buildSocialWith(ix, rows, ratings, e.now()), nil
}

// current returns the index and social data, building them if there are
// none yet and refreshing stale social data.
func (e *Engine) current(ctx context.Context) (*index, *social, error) {
	ix := e.idx.Load()
	if ix == nil {
		return e.rebuild(ctx)
	}
	soc := e.soc.Load()
	if soc == nil || soc.seq != ix.seq || e.now().Sub(soc.built) >= socialMaxAge {
		if e.socMu.TryLock() {
			fresh, err := func() (*social, error) {
				defer e.socMu.Unlock()
				s, err := e.buildSocial(ctx, ix)
				if err == nil && e.idx.Load() == ix {
					e.soc.Store(s)
				}
				return s, err
			}()
			if err != nil {
				e.log.Warn("recommendations: reading watching", "err", err)
			} else {
				soc = fresh
			}
		}
	}
	return ix, soc, nil
}

// state returns a person's profile and cached rows, recomputing the profile
// when their watching or feedback changed.
func (e *Engine) state(ctx context.Context, userID string, ix *index, soc *social) (*userState, error) {
	rows, err := e.store.Recommend().Watching(ctx, userID)
	if err != nil {
		return nil, err
	}
	fb, err := e.store.Recommend().Feedback(ctx, userID)
	if err != nil {
		return nil, err
	}
	allRated, err := e.store.Recommend().Ratings(ctx, userID)
	if err != nil {
		return nil, err
	}
	// Only titles in the index (movies and shows) steer recommendations; a
	// thumb on an episode or a song is the person's own and changes nothing
	// here, not even the cache key.
	rated := allRated[:0:0]
	for _, r := range allRated {
		if _, ok := ix.pos[r.ItemID]; ok {
			rated = append(rated, r)
		}
	}
	var latest, fbLatest int64
	for _, r := range rows {
		latest = max(latest, r.UpdatedAt.UnixMilli())
	}
	for _, f := range fb {
		fbLatest = max(fbLatest, f.At.UnixMilli())
	}
	socAt := int64(0)
	if soc != nil {
		socAt = soc.built.UnixMilli()
	}
	var ratedLatest int64
	for _, r := range rated {
		ratedLatest = max(ratedLatest, r.At.UnixMilli())
	}
	key := fmt.Sprintf("%d/%d/%d/%d/%d/%d/%d/%d", ix.seq, socAt, len(rows), latest, len(fb), fbLatest, len(rated), ratedLatest)

	now := e.now()
	e.mu.Lock()
	st := e.users[userID]
	if st == nil {
		st = &userState{}
		e.users[userID] = st
	}
	if st.key == key && now.Sub(st.at) < resultMaxAge && st.prof != nil {
		e.mu.Unlock()
		return st, nil
	}
	e.mu.Unlock()

	dismissed := map[int32]bool{}
	for _, f := range fb {
		if i, ok := ix.pos[f.ItemID]; ok && f.Feedback == domain.FeedbackNotInterested {
			dismissed[i] = true
		}
	}
	th := thumbsOf(ix, rated)
	for i, t := range th {
		if t.v < 0 {
			dismissed[i] = true // a thumbs down counts like "not interested"
		}
	}
	prof := buildProfile(ix, engagementsWith(ix, rows, th, now), dismissed)
	e.mu.Lock()
	defer e.mu.Unlock()
	st.key, st.at, st.prof, st.rows = key, now, prof, nil
	return st, nil
}

// visible reports which indexed titles the person may see (their libraries
// and age limit).
func (e *Engine) visible(ctx context.Context, userID string, ix *index, st *userState) (func(int32) bool, error) {
	now := e.now()
	e.mu.Lock()
	if st.visible != nil && st.visSeq == ix.seq && now.Sub(st.visAt) < visibleMaxAge {
		v := st.visible
		e.mu.Unlock()
		return func(i int32) bool { return v[i] }, nil
	}
	e.mu.Unlock()
	ids, _, err := e.store.Items().Query(ctx, domain.ItemQuery{UserID: userID, TopLevel: true,
		Kinds: []domain.ItemKind{domain.ItemMovie, domain.ItemShow}})
	if err != nil {
		return nil, err
	}
	v := make([]bool, ix.n())
	for _, id := range ids {
		if i, ok := ix.pos[id]; ok {
			v[i] = true
		}
	}
	e.mu.Lock()
	st.visible, st.visSeq, st.visAt = v, ix.seq, now
	e.mu.Unlock()
	return func(i int32) bool { return v[i] }, nil
}

// Home returns a person's home rows: recommended for them, because they
// watched one title or another, and their favourite genre.
func (e *Engine) Home(ctx context.Context, userID string) ([]Row, error) {
	ix, soc, err := e.current(ctx)
	if err != nil {
		return nil, err
	}
	st, err := e.state(ctx, userID, ix, soc)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	rows := st.rows
	e.mu.Unlock()
	if rows != nil {
		return rows, nil
	}
	vis, err := e.visible(ctx, userID, ix, st)
	if err != nil {
		return nil, err
	}
	r := &ranker{ix: ix, soc: soc, prof: st.prof, user: userID, now: e.now(), visible: vis}
	rows = r.home()
	e.mu.Lock()
	if st.prof == r.prof {
		st.rows = rows
	}
	e.mu.Unlock()
	return rows, nil
}

// Similar returns titles like the movie or show itemID ("More like this").
// Anything else, or a title not in the index yet, has none.
func (e *Engine) Similar(ctx context.Context, userID, itemID string) ([]Pick, error) {
	ix, soc, err := e.current(ctx)
	if err != nil {
		return nil, err
	}
	x, ok := ix.pos[itemID]
	if !ok {
		return []Pick{}, nil
	}
	st, err := e.state(ctx, userID, ix, soc)
	if err != nil {
		return nil, err
	}
	vis, err := e.visible(ctx, userID, ix, st)
	if err != nil {
		return nil, err
	}
	r := &ranker{ix: ix, soc: soc, prof: st.prof, user: userID, now: e.now(), visible: vis}
	return r.similar(x), nil
}

// SetNotInterested records that a person does not want a movie or show
// recommended, or takes that back.
func (e *Engine) SetNotInterested(ctx context.Context, userID string, it *domain.Item, on bool) error {
	if it.Kind != domain.ItemMovie && it.Kind != domain.ItemShow {
		return ErrNotRecommendable
	}
	var err error
	if on {
		err = e.store.Recommend().SetFeedback(ctx, userID, it.ID, domain.FeedbackNotInterested, db.Now())
	} else {
		err = e.store.Recommend().DeleteFeedback(ctx, userID, it.ID)
	}
	if err != nil {
		return err
	}
	e.mu.Lock()
	delete(e.users, userID)
	e.mu.Unlock()
	return nil
}

// SetRating records a person's thumbs on a title: 1 up, -1 down, 0 none.
// The ratings of movies and shows steer recommendations; other titles
// (episodes, songs) keep theirs for the person's own use.
func (e *Engine) SetRating(ctx context.Context, userID, itemID string, rating int) error {
	if err := e.store.Recommend().SetRating(ctx, userID, itemID, min(max(rating, -1), 1), db.Now()); err != nil {
		return err
	}
	e.mu.Lock()
	delete(e.users, userID)
	e.mu.Unlock()
	return nil
}

// Forget drops what the engine keeps about a person, after their watch state
// or ratings changed behind its back (an import), and marks the catalogue
// changed so the shared signals are rebuilt too.
func (e *Engine) Forget(userID string) {
	e.mu.Lock()
	delete(e.users, userID)
	e.mu.Unlock()
	e.Changed()
}

// Rating returns a person's thumbs on a title, 0 when none.
func (e *Engine) Rating(ctx context.Context, userID, itemID string) (int, error) {
	return e.store.Recommend().Rating(ctx, userID, itemID)
}

// NotInterested reports whether a person said they are not interested in a title.
func (e *Engine) NotInterested(ctx context.Context, userID, itemID string) (bool, error) {
	fb, err := e.store.Recommend().Feedback(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, f := range fb {
		if f.ItemID == itemID && f.Feedback == domain.FeedbackNotInterested {
			return true, nil
		}
	}
	return false, nil
}
