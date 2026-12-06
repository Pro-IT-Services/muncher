package sqlite

import (
	"context"

	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x itemRepo) Summaries(ctx context.Context, userID string, ids []string) ([]*domain.ItemSummary, error) {
	out := []*domain.ItemSummary{}
	for start := 0; start < len(ids); start += 500 { // SQLite's limit on query parameters
		chunk := ids[start:min(start+500, len(ids))]
		rows, err := x.r.ListItemSummaries(ctx, gen.ListItemSummariesParams{UserID: userID, Ids: chunk})
		if err != nil {
			return nil, mapErr(err)
		}
		if len(rows) == 0 {
			continue
		}
		byID := make(map[string]*domain.ItemSummary, len(rows))
		found := make([]string, 0, len(rows))
		for _, r := range rows {
			byID[r.Item.ID] = &domain.ItemSummary{Item: toItem(r.Item), LogoID: r.LogoID, Genres: []string{}, Ratings: []domain.Rating{}}
			found = append(found, r.Item.ID)
		}
		genres, err := x.r.ListGenresOfItems(ctx, found)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, g := range genres {
			byID[g.ItemID].Genres = append(byID[g.ItemID].Genres, g.Name)
		}
		ratings, err := x.r.ListRatingsOfItems(ctx, found)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, r := range ratings {
			byID[r.ItemID].Ratings = append(byID[r.ItemID].Ratings, domain.Rating{Source: r.Source, Value: r.Value})
		}
		for _, id := range chunk {
			if s, ok := byID[id]; ok {
				out = append(out, s)
			}
		}
	}
	return out, nil
}
