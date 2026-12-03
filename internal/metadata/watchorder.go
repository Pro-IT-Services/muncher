package metadata

import (
	"context"
	"sort"
	"strconv"
)

// Watch order of an anime franchise, the way watch-order guides and
// tinyMediaManager list it: every series, film, OVA and special joined by
// AniList's prequel and sequel relations, in the order they came out, with
// side stories next to them (marked, since they can be skipped).

// WatchEntry is one title of a franchise.
type WatchEntry struct {
	AniListID int    `json:"anilistId"`
	Title     string `json:"title"`
	Format    string `json:"format"` // TV, TV_SHORT, MOVIE, OVA, ONA, SPECIAL
	Year      int    `json:"year,omitempty"`
	Date      string `json:"date,omitempty"` // YYYY-MM-DD when AniList knows the day
	Episodes  int    `json:"episodes,omitempty"`
	Side      bool   `json:"side"` // a side story, not part of the main line
}

// Limits on how far a franchise is followed: AniList answers about 30
// requests a minute, and one request fetches a whole step of the chain.
const (
	watchOrderMaxTitles = 60
	watchOrderMaxSteps  = 12
)

const alRelationsQuery = `query ($ids: [Int]) {
  Page(perPage: 50) {
    media(id_in: $ids, type: ANIME) {
      id format episodes
      title { romaji english native }
      startDate { year month day }
      relations { edges { relationType node { id type format } } }
    }
  }
}`

// relations fetches several entries with their relations in one request.
func (a *AniList) relations(ctx context.Context, ids []int) ([]alMedia, error) {
	var out struct {
		Page struct {
			Media []alMedia `json:"media"`
		} `json:"Page"`
	}
	sort.Ints(ids) // the same set asks the same question, for the cache
	if err := a.query(ctx, alRelationsQuery, map[string]any{"ids": ids}, &out); err != nil {
		return nil, err
	}
	return out.Page.Media, nil
}

// watchFormats are the formats a watch order lists (not music videos).
var watchFormats = map[string]bool{"TV": true, "TV_SHORT": true, "MOVIE": true, "OVA": true, "ONA": true, "SPECIAL": true}

// AnimeWatchOrder lists the franchise of AniList entry id in watch order.
func (r *Refresher) AnimeWatchOrder(ctx context.Context, id int, pref AnimeTitles) ([]WatchEntry, error) {
	al := r.aniList()
	got := map[int]*alMedia{}
	side := map[int]bool{} // side stories: listed, not followed further
	queue := []int{id}
	for step := 0; len(queue) > 0 && step < watchOrderMaxSteps && len(got) < watchOrderMaxTitles; step++ {
		media, err := al.relations(ctx, queue)
		if err != nil {
			if len(got) == 0 {
				return nil, err
			}
			break // what was found so far
		}
		queue = nil
		for i := range media {
			m := &media[i]
			if got[m.ID] != nil {
				continue
			}
			got[m.ID] = m
			if side[m.ID] {
				continue
			}
			for _, e := range m.Relations.Edges {
				n := e.Node
				if n.Type != "ANIME" || !watchFormats[n.Format] || got[n.ID] != nil {
					continue
				}
				switch e.RelationType {
				case "PREQUEL", "SEQUEL", "PARENT":
					delete(side, n.ID)
				case "SIDE_STORY":
					if _, seen := side[n.ID]; !seen && !queued(queue, n.ID) {
						side[n.ID] = true
					}
				default:
					continue
				}
				if !queued(queue, n.ID) {
					queue = append(queue, n.ID)
				}
			}
		}
	}
	out := make([]WatchEntry, 0, len(got))
	for _, m := range got {
		if !watchFormats[m.Format] {
			continue
		}
		e := WatchEntry{AniListID: m.ID, Title: m.title(pref), Format: m.Format, Year: m.StartDate.year(),
			Date: m.StartDate.String(), Side: side[m.ID] && m.ID != id}
		if m.Episodes != nil {
			e.Episodes = *m.Episodes
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := dateKey(got[out[i].AniListID].StartDate), dateKey(got[out[j].AniListID].StartDate)
		if a != b {
			return a < b
		}
		return out[i].AniListID < out[j].AniListID
	})
	return out, nil
}

func queued(q []int, id int) bool {
	for _, v := range q {
		if v == id {
			return true
		}
	}
	return false
}

// dateKey sorts by start date; titles without one go last.
func dateKey(d alDate) string {
	if d.Year == nil {
		return "9999"
	}
	k := strconv.Itoa(*d.Year)
	for _, p := range []*int{d.Month, d.Day} {
		v := 99
		if p != nil {
			v = *p
		}
		k += "-" + strconv.Itoa(100 + v)[1:]
	}
	return k
}

// AnimeSeasons maps the AniList entries of a series' seasons to their
// numbers, following the sequel chain the way the series' seasons were
// filled (season 1 is the series' own entry), up to max seasons.
func (r *Refresher) AnimeSeasons(ctx context.Context, firstID int, max int) map[int]int {
	al := r.aniList()
	out := map[int]int{}
	cur, err := al.Media(ctx, strconv.Itoa(firstID))
	for n := 1; err == nil && cur != nil && n <= max; n++ {
		out[cur.ID] = n
		if n == max {
			break
		}
		cur, err = nextSeason(ctx, al, cur)
	}
	return out
}
