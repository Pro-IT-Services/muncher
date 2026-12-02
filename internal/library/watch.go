package library

import (
	"context"
	"errors"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Watch-state rules.
const (
	// PlayedAt is the share of the runtime after which an item counts as watched.
	PlayedAt = 0.90
	// MinResumeMs: positions earlier than this are not worth resuming.
	MinResumeMs = 30_000
)

// ErrNotPlayable is returned for progress on a show or season.
var ErrNotPlayable = errors.New("only movies and episodes can be played")

func loadUserData(ctx context.Context, r db.Repos, userID, itemID string) (*domain.UserItemData, error) {
	d, err := r.UserData().Get(ctx, userID, itemID)
	if errors.Is(err, db.ErrNotFound) {
		return &domain.UserItemData{UserID: userID, ItemID: itemID}, nil
	}
	return d, err
}

// ReportProgress records where a user is in an item. durationMs from the
// player is used when the catalogue does not know the runtime yet.
func ReportProgress(ctx context.Context, store db.Store, userID, itemID string, positionMs, durationMs int64) (*domain.UserItemData, error) {
	it, err := store.Items().Get(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if !it.Kind.Playable() {
		return nil, ErrNotPlayable
	}
	dur := durationMs
	if it.RuntimeMs != nil && *it.RuntimeMs > 0 {
		dur = *it.RuntimeMs
	}
	positionMs = max(0, positionMs)
	var out *domain.UserItemData
	err = store.InTx(ctx, func(r db.Repos) error {
		d, err := loadUserData(ctx, r, userID, itemID)
		if err != nil {
			return err
		}
		now := db.Now()
		switch {
		case dur > 0 && float64(positionMs) >= PlayedAt*float64(dur):
			if !d.Played || d.PositionMs > 0 {
				d.PlayCount++ // finished (again)
			}
			d.Played, d.PositionMs = true, 0
		case positionMs < MinResumeMs:
			d.PositionMs = 0
		default:
			d.PositionMs = positionMs
		}
		d.LastPlayedAt, d.UpdatedAt = &now, now
		out = d
		return r.UserData().Upsert(ctx, d)
	})
	return out, err
}

// SetPlayed marks an item watched or unwatched. For a show or season it
// applies to every available episode in it.
func SetPlayed(ctx context.Context, store db.Store, userID, itemID string, played bool) error {
	it, err := store.Items().Get(ctx, itemID)
	if err != nil {
		return err
	}
	targets := []string{it.ID}
	if !it.Kind.Playable() {
		targets, err = episodesUnder(ctx, store, userID, it)
		if err != nil {
			return err
		}
	}
	return store.InTx(ctx, func(r db.Repos) error {
		now := db.Now()
		for _, id := range targets {
			d, err := loadUserData(ctx, r, userID, id)
			if err != nil {
				return err
			}
			if played && !d.Played {
				d.PlayCount++
			}
			d.Played, d.PositionMs, d.UpdatedAt = played, 0, now
			if played {
				d.LastPlayedAt = &now
			}
			if err := r.UserData().Upsert(ctx, d); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetFavorite marks an item as a favourite of the user, or not.
func SetFavorite(ctx context.Context, store db.Store, userID, itemID string, favorite bool) (*domain.UserItemData, error) {
	if _, err := store.Items().Get(ctx, itemID); err != nil {
		return nil, err
	}
	var out *domain.UserItemData
	err := store.InTx(ctx, func(r db.Repos) error {
		d, err := loadUserData(ctx, r, userID, itemID)
		if err != nil {
			return err
		}
		d.Favorite, d.UpdatedAt = favorite, db.Now()
		out = d
		return r.UserData().Upsert(ctx, d)
	})
	return out, err
}

func episodesUnder(ctx context.Context, store db.Store, userID string, it *domain.Item) ([]string, error) {
	children, err := store.Items().ChildCards(ctx, userID, it.ID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range children {
		switch c.Kind {
		case domain.ItemEpisode:
			out = append(out, c.ID)
		case domain.ItemSeason:
			eps, err := store.Items().ChildCards(ctx, userID, c.ID)
			if err != nil {
				return nil, err
			}
			for _, e := range eps {
				out = append(out, e.ID)
			}
		}
	}
	return out, nil
}
