package sqlite

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strings"
	"time"

	msqlite "modernc.org/sqlite"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/smartpl"
)

// Smart playlists. SQL is built here from fixed fragments: a rule picks one
// case of the switches below by its (already checked) field and operator, and
// everything else about it is a bound parameter. The postgres package has the
// same builder with its own placeholders and text matching; keep them in step.
//
// The viewer predicate is the one the item queries use (itemQuery.build), so a
// smart playlist shows what the person could browse and nothing else.

var numSQL = map[string]string{"eq": "=", "ne": "<>", "lt": "<", "lte": "<=", "gt": ">", "gte": ">="}

// smartCond is the SQL for one condition (true or false, never NULL).
func (b *itemQuery) smartCond(c smartpl.Cond, userID string, now time.Time) (string, error) {
	var sql string
	neg := false
	like := func(col string) string { return `ulower(` + col + `) LIKE ` + b.arg(c.Like) + ` ESCAPE '\'` }
	switch c.Op {
	case "is_not", "not_contains":
		neg = true
	}
	switch c.Field {
	case "genre":
		var cmp string
		if c.Op == "contains" || c.Op == "not_contains" {
			cmp = `t.name_norm LIKE ` + b.arg(c.FoldLike) + ` ESCAPE '\'`
		} else {
			cmp = "t.name_norm = " + b.arg(c.Fold)
		}
		sql = `EXISTS (SELECT 1 FROM item_tags it JOIN tags t ON t.id = it.tag_id
		  WHERE it.item_id IN (i.id, i.parent_id) AND t.kind = 'genre' AND ` + cmp + `)`
	case "artist":
		l := b.arg(c.Like)
		sql = `(ulower(ar.title) LIKE ` + l + ` ESCAPE '\' OR EXISTS (SELECT 1 FROM json_each(i.extra, '$.artists') ja
		  WHERE ulower(ja.value) LIKE ` + b.arg(c.Like) + ` ESCAPE '\'))`
	case "album_artist":
		sql = like("ar.title")
	case "album":
		sql = like("al.title")
	case "year":
		sql = b.num("COALESCE(i.year, al.year)", c, 1)
	case "play_count":
		sql = b.num("COALESCE(u.play_count, 0)", c, 1)
	case "length":
		sql = b.num("i.runtime_ms", c, 1000)
	case "added":
		cut := now.Add(-time.Duration(c.N1) * 24 * time.Hour)
		if c.Op == "within" {
			sql = "i.added_at >= " + b.arg(db.Millis(cut))
		} else {
			sql = "i.added_at < " + b.arg(db.Millis(cut))
		}
	case "played":
		cut := now.Add(-time.Duration(c.N1) * 24 * time.Hour)
		if c.Op == "within" {
			sql = "u.last_played_at >= " + b.arg(db.Millis(cut))
		} else {
			sql = "COALESCE(u.last_played_at, 0) < " + b.arg(db.Millis(cut))
		}
	case "rating":
		// The playlist owner's own thumbs, never anyone else's.
		sql = "COALESCE((SELECT ur.rating FROM user_ratings ur WHERE ur.item_id = i.id AND ur.user_id = " + b.arg(userID) + "), 0) = " + b.arg(int64(c.Rating))
	case "favorite":
		sql = "COALESCE(u.is_favorite, FALSE) = " + boolSQL(c.Bool)
	default:
		return "", fmt.Errorf("smart playlist: unknown field")
	}
	sql = "COALESCE(" + sql + ", FALSE)"
	if neg {
		sql = "NOT " + sql
	}
	return "(" + sql + ")", nil
}

// num compares expr, scaled by mul, with the condition's number or range.
func (b *itemQuery) num(expr string, c smartpl.Cond, mul int64) string {
	if c.Op == "between" {
		return "(" + expr + " >= " + b.arg(c.N1*mul) + " AND " + expr + " <= " + b.arg(c.N2*mul) + ")"
	}
	return expr + " " + numSQL[c.Op] + " " + b.arg(c.N1*mul)
}

// smartOrder is the ORDER BY of a plan: one fixed text per sort.
func smartOrder(p *smartpl.Plan) (string, error) {
	dir := " ASC"
	if p.Desc {
		dir = " DESC"
	}
	var o string
	switch p.Sort {
	case "random":
		return "RANDOM()", nil
	case "added":
		o = "i.added_at" + dir
	case "played":
		o = "COALESCE(u.last_played_at, 0)" + dir
	case "title":
		o = "i.sort_title" + dir
	case "artist":
		o = "COALESCE(ar.sort_title, '')" + dir + ", COALESCE(al.year, 0), COALESCE(al.sort_title, ''), COALESCE(i.parent_index_number, 0), COALESCE(i.index_number, 0)"
	case "year":
		o = "COALESCE(i.year, al.year, 0)" + dir + ", i.sort_title"
	case "play_count":
		o = "COALESCE(u.play_count, 0)" + dir + ", i.sort_title"
	default:
		return "", fmt.Errorf("smart playlist: unknown sort")
	}
	return o + ", i.id", nil
}

func (x playlistRepo) Smart(ctx context.Context, userID string, rules domain.SmartRules, now time.Time) ([]domain.SmartHit, error) {
	_, plan, err := smartpl.Compile(rules)
	if err != nil {
		return nil, err
	}
	var b itemQuery
	join := "LEFT JOIN user_item_data u ON u.item_id = i.id AND u.user_id = " + b.arg(userID) +
		" LEFT JOIN items al ON al.id = i.parent_id LEFT JOIN items ar ON ar.id = i.show_id"
	where, _ := b.build(domain.ItemQuery{UserID: userID, Kinds: []domain.ItemKind{domain.ItemTrack}})
	var conds []string
	for _, c := range plan.Conds {
		s, err := b.smartCond(c, userID, now)
		if err != nil {
			return nil, err
		}
		conds = append(conds, s)
	}
	if len(conds) > 0 {
		glue := " AND "
		if plan.Any {
			glue = " OR "
		}
		where += " AND (" + strings.Join(conds, glue) + ")"
	}
	order, err := smartOrder(plan)
	if err != nil {
		return nil, err
	}
	sqlText := "SELECT i.id, COALESCE(i.runtime_ms, 0) FROM items i " + join + " WHERE " + where +
		" ORDER BY " + order + " LIMIT " + b.arg(int64(plan.Limit))
	rows, err := x.raw.QueryContext(ctx, sqlText, b.args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []domain.SmartHit{}
	var total int64
	for rows.Next() {
		var h domain.SmartHit
		if err := rows.Scan(&h.ID, &h.RuntimeMs); err != nil {
			return nil, err
		}
		if plan.MaxMs > 0 && len(out) > 0 && total+h.RuntimeMs > plan.MaxMs {
			break
		}
		total += h.RuntimeMs
		out = append(out, h)
	}
	return out, rows.Err()
}

// ulower is lower() for all of Unicode (SQLite's own only knows ASCII), so a
// text rule ignores case the same way on both databases. The pattern is
// lowered by smartpl; PostgreSQL's lower() follows the database's locale.
func init() {
	msqlite.MustRegisterDeterministicScalarFunction("ulower", 1, func(_ *msqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return strings.ToLower(v), nil
		case []byte:
			return strings.ToLower(string(v)), nil
		}
		return args[0], nil
	})
}
