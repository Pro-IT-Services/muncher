package postgres

import (
	"context"

	"github.com/google/uuid"

	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x itemRepo) Summaries(ctx context.Context, userID string, idList []string) ([]*domain.ItemSummary, error) {
	out := []*domain.ItemSummary{}
	var ids []uuid.UUID
	for _, s := range idList {
		if u, ok := pid(s); ok {
			ids = append(ids, u)
		}
	}
	uid, ok := pid(userID)
	if len(ids) == 0 || !ok {
		return out, nil
	}
	rows, err := x.q.ListItemSummaries(ctx, gen.ListItemSummariesParams{UserID: uid, Ids: ids})
	if err != nil || len(rows) == 0 {
		return out, mapErr(err)
	}
	byID := make(map[uuid.UUID]*domain.ItemSummary, len(rows))
	found := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		byID[r.Item.ID] = &domain.ItemSummary{Item: toItem(r.Item), LogoID: r.LogoID, Genres: []string{}, Ratings: []domain.Rating{}}
		found = append(found, r.Item.ID)
	}
	genres, err := x.q.ListGenresOfItems(ctx, found)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, g := range genres {
		byID[g.ItemID].Genres = append(byID[g.ItemID].Genres, g.Name)
	}
	ratings, err := x.q.ListRatingsOfItems(ctx, found)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range ratings {
		byID[r.ItemID].Ratings = append(byID[r.ItemID].Ratings, domain.Rating{Source: r.Source, Value: r.Value})
	}
	for _, id := range ids {
		if s, ok := byID[id]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}
