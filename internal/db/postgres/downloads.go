package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Downloads() db.DownloadRepo  { return downloadRepo(x) }
func (s *Store) Downloads() db.DownloadRepo { return s.rp().Downloads() }

type downloadRepo repos

func toDownload(d gen.Download) *domain.Download {
	return &domain.Download{ID: d.ID.String(), UserID: d.UserID.String(), ItemID: d.ItemID.String(), VersionID: idStr(d.VersionID),
		Quality: d.Quality, State: d.State, Progress: d.Progress, Size: d.Size, Error: d.Error, FileName: d.FileName,
		CreatedAt: db.FromMillis(d.CreatedAt), FinishedAt: tptr(d.FinishedAt), ExpiresAt: tptr(d.ExpiresAt)}
}

func toDownloads(rows []gen.Download) []*domain.Download {
	out := make([]*domain.Download, len(rows))
	for i, d := range rows {
		out[i] = toDownload(d)
	}
	return out
}

func (x downloadRepo) Insert(ctx context.Context, d *domain.Download) error {
	if d.ID == "" {
		d.ID = db.NewID()
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = db.Now()
	}
	if d.State == "" {
		d.State = domain.DownloadQueued
	}
	u, err := ids(d.ID, d.UserID, d.ItemID)
	if err != nil {
		return err
	}
	v, err := optID(d.VersionID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertDownload(ctx, gen.InsertDownloadParams{ID: u[0], UserID: u[1], ItemID: u[2], VersionID: v,
		Quality: d.Quality, State: d.State, FileName: d.FileName, CreatedAt: db.Millis(d.CreatedAt)}))
}

func (x downloadRepo) Get(ctx context.Context, id string) (*domain.Download, error) {
	u, err := mustID(id)
	if err != nil {
		return nil, err
	}
	d, err := x.q.GetDownload(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownload(d), nil
}

func (x downloadRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Download, error) {
	u, err := mustID(userID)
	if err != nil {
		return []*domain.Download{}, nil
	}
	rows, err := x.q.ListUserDownloads(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownloads(rows), nil
}

func (x downloadRepo) InState(ctx context.Context, state string) ([]*domain.Download, error) {
	rows, err := x.q.ListDownloadsInState(ctx, state)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownloads(rows), nil
}

func (x downloadRepo) SetState(ctx context.Context, d *domain.Download) error {
	u, err := mustID(d.ID)
	if err != nil {
		return err
	}
	n, err := x.q.SetDownloadState(ctx, gen.SetDownloadStateParams{State: d.State, Progress: d.Progress, Size: d.Size,
		Error: d.Error, FinishedAt: optMs(d.FinishedAt), ExpiresAt: optMs(d.ExpiresAt), ID: u})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x downloadRepo) SetProgress(ctx context.Context, id string, progress float64) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetDownloadProgress(ctx, gen.SetDownloadProgressParams{Progress: progress, ID: u}))
}

func (x downloadRepo) Delete(ctx context.Context, id string) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.DeleteDownload(ctx, u)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x downloadRepo) Expired(ctx context.Context, now time.Time) ([]*domain.Download, error) {
	rows, err := x.q.ListExpiredDownloads(ctx, optMs(&now))
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownloads(rows), nil
}

func (x downloadRepo) CountActive(ctx context.Context, userID string) (int64, error) {
	u, err := mustID(userID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.CountUserDownloads(ctx, u)
	return n, mapErr(err)
}
