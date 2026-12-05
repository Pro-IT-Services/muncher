package db

import (
	"context"
	"errors"

	"muncher/internal/domain"
)

// ErrTooManyPlaces: the person has as many KOReader places as allowed.
var ErrTooManyPlaces = errors.New("too many documents")

// SetProgressCapped stores KOReader's place in a document unless it is a new
// document and the person has max places already (ErrTooManyPlaces). The
// count and the write happen in one transaction under LockProgress, so
// parallel requests cannot pass the cap.
func SetProgressCapped(ctx context.Context, s Store, p *domain.KOSyncProgress, max int64) error {
	return s.InTx(ctx, func(tx Repos) error {
		if err := tx.BookSync().LockProgress(ctx, p.UserID); err != nil {
			return err
		}
		if _, err := tx.BookSync().GetProgress(ctx, p.UserID, p.Document); errors.Is(err, ErrNotFound) {
			n, err := tx.BookSync().CountProgress(ctx, p.UserID)
			if err != nil {
				return err
			}
			if n >= max {
				return ErrTooManyPlaces
			}
		} else if err != nil {
			return err
		}
		return tx.BookSync().SetProgress(ctx, p)
	})
}
