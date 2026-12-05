package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

// Home and watching: hidden titles, Next Up, ratings and the watchlist. The
// sqlite package has the same; keep them in step.

func (x userDataRepo) SetHidden(ctx context.Context, userID, itemID string, hidden bool, at time.Time) error {
	u, err := ids(userID, itemID)
	if err != nil {
		if !hidden {
			return nil // cannot exist
		}
		return err
	}
	if hidden {
		return mapErr(x.q.UpsertHiddenWatching(ctx, gen.UpsertHiddenWatchingParams{
			UserID: u[0], ItemID: u[1], HiddenAt: db.Millis(at)}))
	}
	return mapErr(x.q.DeleteHiddenWatching(ctx, gen.DeleteHiddenWatchingParams{UserID: u[0], ItemID: u[1]}))
}

func (x userDataRepo) Hidden(ctx context.Context, userID, itemID string) (bool, error) {
	u, err := ids(userID, itemID)
	if err != nil {
		return false, nil
	}
	n, err := x.q.CountHiddenWatching(ctx, gen.CountHiddenWatchingParams{UserID: u[0], ItemID: u[1]})
	return n > 0, mapErr(err)
}

func (x itemRepo) NextUp(ctx context.Context, userID string, since time.Time, limit int) ([]*domain.ItemCard, error) {
	uid, ok := pid(userID)
	if !ok {
		return []*domain.ItemCard{}, nil
	}
	rows, err := x.q.ListNextUp(ctx, gen.ListNextUpParams{UserID: uid, Since: msPtr(since), RowLimit: int32(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	if len(rows) == 0 {
		return []*domain.ItemCard{}, nil
	}
	epIDs := make([]string, len(rows))
	showIDs := make([]string, len(rows))
	for i, r := range rows {
		epIDs[i], showIDs[i] = r.EpisodeID.String(), idStr(r.ShowID)
	}
	cards, err := x.Cards(ctx, userID, epIDs)
	if err != nil {
		return nil, err
	}
	shows, err := x.Cards(ctx, userID, showIDs)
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
		c := byID[r.EpisodeID.String()]
		if c == nil {
			continue
		}
		t := db.FromMillis(r.LastPlayedAt)
		c.LastPlayedAt, c.ShowTitle = &t, titles[idStr(r.ShowID)]
		out = append(out, c)
	}
	return out, nil
}

// ── ratings ──────────────────────────────────────────────────────────────

func (x recommendRepo) SetRating(ctx context.Context, userID, itemID string, rating int, at time.Time) error {
	u, err := ids(userID, itemID)
	if err != nil {
		if rating == 0 {
			return nil // cannot exist
		}
		return err
	}
	if rating == 0 {
		return mapErr(x.q.DeleteUserRating(ctx, gen.DeleteUserRatingParams{UserID: u[0], ItemID: u[1]}))
	}
	return mapErr(x.q.UpsertUserRating(ctx, gen.UpsertUserRatingParams{
		UserID: u[0], ItemID: u[1], Rating: int16(rating), UpdatedAt: db.Millis(at)}))
}

func (x recommendRepo) Rating(ctx context.Context, userID, itemID string) (int, error) {
	u, err := ids(userID, itemID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.GetUserRating(ctx, gen.GetUserRatingParams{UserID: u[0], ItemID: u[1]})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return int(n), mapErr(err)
}

func (x recommendRepo) Ratings(ctx context.Context, userID string) ([]domain.ItemRating, error) {
	q := `SELECT CAST(r.user_id AS TEXT), CAST(r.item_id AS TEXT), r.rating, r.updated_at
	FROM user_ratings r JOIN items i ON i.id = r.item_id`
	args := []any{}
	if userID != "" {
		u, err := mustID(userID)
		if err != nil {
			return nil, nil
		}
		// One person's own thumbs, of every kind (apps show them on episodes).
		q += " WHERE r.user_id = $1"
		args = append(args, u)
	} else {
		q += " WHERE i.kind IN ('movie', 'show')" // the taste model: movies and shows
	}
	var out []domain.ItemRating
	err := recRows(ctx, x.raw, q, func(r pgx.Rows) error {
		var v domain.ItemRating
		var rating int16
		var at int64
		if err := r.Scan(&v.UserID, &v.ItemID, &rating, &at); err != nil {
			return err
		}
		v.Rating, v.At = int(rating), db.FromMillis(at)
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
	e := &domain.WatchlistEntry{ID: r.ID.String(), UserID: r.UserID.String(), Kind: domain.ItemKind(r.Kind),
		ItemID: idStr(r.ItemID), Title: r.Title, PosterURL: r.PosterUrl, AddedAt: db.FromMillis(r.AddedAt),
		LinkedAt: tptr(r.LinkedAt)}
	if r.TmdbID != nil {
		e.TmdbID = int(*r.TmdbID)
	}
	if y := fromI32(r.Year); y != nil {
		e.Year = *y
	}
	return e
}

func (x watchlistRepo) List(ctx context.Context, userID string) ([]*domain.WatchlistEntry, error) {
	u, err := mustID(userID)
	if err != nil {
		return []*domain.WatchlistEntry{}, nil
	}
	rows, err := x.q.ListWatchlist(ctx, u)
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
	u, err := mustID(userID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.CountWatchlist(ctx, u)
	return n, mapErr(err)
}

func tmdbArg(id int) *int32 {
	if id <= 0 {
		return nil
	}
	n := int32(id)
	return &n
}

func (x watchlistRepo) Add(ctx context.Context, e *domain.WatchlistEntry, limit int) error {
	if e.ID == "" {
		e.ID = db.NewID()
	}
	if e.AddedAt.IsZero() {
		e.AddedAt = db.Now()
	}
	uid, err := mustID(e.UserID)
	if err != nil {
		return err
	}
	eid, err := mustID(e.ID)
	if err != nil {
		return err
	}
	item, err := optID(e.ItemID)
	if err != nil {
		return err
	}
	// One add at a time per person (held until the transaction ends), so
	// the count below is the count when the entry goes in.
	if _, err := x.raw.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", e.UserID); err != nil {
		return mapErr(err)
	}
	if limit > 0 {
		n, err := x.q.CountWatchlist(ctx, uid)
		if err != nil {
			return mapErr(err)
		}
		if n >= int64(limit) {
			var have int64
			if item != nil {
				have, err = x.q.CountWatchlistItem(ctx, gen.CountWatchlistItemParams{UserID: uid, ItemID: item})
			} else {
				have, err = x.q.CountWatchlistTmdb(ctx, gen.CountWatchlistTmdbParams{UserID: uid, Kind: string(e.Kind), TmdbID: tmdbArg(e.TmdbID)})
			}
			if err != nil {
				return mapErr(err)
			}
			if have == 0 {
				return db.ErrWatchlistFull
			}
			return nil
		}
	}
	if item != nil && e.TmdbID > 0 {
		if _, err := x.q.DeleteWatchlistWaiting(ctx, gen.DeleteWatchlistWaitingParams{
			UserID: uid, Kind: string(e.Kind), TmdbID: tmdbArg(e.TmdbID)}); err != nil {
			return mapErr(err)
		}
	}
	var year *int32
	if e.Year != 0 {
		year = i32(&e.Year)
	}
	return mapErr(x.q.InsertWatchlistEntry(ctx, gen.InsertWatchlistEntryParams{
		ID: eid, UserID: uid, Kind: string(e.Kind), ItemID: item, TmdbID: tmdbArg(e.TmdbID),
		Title: e.Title, Year: year, PosterUrl: e.PosterURL, AddedAt: db.Millis(e.AddedAt), LinkedAt: optMs(e.LinkedAt)}))
}

func (x watchlistRepo) RemoveItem(ctx context.Context, userID, itemID string) (bool, error) {
	u, err := ids(userID, itemID)
	if err != nil {
		return false, nil
	}
	n, err := x.q.DeleteWatchlistByItem(ctx, gen.DeleteWatchlistByItemParams{UserID: u[0], ItemID: &u[1]})
	return n > 0, mapErr(err)
}

func (x watchlistRepo) RemoveTmdb(ctx context.Context, userID string, kind domain.ItemKind, tmdbID int) (bool, error) {
	u, err := mustID(userID)
	if err != nil {
		return false, nil
	}
	n, err := x.q.DeleteWatchlistByTmdb(ctx, gen.DeleteWatchlistByTmdbParams{UserID: u, Kind: string(kind), TmdbID: tmdbArg(tmdbID)})
	return n > 0, mapErr(err)
}

func (x watchlistRepo) Has(ctx context.Context, userID, itemID string) (bool, error) {
	u, err := ids(userID, itemID)
	if err != nil {
		return false, nil
	}
	n, err := x.q.CountWatchlistItem(ctx, gen.CountWatchlistItemParams{UserID: u[0], ItemID: &u[1]})
	return n > 0, mapErr(err)
}

func (x watchlistRepo) Arrivals(ctx context.Context, userID string) ([]domain.WatchlistArrival, error) {
	var out []domain.WatchlistArrival
	if userID == "" {
		rows, err := x.q.ListWatchlistArrivals(ctx)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, r := range rows {
			out = append(out, domain.WatchlistArrival{EntryID: r.EntryID.String(), UserID: r.UserID.String(), Title: r.Title,
				ItemID: r.ItemID.String()})
		}
		return out, nil
	}
	uid, err := mustID(userID)
	if err != nil {
		return nil, nil
	}
	rows, err := x.q.ListWatchlistArrivalsForUser(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range rows {
		out = append(out, domain.WatchlistArrival{EntryID: r.EntryID.String(), UserID: r.UserID.String(), Title: r.Title,
			ItemID: r.ItemID.String()})
	}
	return out, nil
}

func (x watchlistRepo) Link(ctx context.Context, entryID, itemID string, at time.Time) (bool, error) {
	u, err := ids(entryID, itemID)
	if err != nil {
		return false, nil
	}
	n, err := x.q.LinkWatchlistEntry(ctx, gen.LinkWatchlistEntryParams{ItemID: &u[1], LinkedAt: msPtr(at), ID: u[0]})
	if err != nil {
		return false, mapErr(err)
	}
	if n > 0 {
		return true, nil
	}
	// Not linked: gone, or the person has the title already. Drop the
	// waiting entry in the second case.
	_, err = x.q.DeleteWaitingWatchlistEntry(ctx, u[0])
	return false, mapErr(err)
}
