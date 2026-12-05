package postgres

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"muncher/internal/db/postgres/gen"

	"muncher/internal/domain"
)

// itemQuery builds the WHERE and ORDER BY of ItemRepo.Query. The sqlite
// package has the same builder with its own placeholders; keep them in step.
// Ids are compared as text, so a malformed id simply matches nothing.
type itemQuery struct {
	args []any
}

func (b *itemQuery) arg(v any) string {
	b.args = append(b.args, v)
	n := strconv.Itoa(len(b.args))
	switch v.(type) {
	case string:
		return "CAST($" + n + " AS TEXT)"
	case int:
		return "CAST($" + n + " AS INTEGER)"
	}
	return "$" + n
}

func (b *itemQuery) list(vs []string) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = b.arg(v)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func (b *itemQuery) build(q domain.ItemQuery) (where, order string) {
	user := q.UserID
	w := []string{"i.available = TRUE", `EXISTS (SELECT 1 FROM users v WHERE CAST(v.id AS TEXT) = ` + b.arg(user) + `
	  AND (v.role IN ('owner', 'admin') OR (
	       (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
	                                          WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
	       AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
	              CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))`}
	if len(q.LibraryIDs) > 0 {
		w = append(w, "CAST(i.library_id AS TEXT) IN "+b.list(q.LibraryIDs))
	}
	if q.ParentID != "" {
		if q.Recursive {
			p := b.arg(q.ParentID)
			w = append(w, "(CAST(i.parent_id AS TEXT) = "+p+" OR CAST(i.show_id AS TEXT) = "+b.arg(q.ParentID)+")")
		} else {
			w = append(w, "CAST(i.parent_id AS TEXT) = "+b.arg(q.ParentID))
		}
	}
	if q.TopLevel {
		w = append(w, "(i.kind IN ('movie', 'show', 'artist', 'audiobook', 'book') OR (i.kind IN ('photoalbum', 'photo', 'homevideo') AND i.parent_id IS NULL))")
	}
	if len(q.Kinds) > 0 {
		ks := make([]string, len(q.Kinds))
		for i, k := range q.Kinds {
			ks[i] = string(k)
		}
		w = append(w, "i.kind IN "+b.list(ks))
	}
	if q.IDs != nil {
		if len(q.IDs) == 0 {
			w = append(w, "FALSE")
		} else {
			w = append(w, "CAST(i.id AS TEXT) IN "+b.list(q.IDs))
		}
	}
	if q.Genre != "" {
		w = append(w, `EXISTS (SELECT 1 FROM item_tags it JOIN tags t ON t.id = it.tag_id
		  WHERE it.item_id = CASE WHEN i.kind IN ('season', 'episode') THEN i.show_id ELSE i.id END
		    AND t.kind = 'genre' AND t.name_norm = `+b.arg(q.Genre)+`)`)
	}
	if q.PersonID != "" {
		w = append(w, "EXISTS (SELECT 1 FROM item_people ip WHERE ip.item_id = i.id AND CAST(ip.person_id AS TEXT) = "+b.arg(q.PersonID)+")")
	}
	if q.Favorite != nil {
		w = append(w, "COALESCE(u.is_favorite, FALSE) = "+boolSQL(*q.Favorite))
	}
	if q.Played != nil {
		played := b.played(user)
		if !*q.Played {
			played = "NOT " + played
		}
		w = append(w, played)
	}
	if q.Resumable {
		w = append(w, "COALESCE(u.position_ms, 0) > 0 AND COALESCE(u.played, FALSE) = FALSE")
		// Continue Watching: titles the person hid stay out.
		w = append(w, "NOT EXISTS (SELECT 1 FROM user_hidden_watching h WHERE CAST(h.user_id AS TEXT) = "+b.arg(user)+
			" AND h.item_id = COALESCE(i.show_id, i.id))")
	}
	if len(q.Years) > 0 {
		ys := make([]string, len(q.Years))
		for i, y := range q.Years {
			ys[i] = strconv.Itoa(y)
		}
		w = append(w, "i.year IN ("+strings.Join(ys, ", ")+")")
	}
	if q.NameStartsWith != "" {
		n := len([]rune(q.NameStartsWith))
		w = append(w, "substr(lower(i.sort_title), 1, "+strconv.Itoa(n)+") = "+b.arg(q.NameStartsWith))
	}
	if q.Country != "" || q.Region != "" || q.City != "" {
		pw := []string{"p.item_id = i.id"}
		for _, f := range []struct{ col, v string }{{"country", q.Country}, {"region", q.Region}, {"city", q.City}} {
			if f.v != "" {
				pw = append(pw, "p."+f.col+" = "+b.arg(f.v))
			}
		}
		w = append(w, "EXISTS (SELECT 1 FROM photo_info p WHERE "+strings.Join(pw, " AND ")+")")
	}
	if q.Month != "" {
		w = append(w, "substr(i.premiere_date, 1, 7) = "+b.arg(q.Month))
	}
	dir := " ASC"
	if q.Desc {
		dir = " DESC"
	}
	switch q.Sort {
	case domain.QuerySortAdded:
		order = "i.added_at" + dir
	case domain.QuerySortYear:
		order = "i.year" + dir + ", i.sort_title"
	case domain.QuerySortPremiere:
		order = "COALESCE(i.premiere_date, '')" + dir + ", i.sort_title"
	case domain.QuerySortRating:
		order = "COALESCE(i.community_rating, 0)" + dir + ", i.sort_title"
	case domain.QuerySortPlayed:
		order = "COALESCE(u.last_played_at, 0)" + dir
	case domain.QuerySortRandom:
		order = "RANDOM()"
	case domain.QuerySortIndex:
		order = "COALESCE(i.parent_index_number, i.index_number, 0)" + dir + ", COALESCE(i.index_number, 0)" + dir
	default:
		order = "i.sort_title" + dir
	}
	return strings.Join(w, " AND "), order + ", i.id"
}

// played: the item is played; a show or season when all its episodes are.
func (b *itemQuery) played(user string) string {
	return `(CASE WHEN i.kind IN ('show', 'season') THEN NOT EXISTS (
	  SELECT 1 FROM items e WHERE (e.parent_id = i.id OR e.show_id = i.id) AND e.kind = 'episode' AND e.available = TRUE
	    AND NOT EXISTS (SELECT 1 FROM user_item_data ue WHERE ue.item_id = e.id AND CAST(ue.user_id AS TEXT) = ` + b.arg(user) + ` AND ue.played = TRUE))
	  ELSE COALESCE(u.played, FALSE) = TRUE END)`
}

func boolSQL(b bool) string {
	if b {
		return "TRUE"
	}
	return "FALSE"
}

func (x itemRepo) Query(ctx context.Context, q domain.ItemQuery) ([]string, int64, error) {
	var b itemQuery
	join := "LEFT JOIN user_item_data u ON u.item_id = i.id AND CAST(u.user_id AS TEXT) = " + b.arg(q.UserID)
	where, order := b.build(q)
	from := " FROM items i " + join + " WHERE " + where
	var total int64
	if err := x.raw.QueryRow(ctx, "SELECT COUNT(*)"+from, b.args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	sqlText := "SELECT CAST(i.id AS TEXT)" + from + " ORDER BY " + order
	args := b.args
	if q.Limit > 0 {
		n := len(args)
		sqlText += " LIMIT $" + strconv.Itoa(n+1) + " OFFSET $" + strconv.Itoa(n+2)
		args = append(append([]any{}, args...), q.Limit, q.Offset)
	}
	rows, err := x.raw.Query(ctx, sqlText, args...)
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, total, nil
}

func (x itemRepo) Cards(ctx context.Context, userID string, idList []string) ([]*domain.ItemCard, error) {
	var found []uuid.UUID
	for _, s := range idList {
		if u, ok := pid(s); ok {
			found = append(found, u)
		}
	}
	if len(found) == 0 {
		return []*domain.ItemCard{}, nil
	}
	uid, _ := pid(userID)
	cards, err := x.q.ListCardsByIDs(ctx, gen.ListCardsByIDsParams{UserID: uid, Ids: found})
	if err != nil {
		return nil, mapErr(err)
	}
	rank := make(map[string]int, len(found))
	for i, id := range found {
		rank[id.String()] = i
	}
	out := make([]*domain.ItemCard, len(cards))
	for i, r := range cards {
		out[i] = cardRow{r.ID, r.Kind, r.Title, r.SortTitle, r.Year, r.IndexNumber, r.ParentIndexNumber,
			r.RuntimeMs, r.AddedAt, r.ShowID, r.Played, r.PositionMs, r.EpisodeCount, r.UnplayedCount,
			r.PosterID, r.BackdropID}.card()
	}
	sort.Slice(out, func(a, b int) bool { return rank[out[a].ID] < rank[out[b].ID] })
	return out, nil
}
