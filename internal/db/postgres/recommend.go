package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Recommend() db.RecommendRepo  { return recommendRepo(x) }
func (s *Store) Recommend() db.RecommendRepo { return s.rp().Recommend() }

type recommendRepo repos

// The recommender's bulk reads. The sqlite package has the same queries;
// keep them in step.
const (
	recTopWhere = ` i.kind IN ('movie', 'show') AND i.available = TRUE`

	recItemsSQL = `SELECT CAST(i.id AS TEXT), CAST(i.library_id AS TEXT), l.kind, i.kind, i.title,
	  COALESCE(i.year, 0), COALESCE(i.community_rating, 0), i.original_language, i.added_at,
	  CASE WHEN i.kind = 'show' THEN (SELECT COUNT(*) FROM items e
	    WHERE e.show_id = i.id AND e.kind = 'episode' AND e.available = TRUE) ELSE 0 END
	FROM items i JOIN libraries l ON l.id = i.library_id
	WHERE` + recTopWhere

	recTagsSQL = `SELECT CAST(it.item_id AS TEXT), t.kind, t.name
	FROM item_tags it JOIN tags t ON t.id = it.tag_id JOIN items i ON i.id = it.item_id
	WHERE` + recTopWhere

	// Directors, creators and writers, and the top of the cast.
	recCreditsSQL = `SELECT CAST(ip.item_id AS TEXT), CAST(ip.person_id AS TEXT), p.name, ip.role, ip.sort_order
	FROM item_people ip JOIN people p ON p.id = ip.person_id JOIN items i ON i.id = ip.item_id
	WHERE` + recTopWhere + `
	  AND (ip.role IN ('director', 'creator', 'writer') OR (ip.role = 'actor' AND ip.sort_order < 10))`

	recCollectionsSQL = `SELECT CAST(ci.item_id AS TEXT), CAST(c.id AS TEXT), c.title
	FROM collection_items ci JOIN collections c ON c.id = ci.collection_id JOIN items i ON i.id = ci.item_id
	WHERE` + recTopWhere

	recWatchingSQL = `SELECT CAST(u.user_id AS TEXT), CAST(u.item_id AS TEXT), CAST(COALESCE(i.show_id, i.id) AS TEXT),
	  i.kind, COALESCE(i.runtime_ms, 0), u.played, u.play_count, u.position_ms, u.last_played_at,
	  u.is_favorite, u.updated_at
	FROM user_item_data u JOIN items i ON i.id = u.item_id
	WHERE i.kind IN ('movie', 'show', 'episode')
	  AND (u.played = TRUE OR u.position_ms > 0 OR u.last_played_at IS NOT NULL OR u.is_favorite = TRUE)`
)

func (x recommendRepo) Catalog(ctx context.Context) (*domain.RecCatalog, error) {
	out := &domain.RecCatalog{}
	err := recRows(ctx, x.raw, recItemsSQL, func(r pgx.Rows) error {
		var it domain.RecItem
		var lk, kind string
		var added int64
		if err := r.Scan(&it.ID, &it.LibraryID, &lk, &kind, &it.Title, &it.Year, &it.Rating, &it.Language, &added, &it.Episodes); err != nil {
			return err
		}
		it.LibraryKind, it.Kind, it.AddedAt = domain.LibraryKind(lk), domain.ItemKind(kind), db.FromMillis(added)
		out.Items = append(out.Items, it)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = recRows(ctx, x.raw, recTagsSQL, func(r pgx.Rows) error {
		var t domain.RecTag
		if err := r.Scan(&t.ItemID, &t.Kind, &t.Name); err != nil {
			return err
		}
		out.Tags = append(out.Tags, t)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = recRows(ctx, x.raw, recCreditsSQL, func(r pgx.Rows) error {
		var c domain.RecCredit
		if err := r.Scan(&c.ItemID, &c.PersonID, &c.Name, &c.Role, &c.Order); err != nil {
			return err
		}
		out.Credits = append(out.Credits, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = recRows(ctx, x.raw, recCollectionsSQL, func(r pgx.Rows) error {
		var c domain.RecCollection
		if err := r.Scan(&c.ItemID, &c.CollectionID, &c.Title); err != nil {
			return err
		}
		out.Collections = append(out.Collections, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (x recommendRepo) Watching(ctx context.Context, userID string) ([]domain.WatchRow, error) {
	q, args := recWatchingSQL, []any{}
	if userID != "" {
		u, err := mustID(userID)
		if err != nil {
			return nil, nil // no such user: nothing watched
		}
		q += " AND u.user_id = $1"
		args = append(args, u)
	}
	var out []domain.WatchRow
	err := recRows(ctx, x.raw, q, func(r pgx.Rows) error {
		var w domain.WatchRow
		var kind string
		var last *int64
		var updated int64
		if err := r.Scan(&w.UserID, &w.ItemID, &w.TopID, &kind, &w.RuntimeMs, &w.Played, &w.PlayCount, &w.PositionMs,
			&last, &w.Favorite, &updated); err != nil {
			return err
		}
		w.Kind, w.LastPlayedAt, w.UpdatedAt = domain.ItemKind(kind), tptr(last), db.FromMillis(updated)
		out = append(out, w)
		return nil
	}, args...)
	return out, err
}

func recRows(ctx context.Context, q gen.DBTX, query string, scan func(pgx.Rows) error, args ...any) error {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (x recommendRepo) SetFeedback(ctx context.Context, userID, itemID, feedback string, at time.Time) error {
	u, err := ids(userID, itemID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertItemFeedback(ctx, gen.UpsertItemFeedbackParams{
		UserID: u[0], ItemID: u[1], Feedback: feedback, CreatedAt: db.Millis(at)}))
}

func (x recommendRepo) DeleteFeedback(ctx context.Context, userID, itemID string) error {
	u, err := ids(userID, itemID)
	if err != nil {
		return nil // cannot exist
	}
	return mapErr(x.q.DeleteItemFeedback(ctx, gen.DeleteItemFeedbackParams{UserID: u[0], ItemID: u[1]}))
}

func (x recommendRepo) Feedback(ctx context.Context, userID string) ([]domain.ItemFeedback, error) {
	u, err := mustID(userID)
	if err != nil {
		return []domain.ItemFeedback{}, nil
	}
	rows, err := x.q.ListItemFeedback(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.ItemFeedback, len(rows))
	for i, r := range rows {
		out[i] = domain.ItemFeedback{ItemID: r.ItemID.String(), Feedback: r.Feedback, At: db.FromMillis(r.CreatedAt)}
	}
	return out, nil
}
