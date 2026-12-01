package metadata

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strings"

	"muncher/internal/library/naming"
)

// Matching thresholds. A guess that is wrong is worse than no match: an
// unmatched title still plays and can be fixed by hand in seconds.
const (
	acceptScore  = 80 // title matches well and the year agrees
	acceptNoYear = 68 // no year known: the title must match exactly...
	clearMargin  = 8  // ...and clearly beat the next candidate
)

func foldTitle(s string) string {
	f := naming.Fold(strings.ReplaceAll(s, "&", " and "))
	for _, a := range []string{"the ", "a ", "an "} {
		f = strings.TrimPrefix(f, a)
	}
	return f
}

// similarity is 1 for equal folded titles, falling towards 0 with edit distance.
func similarity(a, b string) float64 {
	a, b = foldTitle(a), foldTitle(b)
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	d := levenshtein(ra, rb)
	return math.Max(0, 1-float64(d)/float64(max(len(ra), len(rb))))
}

func levenshtein(a, b []rune) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// Score rates how well a candidate fits a title and year (0 when unknown).
func Score(c Candidate, title string, year int) float64 {
	sim := math.Max(similarity(title, c.Title), similarity(title, c.OriginalTitle))
	score := sim * 70
	if year > 0 && c.Year > 0 {
		switch d := abs(year - c.Year); {
		case d == 0:
			score += 25
		case d == 1:
			score += 12 // festival vs. general release
		default:
			score -= 25
		}
	}
	score += math.Min(5, math.Log10(c.Popularity+1)*2)
	return score
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// Best picks the candidate to accept, or nil when none is convincing.
func Best(cands []Candidate, title string, year int) *Candidate {
	if len(cands) == 0 {
		return nil
	}
	scored := make([]Candidate, len(cands))
	for i, c := range cands {
		c.Score = Score(c, title, year)
		scored[i] = c
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })
	top := scored[0]
	if year > 0 && top.Score >= acceptScore {
		return &top
	}
	if year == 0 && top.Score >= acceptNoYear && similarity(title, top.Title)+similarity(title, top.OriginalTitle) > 0.95 {
		if len(scored) == 1 || top.Score-scored[1].Score >= clearMargin {
			return &top
		}
	}
	return nil
}

// countryHint splits "The Office (US)" into "The Office" and "US".
var countryHintRE = regexp.MustCompile(`\s*\((US|UK|AU|CA|NZ|IE)\)\s*$`)

func splitCountryHint(title string) (string, string) {
	if m := countryHintRE.FindStringSubmatch(title); m != nil {
		return strings.TrimSpace(title[:len(title)-len(m[0])]), m[1]
	}
	return title, ""
}

// searcher is the part of TMDb the matcher needs (replaceable in tests).
type searcher interface {
	SearchMovies(ctx context.Context, title string, year int) ([]Candidate, error)
	SearchShows(ctx context.Context, title string, year int) ([]Candidate, error)
}

// FindMovie searches for a movie and returns the accepted match, if any.
func FindMovie(ctx context.Context, s searcher, title string, year int) (*Candidate, error) {
	return find(ctx, s.SearchMovies, title, year)
}

// FindShow searches for a show and returns the accepted match, if any. A
// country in the folder name ("The Office (US)") narrows the candidates.
func FindShow(ctx context.Context, s searcher, title string, year int) (*Candidate, error) {
	title, hint := splitCountryHint(title)
	search := s.SearchShows
	if hint != "" {
		want := map[string]string{"UK": "GB"}[hint]
		if want == "" {
			want = hint
		}
		search = func(ctx context.Context, t string, y int) ([]Candidate, error) {
			cands, err := s.SearchShows(ctx, t, y)
			if err != nil {
				return nil, err
			}
			var keep []Candidate
			for _, c := range cands {
				for _, cc := range c.Countries {
					if cc == want {
						keep = append(keep, c)
						break
					}
				}
			}
			return keep, nil
		}
	}
	return find(ctx, search, title, year)
}

func find(ctx context.Context, search func(context.Context, string, int) ([]Candidate, error), title string, year int) (*Candidate, error) {
	if strings.TrimSpace(title) == "" {
		return nil, nil
	}
	// With the year first (precise), then without (the file's year may be off by one).
	if year > 0 {
		cands, err := search(ctx, title, year)
		if err != nil {
			return nil, err
		}
		if best := Best(cands, title, year); best != nil {
			return best, nil
		}
	}
	cands, err := search(ctx, title, 0)
	if err != nil {
		return nil, err
	}
	return Best(cands, title, year), nil
}
