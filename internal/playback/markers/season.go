package markers

import (
	"sort"
)

// Prints are an episode's fingerprints: of its first minutes (Head, from
// 0) and of its last minutes (Tail, from TailStartMs).
type Prints struct {
	Head        []uint32
	Tail        []uint32
	TailStartMs int64
}

// Episode is one episode as the season analysis sees it.
type Episode struct {
	Key        string
	Order      int // position in the show: season × 10000 + episode
	DurationMs int64
	Prints     *Prints
}

// Span is a segment found by comparing an episode with others.
type Span struct {
	StartMs, EndMs int64
	// Support is how many of the Compared partners share the stretch.
	Support, Compared int
	Confidence        float64
}

// maxPartners is how many neighbours an episode is compared with: enough
// to outvote a chance match, few enough that an opening that changes
// halfway through a season (anime) is still the majority among them.
const maxPartners = 8

// endSlackMs: credits that end this close to the end of the file run to
// the end (nothing follows them that is worth stopping for).
const endSlackMs = 10_000

// SharedIntro finds the stretch of the target's first minutes that its
// partners share.
func SharedIntro(target *Episode, partners []*Episode) (Span, bool) {
	sp, ok := shared(target, partners, func(e *Episode) []uint32 { return e.Prints.Head }, MaxIntro)
	if !ok {
		return Span{}, false
	}
	// leadItems: see the constant. The start never moves past MinSeconds
	// before the end.
	start := min(sp.s+leadItems, sp.e-minItems)
	return Span{StartMs: itemMs(start), EndMs: itemMs(sp.e), Support: sp.support, Compared: sp.compared,
		Confidence: confidence(sp.support, sp.compared)}, true
}

// SharedCredits finds the stretch of the target's last minutes that its
// partners share. Credits that end near the end of the file run to the
// end; otherwise they end with the shared stretch, so what follows (a
// preview, a scene after the credits) is not skipped.
func SharedCredits(target *Episode, partners []*Episode) (Span, bool) {
	sp, ok := shared(target, partners, func(e *Episode) []uint32 { return e.Prints.Tail }, 0)
	if !ok {
		return Span{}, false
	}
	base := target.Prints.TailStartMs
	start := base + itemMs(min(sp.s+leadItems, sp.e-minItems))
	end := base + itemMs(sp.e)
	if target.DurationMs > 0 && (target.DurationMs-end < endSlackMs || end > target.DurationMs) {
		end = target.DurationMs
	}
	return Span{StartMs: start, EndMs: end, Support: sp.support, Compared: sp.compared,
		Confidence: confidence(sp.support, sp.compared)}, true
}

type span struct{ s, e, support, compared int }

// shared compares the target with its nearest partners and returns the
// stretch most of them agree on. Each partner gives at most one candidate
// (its longest shared stretch within the limits); candidates that overlap
// by most of their length support each other, and the one with the most
// support wins, with the median edges of its supporters.
func shared(target *Episode, partners []*Episode, region func(*Episode) []uint32, maxSeconds float64) (span, bool) {
	if target.Prints == nil || len(region(target)) == 0 {
		return span{}, false
	}
	var others []*Episode
	for _, p := range partners {
		if p != target && p.Key != target.Key && p.Prints != nil && len(region(p)) > 0 {
			others = append(others, p)
		}
	}
	sort.SliceStable(others, func(i, j int) bool { return abs(others[i].Order-target.Order) < abs(others[j].Order-target.Order) })
	if len(others) > maxPartners {
		others = others[:maxPartners]
	}
	type iv struct{ s, e int }
	var cands []iv
	for _, p := range others {
		m, ok := Compare(region(target), region(p))
		if !ok || m.Seconds() < MinSeconds || (maxSeconds > 0 && m.Seconds() > maxSeconds) {
			continue
		}
		cands = append(cands, iv{m.AStart, m.AEnd})
	}
	if len(cands) == 0 {
		return span{}, false
	}
	agree := func(a, b iv) bool {
		ov := min(a.e, b.e) - max(a.s, b.s)
		return ov > 0 && float64(ov) >= 0.6*float64(min(a.e-a.s, b.e-b.s))
	}
	bestI, bestN := -1, 0
	for i, c := range cands {
		n := 0
		for _, d := range cands {
			if agree(c, d) {
				n++
			}
		}
		if n > bestN || (n == bestN && c.e-c.s > cands[bestI].e-cands[bestI].s) {
			bestI, bestN = i, n
		}
	}
	var starts, ends []int
	for _, d := range cands {
		if agree(cands[bestI], d) {
			starts, ends = append(starts, d.s), append(ends, d.e)
		}
	}
	return span{s: median(starts), e: median(ends), support: bestN, compared: len(others)}, true
}

// confidence grows with the number of partners that agree, and with the
// share of those compared that do: one agreeing pair is a guess, most of
// eight neighbours is near certain.
func confidence(support, compared int) float64 {
	base := 0.6
	switch {
	case support >= 3:
		base = 0.9
	case support == 2:
		base = 0.8
	}
	share := 1.0
	if compared > 0 {
		share = float64(support) / float64(compared)
	}
	return round2(base * (0.7 + 0.3*share))
}

func median(v []int) int {
	s := append([]int(nil), v...)
	sort.Ints(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func round2(f float64) float64 { return float64(int(f*100+0.5)) / 100 }
