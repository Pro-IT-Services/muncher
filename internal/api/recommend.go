package api

import (
	"context"
	"errors"
	"net/http"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/recommend"
)

// Personal recommendations: home rows, "More like this" and "not interested".

// recCardJSON is a card with why it was picked.
type recCardJSON struct {
	cardJSON
	Reason recommend.Reason `json:"reason"`
}

type recSeedJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type recRowJSON struct {
	Kind  string        `json:"kind"`
	Seed  *recSeedJSON  `json:"seed,omitempty"`
	Genre string        `json:"genre,omitempty"`
	Items []recCardJSON `json:"items"`
}

func recommendationsOn(f Features) bool { return f.Recommendations }

// recCards turns picks into cards the person may see, in pick order, with
// titles and reasons in their language.
func (s *server) recCards(ctx context.Context, u *domain.User, picks [][]recommend.Pick) ([][]recCardJSON, error) {
	var ids []string
	seen := map[string]bool{}
	for _, ps := range picks {
		for _, p := range ps {
			if !seen[p.ItemID] {
				seen[p.ItemID] = true
				ids = append(ids, p.ItemID)
			}
		}
	}
	cards, err := s.Store.Items().Cards(ctx, u.ID, ids)
	if err != nil {
		return nil, err
	}
	js := s.cards(ctx, u, cards)
	byID := make(map[string]cardJSON, len(js))
	for _, c := range js {
		byID[c.ID] = c
	}
	var reasonIDs []string
	for _, ps := range picks {
		for _, p := range ps {
			if p.Reason.ItemID != "" {
				reasonIDs = append(reasonIDs, p.Reason.ItemID)
			}
		}
	}
	l := s.localizer(ctx, u, reasonIDs...)
	gn := s.genreNames(ctx, u)
	out := make([][]recCardJSON, len(picks))
	for k, ps := range picks {
		out[k] = []recCardJSON{}
		for _, p := range ps {
			c, ok := byID[p.ItemID]
			if !ok {
				continue // gone, or not for this person
			}
			out[k] = append(out[k], recCardJSON{cardJSON: c, Reason: s.localReason(p.Reason, l, gn)})
		}
	}
	return out, nil
}

func (s *server) localReason(r recommend.Reason, l *localizer, gn *genreNames) recommend.Reason {
	if r.ItemID != "" && l != nil {
		r.Title = l.title(r.ItemID, r.Title)
	}
	if r.Kind == recommend.ReasonGenre && gn != nil {
		r.Name = gn.name(r.Name)
	}
	return r
}

func (s *server) recommendations(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	rows, err := s.Recommend.Home(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "recommendations", err)
		return
	}
	picks := make([][]recommend.Pick, len(rows))
	for k, row := range rows {
		picks[k] = row.Picks
	}
	cards, err := s.recCards(r.Context(), u, picks)
	if err != nil {
		s.internalError(w, "recommendation cards", err)
		return
	}
	var seedIDs []string
	for _, row := range rows {
		if row.SeedID != "" {
			seedIDs = append(seedIDs, row.SeedID)
		}
	}
	l := s.localizer(r.Context(), u, seedIDs...)
	gn := s.genreNames(r.Context(), u)
	out := []recRowJSON{}
	for k, row := range rows {
		if len(cards[k]) == 0 {
			continue
		}
		j := recRowJSON{Kind: row.Kind, Items: cards[k]}
		if row.SeedID != "" {
			j.Seed = &recSeedJSON{ID: row.SeedID, Title: row.SeedTitle}
			if l != nil {
				j.Seed.Title = l.title(row.SeedID, row.SeedTitle)
			}
		}
		if row.Genre != "" {
			j.Genre = row.Genre
			if gn != nil {
				j.Genre = gn.name(row.Genre)
			}
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": out})
}

// recTarget is the movie or show an item stands for: episodes and seasons
// stand for their show.
func (s *server) recTarget(ctx context.Context, id string) (*domain.Item, error) {
	it, err := s.Store.Items().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if (it.Kind == domain.ItemEpisode || it.Kind == domain.ItemSeason) && it.ShowID != "" {
		return s.Store.Items().Get(ctx, it.ShowID)
	}
	return it, nil
}

func (s *server) similarItems(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	limit, ok := queryLimit(w, r, 16, 50)
	if !ok {
		return
	}
	it, err := s.recTarget(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "similar", err)
		return
	}
	picks, err := s.Recommend.Similar(r.Context(), u.ID, it.ID)
	if err != nil {
		s.internalError(w, "similar", err)
		return
	}
	if limit < len(picks) {
		picks = picks[:limit]
	}
	cards, err := s.recCards(r.Context(), u, [][]recommend.Pick{picks})
	if err != nil {
		s.internalError(w, "similar cards", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": cards[0]})
}

func (s *server) setNotInterested(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NotInterested bool `json:"notInterested"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "not interested", err)
		return
	}
	err = s.Recommend.SetNotInterested(r.Context(), principal(r).User.ID, it, req.NotInterested)
	switch {
	case errors.Is(err, recommend.ErrNotRecommendable):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	case err != nil:
		s.internalError(w, "not interested", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notInterested": req.NotInterested})
}

// notInterested reports, for an item page, whether the person said they are
// not interested in it.
func (s *server) notInterested(ctx context.Context, userID string, it *domain.Item) bool {
	if it.Kind != domain.ItemMovie && it.Kind != domain.ItemShow {
		return false
	}
	on, err := s.Recommend.NotInterested(ctx, userID, it.ID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.Log.Warn("not interested", "err", err)
	}
	return on
}

// jfSimilar answers Jellyfin apps' "More like this".
func (s *jfServer) jfSimilar(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	c := s.newCtx(r)
	empty := jfItemsResult{Items: []*jfItemDto{}}
	if !s.loadFeatures(c.ctx).Recommendations {
		jfJSON(w, http.StatusOK, empty)
		return
	}
	if (it.Kind == domain.ItemEpisode || it.Kind == domain.ItemSeason) && it.ShowID != "" {
		it = &domain.Item{ID: it.ShowID}
	}
	picks, err := s.Recommend.Similar(c.ctx, c.user.ID, it.ID)
	if err != nil {
		s.Log.Warn("similar", "err", err)
		jfJSON(w, http.StatusOK, empty)
		return
	}
	limit := jfQueryInt(r, "Limit", 12)
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	ids := make([]string, 0, limit)
	for _, p := range picks {
		if len(ids) == limit {
			break
		}
		ids = append(ids, p.ItemID)
	}
	items := s.dtos(c, ids, false)
	jfJSON(w, http.StatusOK, jfItemsResult{Items: items, TotalRecordCount: len(items)})
}
