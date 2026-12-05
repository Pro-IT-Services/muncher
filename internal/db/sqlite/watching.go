package sqlite

import (
	"context"
	"database/sql"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

// Home and watching: hidden titles, Next Up, ratings and the watchlist. The
// postgres package has the same; keep them in step.

func (x userDataRepo) SetHidden(ctx context.Context, userID, itemID string, hidden bool, at time.Time) error {
	if hidden {
		return mapErr(x.w.UpsertHiddenWatching(ctx, gen.UpsertHiddenWatchingParams{
			UserID: userID, ItemID: itemID, HiddenAt: db.Millis(at)}))
	}
	return mapErr(x.w.DeleteHiddenWatching(ctx, gen.DeleteHiddenWatchingParams{UserID: userID, ItemID: itemID}))
}

func (x userDataRepo) Hidden(ctx context.Context, userID, itemID string) (bool, error) {
	n, err := x.r.CountHiddenWatching(ctx, gen.CountHiddenWatchingParams{UserID: userID, ItemID: itemID})
	return n > 0, mapErr(err)
}

func (x itemRepo) NextUp(ctx context.Context, userID string, since time.Time, limit int) ([]*domain.ItemCard, error) {
	rows, err := x.r.ListNextUp(ctx, gen.ListNextUpParams{UserID: userID, Since: ms(since), RowLimit: int64(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	if len(rows) == 0 {
		return []*domain.ItemCard{}, nil
	}
	epIDs := make([]string, len(rows))
	showIDs := make([]string, len(rows))
	for i, r := range rows {
		epIDs[i], showIDs[i] = r.EpisodeID, r.ShowID.String
	}
	cards, err := metadataRepo(x).cardsInOrder(ctx, userID, epIDs)
	if err != nil {
		return nil, err
	}
	shows, err := metadataRepo(x).cardsInOrder(ctx, userID, showIDs)
	if err != nil {
		return nil, err
	}
	titles := make(map[string]string, len(shows))
	for _, s := range shows {
		titles[s.ID] = s.Title
	}
	byID := make(map[string]*domain.ItemCard, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}
	out := make([]*domain.ItemCard, 0, len(rows))
	for _, r := range rows {
		c := byID[r.EpisodeID]
		if c == nil {
			continue
		}
		t := db.FromMillis(r.LastPlayedAt)
		c.LastPlayedAt, c.ShowTitle = &t, titles[r.ShowID.String]
		out = append(out, c)
	}
	return out, nil
}

// ── ratings ──────────────────────────────────────────────────────────────

func (x recommendRepo) SetRating(ctx context.Context, userID, itemID string, rating int, at time.Time) error {
	if rating == 0 {
		return mapErr(x.w.DeleteUserRating(ctx, gen.DeleteUserRatingParams{UserID: userID, ItemID: itemID}))
	}
	return mapErr(x.w.UpsertUserRating(ctx, gen.UpsertUserRatingParams{
		UserID: userID, ItemID: itemID, Rating: int64(rating), UpdatedAt: db.Millis(at)}))
}

func (x recommendRepo) Rating(ctx context.Context, userID, itemID string) (int, error) {
	n, err := x.r.GetUserRating(ctx, gen.GetUserRatingParams{UserID: userID, ItemID: itemID})
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return int(n), mapErr(err)
}

func (x recommendRepo) Ratings(ctx context.Context, userID string) ([]domain.ItemRating, error) {
	q := `SELECT CAST(r.user_id AS TEXT), CAST(r.item_id AS TEXT), r.rating, r.updated_at
	FROM user_ratings r JOIN items i ON i.id = r.item_id`
	args := []any{}
	if userID != "" {
		// One person's own thumbs, of every kind (apps show them on episodes).
		q += " WHERE r.user_id = ?"
		args = append(args, userID)
	} else {
		q += " WHERE i.kind IN ('movie', 'show')" // the taste model: movies and shows
	}
	var out []domain.ItemRating
	err := recRows(ctx, x.raw, q, func(r *sql.Rows) error {
		var v domain.ItemRating
		var at int64
		if err := r.Scan(&v.UserID, &v.ItemID, &v.Rating, &at); err != nil {
			return err
		}
		v.At = db.FromMillis(at)
		out = append(out, v)
		return nil
	}, args...)
	return out, err
}

// ── watchlist ────────────────────────────────────────────────────────────

func (x repos) Watchlist() db.WatchlistRepo  { return watchlistRepo(x) }
func (s *Store) Watchlist() db.WatchlistRepo { return s.rp().Watchlist() }

type watchlistRepo repos

func toWatchlist(r gen.UserWatchlist) *domain.WatchlistEntry {
	e := &domain.WatchlistEntry{ID: r.ID, UserID: r.UserID, Kind: domain.ItemKind(r.Kind), ItemID: r.ItemID.String,
		Title: r.Title, PosterURL: r.PosterUrl, AddedAt: db.FromMillis(r.AddedAt), LinkedAt: tptr(r.LinkedAt)}
	if r.TmdbID.Valid {
		e.TmdbID = int(r.TmdbID.Int64)
	}
	if y := intp(r.Year); y != nil {
		e.Year = *y
	}
	return e
}

func (x watchlistRepo) List(ctx context.Context, userID string) ([]*domain.WatchlistEntry, error) {
	rows, err := x.r.ListWatchlist(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.WatchlistEntry, len(rows))
	for i, r := range rows {
		out[i] = toWatchlist(r)
	}
	return out, nil
}

func (x watchlistRepo) Count(ctx context.Context, userID string) (int64, error) {
	n, err := x.r.CountWatchlist(ctx, userID)
	return n, mapErr(err)
}

func tmdbArg(id int) sql.NullInt64 { return sql.NullInt64{Int64: int64(id), Valid: id > 0} }

func (x watchlistRepo) Add(ctx context.Context, e *domain.WatchlistEntry, limit int) error {
	// Writes are serialised, so inside a transaction the count holds.
	n, err := x.r.CountWatchlist(ctx, e.UserID)
	if err != nil {
		return mapErr(err)
	}
	if limit > 0 && n >= int64(limit) {
		var have int64
		if e.ItemID != "" {
			have, err = x.r.CountWatchlistItem(ctx, gen.CountWatchlistItemParams{UserID: e.UserID, ItemID: nstr(e.ItemID)})
		} else {
			have, err = x.r.CountWatchlistTmdb(ctx, gen.CountWatchlistTmdbParams{UserID: e.UserID, Kind: string(e.Kind), TmdbID: tmdbArg(e.TmdbID)})
		}
		if err != nil {
			return mapErr(err)
		}
		if have == 0 {
			return db.ErrWatchlistFull
		}
		return nil
	}
	if e.ID == "" {
		e.ID = db.NewID()
	}
	if e.AddedAt.IsZero() {
		e.AddedAt = db.Now()
	}
	if e.ItemID != "" && e.TmdbID > 0 {
		if _, err := x.w.DeleteWatchlistWaiting(ctx, gen.DeleteWatchlistWaitingParams{
			UserID: e.UserID, Kind: string(e.Kind), TmdbID: tmdbArg(e.TmdbID)}); err != nil {
			return mapErr(err)
		}
	}
	year := e.Year
	return mapErr(x.w.InsertWatchlistEntry(ctx, gen.InsertWatchlistEntryParams{
		ID: e.ID, UserID: e.UserID, Kind: string(e.Kind), ItemID: nstr(e.ItemID), TmdbID: tmdbArg(e.TmdbID),
		Title: e.Title, Year: nint(optInt(year)), PosterUrl: e.PosterURL, AddedAt: db.Millis(e.AddedAt), LinkedAt: nms(e.LinkedAt)}))
}

func optInt(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

func (x watchlistRepo) RemoveItem(ctx context.Context, userID, itemID string) (bool, error) {
	n, err := x.w.DeleteWatchlistByItem(ctx, gen.DeleteWatchlistByItemParams{UserID: userID, ItemID: nstr(itemID)})
	return n > 0, mapErr(err)
}

func (x watchlistRepo) RemoveTmdb(ctx context.Context, userID string, kind domain.ItemKind, tmdbID int) (bool, error) {
	n, err := x.w.DeleteWatchlistByTmdb(ctx, gen.DeleteWatchlistByTmdbParams{UserID: userID, Kind: string(kind), TmdbID: tmdbArg(tmdbID)})
	return n > 0, mapErr(err)
}

func (x watchlistRepo) Has(ctx context.Context, userID, itemID string) (bool, error) {
	n, err := x.r.CountWatchlistItem(ctx, gen.CountWatchlistItemParams{UserID: userID, ItemID: nstr(itemID)})
	return n > 0, mapErr(err)
}

func (x watchlistRepo) Arrivals(ctx context.Context, userID string) ([]domain.WatchlistArrival, error) {
	var out []domain.WatchlistArrival
	if userID == "" {
		rows, err := x.r.ListWatchlistArrivals(ctx)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, r := range rows {
			out = append(out, domain.WatchlistArrival{EntryID: r.EntryID, UserID: r.UserID, Title: r.Title, ItemID: r.ItemID})
		}
		return out, nil
	}
	rows, err := x.r.ListWatchlistArrivalsForUser(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range rows {
		out = append(out, domain.WatchlistArrival{EntryID: r.EntryID, UserID: r.UserID, Title: r.Title, ItemID: r.ItemID})
	}
	return out, nil
}

func (x watchlistRepo) Link(ctx context.Context, entryID, itemID string, at time.Time) (bool, error) {
	n, err := x.w.LinkWatchlistEntry(ctx, gen.LinkWatchlistEntryParams{ItemID: nstr(itemID), LinkedAt: ms(at), ID: entryID})
	if err != nil {
		return false, mapErr(err)
	}
	if n > 0 {
		return true, nil
	}
	// Not linked: gone, or the person has the title already. Drop the
	// waiting entry in the second case.
	_, err = x.w.DeleteWaitingWatchlistEntry(ctx, entryID)
	return false, mapErr(err)
}
