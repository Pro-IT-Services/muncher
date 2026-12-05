package recommend

import (
	"math"
	"sort"
	"time"

	"muncher/internal/domain"
)

// Engagement rules. Implicit feedback only: nobody rates titles, so how a
// title was watched stands in for whether it was liked.
const (
	day = 24 * time.Hour
	// halfLife: taste fades, but slowly; old favourites keep a floor.
	halfLife    = 120 * day
	recentFloor = 0.3
	// A movie stopped in its first part and not touched since was abandoned.
	abandonFrac  = 0.15
	abandonAfter = 3 * day
	// A show tried for an episode or two and left alone.
	showAbandonAfter = 30 * day
	// Episodes in one day that make a binge.
	bingeEpisodes = 3
)

// engagement is what a person's watching says about one title.
type engagement struct {
	w       float64 // signed: liked > 0, disliked < 0; decayed by age
	last    time.Time
	touched bool // watched at all: not recommended again
}

type showAcc struct {
	played, started int
	rewatches       int
	times           []time.Time
	last            time.Time
	favorite        bool
}

func recency(now, t time.Time) float64 {
	if t.IsZero() {
		return recentFloor
	}
	age := now.Sub(t)
	if age < 0 {
		age = 0
	}
	return recentFloor + (1-recentFloor)*math.Pow(0.5, float64(age)/float64(halfLife))
}

// engagements turns one person's watch rows into engagement per title.
// Titles that are not in the index (gone, or not a movie or show) are
// left out.
func engagements(ix *index, rows []domain.WatchRow, now time.Time) map[int32]engagement {
	return engagementsWith(ix, rows, nil, now)
}

// engagementsWith also counts the person's thumbs, which say outright what they
// think of a title.
func engagementsWith(ix *index, rows []domain.WatchRow, th thumbs, now time.Time) map[int32]engagement {
	out := map[int32]engagement{}
	shows := map[int32]*showAcc{}
	for _, r := range rows {
		i, ok := ix.pos[r.TopID]
		if !ok {
			continue
		}
		last := r.UpdatedAt
		if r.LastPlayedAt != nil {
			last = *r.LastPlayedAt
		}
		switch r.Kind {
		case domain.ItemMovie:
			out[i] = movieEngagement(r, last, now)
		case domain.ItemShow: // the show's own row: a favourite
			a := acc(shows, i)
			a.favorite = a.favorite || r.Favorite
		case domain.ItemEpisode:
			a := acc(shows, i)
			if r.Played {
				a.played++
				a.rewatches += max(0, r.PlayCount-1)
				if r.LastPlayedAt != nil {
					a.times = append(a.times, *r.LastPlayedAt)
				}
			}
			if r.Played || r.PositionMs > 0 || r.LastPlayedAt != nil {
				a.started++
			}
			a.favorite = a.favorite || r.Favorite
			if r.LastPlayedAt != nil && r.LastPlayedAt.After(a.last) {
				a.last = *r.LastPlayedAt
			}
		}
	}
	for i, a := range shows {
		out[i] = showEngagement(a, ix.items[i].episodes, now)
	}
	for i, t := range th {
		e := out[i]
		if t.at.After(e.last) {
			e.last = t.at
		}
		e.touched = true // said what they think: not recommended again
		if t.v > 0 {
			e.w = math.Max(e.w, 0) + thumbUpW*recency(now, t.at)
		} else {
			e.w = -thumbDownW
		}
		out[i] = e
	}
	return out
}

// Thumbs. Explicit, so they outweigh what watching suggests: a thumbs up
// counts for more than a favourite (which adds 1), a thumbs down like "not
// interested".
const (
	thumbUpW   = 1.5
	thumbDownW = 1.0
)

// thumb is a person's rating of a title and when they gave it.
type thumb struct {
	v  int // 1 or -1
	at time.Time
}

type thumbs map[int32]thumb

// thumbsOf keeps the ratings of titles in the index.
func thumbsOf(ix *index, rs []domain.ItemRating) thumbs {
	th := thumbs{}
	for _, r := range rs {
		if i, ok := ix.pos[r.ItemID]; ok && r.Rating != 0 {
			th[i] = thumb{v: min(max(r.Rating, -1), 1), at: r.At}
		}
	}
	return th
}

func acc(m map[int32]*showAcc, i int32) *showAcc {
	a := m[i]
	if a == nil {
		a = &showAcc{}
		m[i] = a
	}
	return a
}

func movieEngagement(r domain.WatchRow, last, now time.Time) engagement {
	e := engagement{last: last, touched: r.Played || r.PositionMs > 0 || r.LastPlayedAt != nil}
	frac := 0.0
	if r.RuntimeMs > 0 {
		frac = float64(r.PositionMs) / float64(r.RuntimeMs)
	} else if r.PositionMs > 20*60_000 {
		frac = 0.5
	}
	switch {
	case r.Played:
		e.w = 1 + 0.35*float64(min(max(r.PlayCount-1, 0), 3)) // re-watched: liked more
	case !e.touched:
		e.w = 0 // only a favourite
	case frac >= 0.5:
		e.w = 0.7
	case frac >= abandonFrac:
		e.w = 0.35
		if now.Sub(last) > 14*day {
			e.w = 0.1 // stalled half way
		}
	case now.Sub(last) > abandonAfter:
		e.w = -0.5 // started, gave up early
	default:
		e.w = 0.2 // just started
	}
	if r.Favorite {
		e.w = math.Max(e.w, 0) + 1
	}
	e.w *= recency(now, last)
	return e
}

func showEngagement(a *showAcc, episodes int, now time.Time) engagement {
	e := engagement{last: a.last, touched: a.started > 0}
	switch {
	case a.started == 0:
		e.w = 0 // only a favourite
	case a.played <= 2 && episodes >= 6 && now.Sub(a.last) > showAbandonAfter:
		e.w = -0.3 // tried it, did not go on
	default:
		e.w = math.Min(1.2, 0.35+0.25*math.Log1p(float64(a.played)))
		if episodes > 0 && float64(a.played) >= 0.8*float64(episodes) {
			e.w += 0.3 // saw it through
		}
		if binge(a.times) >= bingeEpisodes {
			e.w += 0.25
		}
		if a.rewatches > 0 {
			e.w += 0.2
		}
	}
	if a.favorite {
		e.w = math.Max(e.w, 0) + 1
	}
	e.w *= recency(now, a.last)
	return e
}

// binge is the most episodes finished within any 24 hours.
func binge(ts []time.Time) int {
	if len(ts) < 2 {
		return len(ts)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].Before(ts[j]) })
	best, lo := 1, 0
	for hi := range ts {
		for ts[hi].Sub(ts[lo]) > day {
			lo++
		}
		best = max(best, hi-lo+1)
	}
	return best
}

// histItem is a title in a person's history with its weight.
type histItem struct {
	item int32
	w    float64
}

// profile is a person's taste.
type profile struct {
	pos, neg  map[int32]float32 // unit-length taste and distaste over features
	hist      []histItem        // liked titles, strongest first
	strength  float64           // sum of positive engagement: how much we know
	exclude   map[int32]bool    // watched or not interested
	dismissed map[int32]bool    // not interested
	eng       map[int32]engagement
}

// Feedback weights.
const (
	popFloor   = 8.0 // recent viewers for full popularity
	cfEvidence = 1.0 // summed neighbour similarity for half confidence in them
)

const (
	notInterestedW = -1.0
	maxHist        = 80
)

func buildProfile(ix *index, eng map[int32]engagement, dismissed map[int32]bool) *profile {
	p := &profile{pos: map[int32]float32{}, neg: map[int32]float32{}, exclude: map[int32]bool{}, dismissed: dismissed, eng: eng}
	if p.dismissed == nil {
		p.dismissed = map[int32]bool{}
	}
	for i, e := range eng {
		if e.touched {
			p.exclude[i] = true
		}
	}
	add := func(m map[int32]float32, i int32, w float64) {
		for _, f := range ix.vecs[i] {
			m[f.id] += float32(w) * f.w
		}
	}
	for i := range dismissed {
		p.exclude[i] = true
		add(p.neg, i, -notInterestedW)
	}
	for i, e := range eng {
		if dismissed[i] {
			continue
		}
		switch {
		case e.w > 0:
			add(p.pos, i, e.w)
			p.strength += e.w
			p.hist = append(p.hist, histItem{i, e.w})
		case e.w < 0:
			add(p.neg, i, -e.w)
		}
	}
	unit(p.pos)
	unit(p.neg)
	sort.Slice(p.hist, func(a, b int) bool {
		if p.hist[a].w != p.hist[b].w {
			return p.hist[a].w > p.hist[b].w
		}
		return p.hist[a].item < p.hist[b].item
	})
	if len(p.hist) > maxHist {
		p.hist = p.hist[:maxHist]
	}
	return p
}

func unit(m map[int32]float32) {
	var ss float64
	for _, w := range m {
		ss += float64(w) * float64(w)
	}
	if ss == 0 {
		return
	}
	l := float32(1 / math.Sqrt(ss))
	for k := range m {
		m[k] *= l
	}
}

// social is what everyone's watching says: popularity, and who liked what.
type social struct {
	seq      uint64 // the index it was built for
	built    time.Time
	users    map[string]map[int32]float32 // person → liked title → weight
	norms    map[string]float64
	watchers [][]string // title → people who liked it
	pop      []float32  // 0–1
}

func buildSocial(ix *index, rows []domain.WatchRow, now time.Time) *social {
	return buildSocialWith(ix, rows, nil, now)
}

// buildSocialWith also counts everyone's thumbs.
func buildSocialWith(ix *index, rows []domain.WatchRow, ratings []domain.ItemRating, now time.Time) *social {
	s := &social{seq: ix.seq, built: now, users: map[string]map[int32]float32{}, norms: map[string]float64{},
		watchers: make([][]string, ix.n()), pop: make([]float32, ix.n())}
	byUser := map[string][]domain.WatchRow{}
	for _, r := range rows {
		byUser[r.UserID] = append(byUser[r.UserID], r)
	}
	ratedBy := map[string][]domain.ItemRating{}
	for _, r := range ratings {
		ratedBy[r.UserID] = append(ratedBy[r.UserID], r)
		if _, ok := byUser[r.UserID]; !ok {
			byUser[r.UserID] = nil
		}
	}
	users := make([]string, 0, len(byUser))
	for u := range byUser {
		users = append(users, u)
	}
	sort.Strings(users)
	count := make([]float64, ix.n())
	for _, u := range users {
		m := map[int32]float32{}
		var ss float64
		for i, e := range engagementsWith(ix, byUser[u], thumbsOf(ix, ratedBy[u]), now) {
			if e.w <= 0 {
				continue
			}
			w := math.Min(e.w, 2)
			m[i] = float32(w)
			ss += w * w
			s.watchers[i] = append(s.watchers[i], u)
			count[i] += recency(now, e.last)
		}
		if len(m) > 0 {
			s.users[u], s.norms[u] = m, math.Sqrt(ss)
		}
	}
	// On a server with a handful of people, one viewer does not make a
	// title popular: the scale reaches 1 at popFloor viewers at least.
	top := popFloor
	for _, c := range count {
		top = math.Max(top, c)
	}
	for i, c := range count {
		s.pop[i] = float32(math.Log1p(c) / math.Log1p(top))
	}
	return s
}

// minCrowd is how many other people must have liked a title before what
// they watch may shape or explain someone's recommendations: with fewer, a
// "people like you watched" pick would tell what one known person watched.
const minCrowd = 3

// neighbours scores titles by what people with a similar taste liked; the
// second result is how much there is to go on (0–1).
func (s *social) neighbours(user string, mine map[int32]engagement, n int) ([]float32, float64) {
	cf := make([]float32, n)
	if s == nil {
		return cf, 0
	}
	var myNorm float64
	for _, e := range mine {
		if e.w > 0 {
			w := math.Min(e.w, 2)
			myNorm += w * w
		}
	}
	if myNorm == 0 {
		return cf, 0
	}
	myNorm = math.Sqrt(myNorm)
	type nb struct {
		u   string
		sim float64
	}
	var nbs []nb
	for u, theirs := range s.users {
		if u == user {
			continue
		}
		var d float64
		for i, e := range mine {
			if e.w > 0 {
				d += math.Min(e.w, 2) * float64(theirs[i])
			}
		}
		if d > 0 {
			nbs = append(nbs, nb{u, d / (myNorm * s.norms[u])})
		}
	}
	sort.Slice(nbs, func(a, b int) bool {
		if nbs[a].sim != nbs[b].sim {
			return nbs[a].sim > nbs[b].sim
		}
		return nbs[a].u < nbs[b].u
	})
	if len(nbs) > 20 {
		nbs = nbs[:20]
	}
	var total float64
	crowd := make([]int, n)
	for _, x := range nbs {
		total += x.sim
		for i, w := range s.users[x.u] {
			cf[i] += float32(x.sim * math.Min(float64(w), 1))
			crowd[i]++
		}
	}
	for i, c := range crowd {
		if c < minCrowd {
			cf[i] = 0
		}
	}
	if total == 0 {
		return cf, 0
	}
	for i := range cf {
		cf[i] /= float32(total)
	}
	// How much there is to go on grows with the number of like-minded
	// people: one neighbour is a hint, a dozen a pattern.
	return cf, total / (total + cfEvidence)
}

// coWatched scores titles by how often the people who liked title x also
// liked them, normalised by how popular each is (cosine over people).
// The requester's own watching is left out, and a pair counts only when at
// least minCrowd other people liked both.
func (s *social) coWatched(user string, x int32, n int) []float32 {
	co := make([]float32, n)
	if s == nil || int(x) >= len(s.watchers) || len(s.watchers[x]) == 0 {
		return co
	}
	counts := make([]float32, n)
	for _, u := range s.watchers[x] {
		if u == user {
			continue
		}
		for i := range s.users[u] {
			counts[i]++
		}
	}
	nx := float64(len(s.watchers[x]))
	for i, c := range counts {
		if c < minCrowd || int32(i) == x {
			continue
		}
		ni := float64(len(s.watchers[i]))
		shrink := float64(c) / (float64(c) + 2) // one shared viewer is a hint, not proof
		co[i] = float32(float64(c) / math.Sqrt(nx*ni) * shrink)
	}
	return co
}
