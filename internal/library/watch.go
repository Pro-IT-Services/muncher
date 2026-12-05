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

// ErrNotPlayable is returned for progress on a show, season, album or artist.
var ErrNotPlayable = errors.New("only movies, episodes and tracks can be played")

// A track counts as listened to after half of it or four minutes, whichever
// comes first (the usual scrobbling rule).
const listenedMs = 4 * 60_000

// Listened records that a user played a track up to positionMs: a play when
// that is far enough in. Songs are not resumed, so no position is kept.
func Listened(ctx context.Context, store db.Store, userID, itemID string, positionMs, durationMs int64) (*domain.UserItemData, error) {
	it, err := store.Items().Get(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if it.Kind != domain.ItemTrack {
		return nil, ErrNotPlayable
	}
	dur := durationMs
	if it.RuntimeMs != nil && *it.RuntimeMs > 0 {
		dur = *it.RuntimeMs
	}
	var out *domain.UserItemData
	err = store.InTx(ctx, func(r db.Repos) error {
		d, err := loadUserData(ctx, r, userID, itemID)
		if err != nil {
			return err
		}
		now := db.Now()
		if positionMs >= listenedMs || (dur > 0 && positionMs*2 >= dur) {
			d.PlayCount++
			d.Played = true
			d.LastPlayedAt = &now
		}
		d.PositionMs, d.UpdatedAt = 0, now
		out = d
		return r.UserData().Upsert(ctx, d)
	})
	return out, err
}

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
	if it.Kind == domain.ItemTrack {
		// Progress on a song changes nothing: plays count when it stops.
		return loadUserData(ctx, store, userID, itemID)
	}
	if !it.Kind.Playable() && it.Kind != domain.ItemAudiobook {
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
		finished := dur > 0 && float64(positionMs) >= PlayedAt*float64(dur)
		if it.Kind == domain.ItemAudiobook {
			// Hours long, with credits at the end: finished in its last two
			// minutes (or last twentieth, for a short one).
			finished = dur > 0 && positionMs >= dur-min(2*60_000, dur/20)
		}
		switch {
		case finished:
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
		// Playing a title brings it back to Continue Watching if it was hidden.
		if it.Kind == domain.ItemMovie || it.Kind == domain.ItemEpisode {
			top := it.ID
			if it.ShowID != "" {
				top = it.ShowID
			}
			if hidden, err := r.UserData().Hidden(ctx, userID, top); err != nil {
				return err
			} else if hidden {
				if err := r.UserData().SetHidden(ctx, userID, top, false, now); err != nil {
					return err
				}
			}
		}
		return r.UserData().Upsert(ctx, d)
	})
	return out, err
}

// ErrNotReadable is returned for reading progress on something not a book.
var ErrNotReadable = errors.New("only books are read")

// SaveReading records where a user is in a book (locator, JSON chosen by
// the reader) and whether they finished it.
func SaveReading(ctx context.Context, store db.Store, userID, itemID, locator string, finished bool) (*domain.UserItemData, error) {
	it, err := store.Items().Get(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if it.Kind != domain.ItemBook {
		return nil, ErrNotReadable
	}
	var out *domain.UserItemData
	err = store.InTx(ctx, func(r db.Repos) error {
		d, err := loadUserData(ctx, r, userID, itemID)
		if err != nil {
			return err
		}
		now := db.Now()
		if finished && !d.Played {
			d.PlayCount++
		}
		if finished {
			d.Played = true
		}
		d.Locator, d.LastPlayedAt, d.UpdatedAt = locator, &now, now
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
	if !it.Kind.HasFiles() {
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

// episodesUnder lists the available episodes of a show or season, or the
// tracks of an artist or album.
func episodesUnder(ctx context.Context, store db.Store, userID string, it *domain.Item) ([]string, error) {
	ids, _, err := store.Items().Query(ctx, domain.ItemQuery{UserID: userID, ParentID: it.ID, Recursive: true,
		Kinds: []domain.ItemKind{domain.ItemEpisode, domain.ItemTrack}})
	return ids, err
}
