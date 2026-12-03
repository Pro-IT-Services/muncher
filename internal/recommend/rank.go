package recommend

import (
	"math"
	"sort"
	"time"
)

// Reason kinds: why a title was picked.
const (
	ReasonWatched    = "watched"    // because you watched ItemID (Title)
	ReasonPerson     = "person"     // Name, in Role
	ReasonGenre      = "genre"      // Name
	ReasonCollection = "collection" // Name
	ReasonViewers    = "viewers"    // people with a similar taste liked it
	ReasonPopular    = "popular"    // popular on this server
	ReasonNew        = "new"        // added recently
	ReasonExplore    = "explore"    // none of the above: there for variety
	ReasonRated      = "rated"      // rated highly
)

// Reason says why a title was picked, in words a client can show.
type Reason struct {
	Kind   string `json:"kind"`
	ItemID string `json:"itemId,omitempty"`
	Title  string `json:"title,omitempty"`
	Name   string `json:"name,omitempty"`
	Role   string `json:"role,omitempty"`
}

// Pick is one recommended title.
type Pick struct {
	ItemID string
	Score  float64
	Reason Reason
}

// Row kinds.
const (
	RowForYou  = "forYou"            // Recommended for you
	RowBecause = "becauseYouWatched" // Because you watched SeedTitle
	RowGenre   = "genre"             // More Genre
)

// Row is one row of picks on the home page.
type Row struct {
	Kind      string
	SeedID    string
	SeedTitle string
	Genre     string
	Picks     []Pick
}

// Sizes and blend weights.
const (
	forYouSize  = 24
	becauseSize = 16
	genreSize   = 16
	similarSize = 16
	minRow      = 4
	stage2Pool  = 300
	maxSeeds    = 3
	seedMinW    = 0.45
	seedMaxAge  = 120 * day
	priorPop    = 0.5
	priorRating = 0.35
	priorFresh  = 0.15
	freshDays   = 21
	freshRamp   = 3 * day
	negPenalty  = 0.5
	// popularReason: a pick is "popular here" when about two or more
	// people liked it lately (see popFloor).
	popularReason = 0.45
	mmrForYou     = 0.72
	mmrRows       = 0.85
	minSeedSim    = 0.08
	watchedReach  = 0.25 // similarity to a watched title that makes it the reason
)

type ranker struct {
	ix      *index
	soc     *social
	prof    *profile
	user    string
	now     time.Time
	visible func(int32) bool
	wcf     float64 // weight of co-watching, set by forYou
}

func (r *ranker) eligible(i int32) bool {
	return !r.prof.exclude[i] && (r.visible == nil || r.visible(i))
}

func (r *ranker) quality(i int32) float64 {
	if x := r.ix.items[i].rating; x > 0 {
		return math.Min(x/10, 1)
	}
	return 0.55
}

// fresh is 1 for a title just added and fades over a few weeks. Titles
// that came with the bulk of the catalogue (an import) are not new: the
// ramp reaches 1 only freshRamp after the catalogue settled.
func (r *ranker) fresh(i int32) float64 {
	added := r.ix.items[i].added
	ramp := math.Min(1, float64(added.Sub(r.ix.settled))/float64(freshRamp))
	if ramp <= 0 {
		return 0
	}
	age := r.now.Sub(added)
	if age < 0 {
		age = 0
	}
	return ramp * math.Exp(-float64(age)/float64(freshDays*day))
}

func (r *ranker) pop(i int32) float64 {
	if r.soc == nil || int(i) >= len(r.soc.pop) {
		return 0
	}
	return float64(r.soc.pop[i])
}

func (r *ranker) prior(i int32) float64 {
	return priorPop*r.pop(i) + priorRating*r.quality(i) + priorFresh*r.fresh(i)
}

// confidence grows with how much the person has watched.
func (r *ranker) confidence() float64 {
	s := r.prof.strength
	return s / (s + 2)
}

type scored struct {
	item  int32
	score float64
	// parts, for the reason
	content, cf, prior float64
	viaHist            int32 // the watched title most like this one, or -1
	viaSim             float64
}

func maxOf(xs []float32, keep func(int32) bool) float64 {
	var m float64
	for i, x := range xs {
		if float64(x) > m && keep(int32(i)) {
			m = float64(x)
		}
	}
	return m
}

// forYou ranks every eligible title for the person.
func (r *ranker) forYou() []scored {
	n := r.ix.n()
	lin := make([]float32, n)
	r.ix.scoreAgainst(r.prof.pos, lin)
	neg := make([]float32, n)
	r.ix.scoreAgainst(r.prof.neg, neg)
	cf, cfConf := r.soc.neighbours(r.user, r.prof.eng, n)
	linMax := maxOf(lin, r.eligible)
	cfMax := maxOf(cf, r.eligible)
	c := r.confidence()
	r.wcf = 0.4 * cfConf
	wcf := r.wcf

	all := make([]scored, 0, n)
	for i := int32(0); int(i) < n; i++ {
		if !r.eligible(i) {
			continue
		}
		s := scored{item: i, prior: r.prior(i), viaHist: -1}
		if linMax > 0 {
			s.content = float64(lin[i]) / linMax
		}
		if cfMax > 0 {
			s.cf = float64(cf[i]) / cfMax
		}
		s.score = r.blend(s, c, wcf, float64(neg[i]))
		all = append(all, s)
	}
	sort.Slice(all, func(a, b int) bool { return better(all[a], all[b]) })

	// Stage two: the best few hundred also count how close they are to any
	// one liked title, so a second taste is not drowned by the main one.
	pool := all[:min(len(all), stage2Pool)]
	if len(r.prof.hist) > 0 {
		var simMax float64
		for k := range pool {
			r.nearestLiked(&pool[k])
			simMax = math.Max(simMax, pool[k].viaSim)
		}
		for k := range pool {
			s := &pool[k]
			near := 0.0
			if simMax > 0 {
				near = s.viaSim / simMax
			}
			s.content = 0.55*s.content + 0.45*near
			s.score = r.blend(*s, c, wcf, float64(neg[s.item]))
		}
		sort.Slice(pool, func(a, b int) bool { return better(pool[a], pool[b]) })
	}
	return all
}

func (r *ranker) blend(s scored, c, wcf, neg float64) float64 {
	personal := (1-wcf)*s.content + wcf*s.cf - negPenalty*neg
	return c*personal + (1-c)*s.prior + 0.06*r.fresh(s.item) + 0.04*r.quality(s.item)
}

func better(a, b scored) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	return a.item < b.item
}

// nearestLiked finds the liked title most like s.
func (r *ranker) nearestLiked(s *scored) {
	v := r.ix.vecs[s.item]
	for _, h := range r.prof.hist {
		sim := dot(r.ix.vecs[h.item], v) * math.Min(1, h.w)
		if sim > s.viaSim {
			s.viaSim, s.viaHist = sim, h.item
		}
	}
}

// mmr re-ranks for variety: each next pick trades its score against how
// much it repeats the picks before it.
func (r *ranker) mmr(cands []scored, k int, lambda float64) []scored {
	pool := cands[:min(len(cands), max(5*k, 60))]
	if len(pool) == 0 {
		return nil
	}
	top := 0.0
	for _, c := range pool {
		top = math.Max(top, c.score)
	}
	if top <= 0 {
		top = 1
	}
	used := make([]bool, len(pool))
	repeat := make([]float64, len(pool))
	out := make([]scored, 0, k)
	for len(out) < k {
		best, bestV := -1, math.Inf(-1)
		for j, c := range pool {
			if used[j] {
				continue
			}
			v := lambda*c.score/top - (1-lambda)*repeat[j]
			if v > bestV {
				best, bestV = j, v
			}
		}
		if best < 0 {
			break
		}
		used[best] = true
		out = append(out, pool[best])
		bv := r.ix.vecs[pool[best].item]
		for j := range pool {
			if !used[j] {
				repeat[j] = math.Max(repeat[j], dot(bv, r.ix.vecs[pool[j].item]))
			}
		}
	}
	return out
}

// reason explains a pick from its strongest part.
func (r *ranker) reason(s scored, c, wcf float64) Reason {
	content := c * (1 - wcf) * s.content
	cf := c * wcf * s.cf
	prior := (1 - c) * s.prior
	// Personal reasons win unless the prior clearly carried the pick; a
	// reason is only given when it is true, so a pick nothing speaks for
	// is said to be there for variety.
	switch {
	case content > 0 && content >= cf && content >= 0.6*prior:
		if rs, ok := r.personalReason(s); ok {
			return rs
		}
	case cf > 0 && cf >= 0.6*prior:
		return Reason{Kind: ReasonViewers}
	}
	if rs, ok := r.priorReason(s.item); ok {
		return rs
	}
	if content > 0 {
		if rs, ok := r.personalReason(s); ok {
			return rs
		}
	}
	if cf > 0 {
		return Reason{Kind: ReasonViewers}
	}
	return Reason{Kind: ReasonExplore}
}

// personalReason names the watched title, person, collection or genre that
// makes s a match for the person.
func (r *ranker) personalReason(s scored) (Reason, bool) {
	if s.viaHist < 0 && len(r.prof.hist) > 0 {
		r.nearestLiked(&s)
	}
	if s.viaHist >= 0 && s.viaSim >= watchedReach {
		return r.watchedReason(s.viaHist), true
	}
	if rs, ok := r.featureReason(r.prof.pos, s.item); ok {
		return rs, true
	}
	return Reason{}, false
}

func (r *ranker) watchedReason(i int32) Reason {
	it := r.ix.items[i]
	return Reason{Kind: ReasonWatched, ItemID: it.id, Title: it.title}
}

// priorReason says what the prior knows for title i: new, popular or
// highly rated; false when none of these is true.
func (r *ranker) priorReason(i int32) (Reason, bool) {
	switch {
	case r.fresh(i) >= 0.5:
		return Reason{Kind: ReasonNew}, true
	case r.pop(i) >= popularReason:
		return Reason{Kind: ReasonPopular}, true
	case r.ix.items[i].rating >= 7:
		return Reason{Kind: ReasonRated}, true
	}
	return Reason{}, false
}

// featureReason names the person, collection or genre that adds most to
// the match between a weighted feature set and title i.
func (r *ranker) featureReason(q map[int32]float32, i int32) (Reason, bool) {
	var best float64
	var bf *featInfo
	for _, f := range r.ix.vecs[i] {
		fi := &r.ix.feats[f.id]
		boost := 1.0
		switch fi.kind {
		case fPerson, fCollection:
			boost = 1.3 // more telling than a genre
		case fGenre:
		default:
			continue
		}
		if v := float64(q[f.id]) * float64(f.w) * boost; v > best {
			best, bf = v, fi
		}
	}
	if bf == nil {
		return Reason{}, false
	}
	switch bf.kind {
	case fPerson:
		return Reason{Kind: ReasonPerson, Name: bf.name, Role: bf.role}, true
	case fCollection:
		return Reason{Kind: ReasonCollection, Name: bf.name}, true
	}
	return Reason{Kind: ReasonGenre, Name: bf.name}, true
}

func (r *ranker) picks(ss []scored, why func(scored) Reason) []Pick {
	out := make([]Pick, len(ss))
	for k, s := range ss {
		out[k] = Pick{ItemID: r.ix.items[s.item].id, Score: s.score, Reason: why(s)}
	}
	return out
}

// home builds the rows of the home page.
func (r *ranker) home() []Row {
	all := r.forYou()
	c, wcf := r.confidence(), r.wcf
	top := r.mmr(all, forYouSize, mmrForYou)
	shown := map[int32]bool{}
	for _, s := range top {
		shown[s.item] = true
	}
	rows := []Row{}
	if len(top) > 0 {
		rows = append(rows, Row{Kind: RowForYou, Picks: r.picks(top, func(s scored) Reason { return r.reason(s, c, wcf) })})
	}
	if len(r.prof.hist) == 0 {
		return rows
	}

	because := []Row{}
	for _, seed := range r.seeds() {
		row := r.becauseOf(seed, shown)
		if len(row.Picks) >= minRow {
			because = append(because, row)
		}
	}
	genre := r.genreRow(all, shown)
	for k, row := range because {
		rows = append(rows, row)
		if k == 0 && len(genre.Picks) >= minRow {
			rows = append(rows, genre)
		}
	}
	if len(because) == 0 && len(genre.Picks) >= minRow {
		rows = append(rows, genre)
	}
	return rows
}

// seeds are recently and well liked titles to build "because you watched"
// rows on.
func (r *ranker) seeds() []int32 {
	type cand struct {
		item int32
		last time.Time
	}
	var cs []cand
	for _, h := range r.prof.hist {
		e := r.prof.eng[h.item]
		if h.w >= seedMinW && r.now.Sub(e.last) <= seedMaxAge {
			cs = append(cs, cand{h.item, e.last})
		}
	}
	sort.Slice(cs, func(a, b int) bool {
		if !cs[a].last.Equal(cs[b].last) {
			return cs[a].last.After(cs[b].last)
		}
		return cs[a].item < cs[b].item
	})
	out := []int32{}
	for _, c := range cs {
		// Two seeds that are almost the same title make the same row.
		dup := false
		for _, o := range out {
			if dot(r.ix.vecs[o], r.ix.vecs[c.item]) > 0.6 {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, c.item)
		}
		if len(out) == maxSeeds {
			break
		}
	}
	return out
}

// related scores titles by how alike they are to title x: metadata first,
// then co-watching.
// related scores every title by its metadata similarity to x and by
// co-watching. Co-watching is not rescaled to its maximum: it already
// shrinks for few shared viewers, and one viewer who watched everything
// must not make everything related.
func (r *ranker) related(x int32) (sim, co []float32) {
	n := r.ix.n()
	sim = make([]float32, n)
	r.ix.similarTo(x, sim)
	return sim, r.soc.coWatched(r.user, x, n)
}

func (r *ranker) becauseOf(seed int32, shown map[int32]bool) Row {
	sim, co := r.related(seed)
	neg := make([]float32, r.ix.n())
	r.ix.scoreAgainst(r.prof.neg, neg)
	// Only titles really like the seed: past the first few, a row of loose
	// matches says nothing about it.
	var best float64
	for i, v := range sim {
		if int32(i) != seed && float64(v) > best && r.eligible(int32(i)) {
			best = float64(v)
		}
	}
	floor := math.Max(minSeedSim, 0.35*best)
	var cands []scored
	for i := int32(0); int(i) < r.ix.n(); i++ {
		if i == seed || shown[i] || !r.eligible(i) {
			continue
		}
		cw := float64(co[i])
		if float64(sim[i]) < floor && cw < 0.5 {
			continue
		}
		cands = append(cands, scored{item: i, score: 0.8*float64(sim[i]) + 0.2*cw + 0.03*r.quality(i) - 0.3*float64(neg[i])})
	}
	sort.Slice(cands, func(a, b int) bool { return better(cands[a], cands[b]) })
	top := r.mmr(cands, becauseSize, mmrRows)
	it := r.ix.items[seed]
	if len(top) >= minRow {
		for _, s := range top {
			shown[s.item] = true
		}
	}
	return Row{Kind: RowBecause, SeedID: it.id, SeedTitle: it.title,
		Picks: r.picks(top, func(scored) Reason { return Reason{Kind: ReasonWatched, ItemID: it.id, Title: it.title} })}
}

// genreRow is the person's strongest genre, ranked by their taste.
func (r *ranker) genreRow(all []scored, shown map[int32]bool) Row {
	if r.prof.strength < 1.5 {
		return Row{}
	}
	var gf int32 = -1
	var gw float32
	for f, w := range r.prof.pos {
		if r.ix.feats[f].kind == fGenre && (w > gw || (w == gw && f < gf)) {
			gf, gw = f, w
		}
	}
	if gf < 0 {
		return Row{}
	}
	has := map[int32]bool{}
	for _, p := range r.ix.post[gf] {
		has[p.item] = true
	}
	var cands []scored
	for _, s := range all {
		if has[s.item] && !shown[s.item] {
			cands = append(cands, s)
		}
	}
	sort.Slice(cands, func(a, b int) bool { return better(cands[a], cands[b]) })
	top := r.mmr(cands, genreSize, mmrRows)
	if len(top) < minRow {
		return Row{}
	}
	for _, s := range top {
		shown[s.item] = true
	}
	name := r.ix.feats[gf].name
	return Row{Kind: RowGenre, Genre: name,
		Picks: r.picks(top, func(scored) Reason { return Reason{Kind: ReasonGenre, Name: name} })}
}

// similar ranks titles like x ("More like this"), nudged towards the
// person's taste. Titles they watched stay, a little lower.
func (r *ranker) similar(x int32) []Pick {
	sim, co := r.related(x)
	n := r.ix.n()
	// Co-watching says more the more people watched x.
	wco := 0.2
	if r.soc != nil && int(x) < len(r.soc.watchers) {
		wco += 0.2 * math.Min(1, float64(max(len(r.soc.watchers[x])-1, 0))/5)
	}
	mine := make([]float32, n)
	r.ix.scoreAgainst(r.prof.pos, mine)
	neg := make([]float32, n)
	r.ix.scoreAgainst(r.prof.neg, neg)
	var cands []scored
	for i := int32(0); int(i) < n; i++ {
		if i == x || (r.visible != nil && !r.visible(i)) || r.prof.dismissed[i] {
			continue
		}
		cw := float64(co[i])
		if float64(sim[i]) < 0.05 && cw == 0 {
			continue
		}
		s := (0.95-wco)*float64(sim[i]) + wco*cw + 0.05*r.quality(i) + 0.1*float64(mine[i]) - 0.3*float64(neg[i])
		if e, ok := r.prof.eng[i]; ok && e.touched {
			s *= 0.8
		}
		cands = append(cands, scored{item: i, score: s, cf: cw, content: float64(sim[i])})
	}
	sort.Slice(cands, func(a, b int) bool { return better(cands[a], cands[b]) })
	top := r.mmr(cands, similarSize, 0.8)
	xv := map[int32]float32{}
	for _, f := range r.ix.vecs[x] {
		xv[f.id] = f.w
	}
	return r.picks(top, func(s scored) Reason {
		if s.cf > 0.5 && s.content < 0.2 {
			return Reason{Kind: ReasonViewers}
		}
		if rs, ok := r.featureReason(xv, s.item); ok {
			return rs
		}
		switch {
		case s.content >= watchedReach:
			it := r.ix.items[x]
			return Reason{Kind: ReasonWatched, ItemID: it.id, Title: it.title}
		case s.cf > 0:
			return Reason{Kind: ReasonViewers}
		}
		return Reason{Kind: ReasonExplore}
	})
}
