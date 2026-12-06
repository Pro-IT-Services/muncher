package api

import (
	"net/http"
	"strings"

	"muncher/internal/domain"
)

// maxSummaries is how many items one /items/summaries call may name.
const maxSummaries = 100

type ratingSummaryJSON struct {
	Source string  `json:"source"`
	Value  float64 `json:"value"`
}

// summaryJSON is what a TV app's header and lists show about a title, without
// its files, cast or children: enough for many titles in one call.
type summaryJSON struct {
	ID              string              `json:"id"`
	Kind            string              `json:"kind"`
	Title           string              `json:"title"`
	OriginalTitle   string              `json:"originalTitle,omitempty"`
	Tagline         string              `json:"tagline,omitempty"`
	Overview        string              `json:"overview,omitempty"`
	Year            *int                `json:"year,omitempty"`
	RuntimeMs       *int64              `json:"runtimeMs,omitempty"`
	ContentRating   string              `json:"contentRating,omitempty"`
	CommunityRating *float64            `json:"communityRating,omitempty"`
	Ratings         []ratingSummaryJSON `json:"ratings"`
	LogoID          string              `json:"logoId,omitempty"`
	Genres          []string            `json:"genres"`
	GenreNames      map[string]string   `json:"genreNames,omitempty"`
}

// itemSummaries answers GET /api/v1/items/summaries?ids=a,b,c: the header
// details of up to 100 titles at once, in the order asked. Titles that do not
// exist or that the viewer may not see are left out.
func (s *server) itemSummaries(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := principal(r)
	var ids []string
	seen := map[string]bool{}
	for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > maxSummaries {
		writeError(w, http.StatusBadRequest, "bad_request", "at most 100 ids")
		return
	}
	// Three queries for the items, their genres and ratings, one for their (and
	// their shows') translations and one for genre names, however many ids.
	sums, err := s.Store.Items().Summaries(ctx, p.User.ID, ids)
	if err != nil {
		s.internalError(w, "summaries", err)
		return
	}
	more := make([]string, 0, 2*len(sums)) // the items and their shows, for translations
	for _, sm := range sums {
		more = append(more, sm.Item.ID)
		if sm.Item.ShowID != "" {
			more = append(more, sm.Item.ShowID)
		}
	}
	loc := s.localizer(ctx, p.User, more...)
	var genres *genreNames
	if len(sums) > 0 {
		genres = s.genreNames(ctx, p.User)
	}
	out := make([]summaryJSON, 0, len(sums))
	for _, sm := range sums {
		it := sm.Item
		sj := summaryJSON{
			ID: it.ID, Kind: string(it.Kind), Title: loc.title(it.ID, it.Title), OriginalTitle: it.OriginalTitle,
			Tagline: loc.tagline(it.ID, it.Tagline), Overview: loc.overview(it.ID, it.Overview), Year: it.Year,
			RuntimeMs: it.RuntimeMs, ContentRating: it.ContentRating, CommunityRating: it.CommunityRating,
			Ratings: []ratingSummaryJSON{}, LogoID: sm.LogoID, Genres: sm.Genres,
		}
		if it.Kind == domain.ItemMovie || it.Kind == domain.ItemShow {
			for _, x := range sm.Ratings {
				sj.Ratings = append(sj.Ratings, ratingSummaryJSON{x.Source, x.Value})
			}
		}
		if genres != nil && len(sj.Genres) > 0 {
			sj.GenreNames = make(map[string]string, len(sj.Genres))
			for _, g := range sj.Genres {
				sj.GenreNames[g] = genres.name(g)
			}
		}
		out = append(out, sj)
	}
	writeJSON(w, http.StatusOK, out)
}
