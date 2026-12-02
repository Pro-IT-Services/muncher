package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Downloads() db.DownloadRepo  { return downloadRepo(x) }
func (s *Store) Downloads() db.DownloadRepo { return s.rp().Downloads() }

type downloadRepo repos

func toDownload(d gen.Download) *domain.Download {
	return &domain.Download{ID: d.ID, UserID: d.UserID, ItemID: d.ItemID, VersionID: d.VersionID.String, Quality: d.Quality,
		State: d.State, Progress: d.Progress, Size: int64p(d.Size), Error: d.Error, FileName: d.FileName,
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
	return mapErr(x.w.InsertDownload(ctx, gen.InsertDownloadParams{ID: d.ID, UserID: d.UserID, ItemID: d.ItemID,
		VersionID: nstr(d.VersionID), Quality: d.Quality, State: d.State, FileName: d.FileName, CreatedAt: db.Millis(d.CreatedAt)}))
}

func (x downloadRepo) Get(ctx context.Context, id string) (*domain.Download, error) {
	d, err := x.r.GetDownload(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownload(d), nil
}

func (x downloadRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Download, error) {
	rows, err := x.r.ListUserDownloads(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownloads(rows), nil
}

func (x downloadRepo) InState(ctx context.Context, state string) ([]*domain.Download, error) {
	rows, err := x.r.ListDownloadsInState(ctx, state)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownloads(rows), nil
}

func (x downloadRepo) SetState(ctx context.Context, d *domain.Download) error {
	n, err := x.w.SetDownloadState(ctx, gen.SetDownloadStateParams{State: d.State, Progress: d.Progress, Size: nint64(d.Size),
		Error: d.Error, FinishedAt: nms(d.FinishedAt), ExpiresAt: nms(d.ExpiresAt), ID: d.ID})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x downloadRepo) SetProgress(ctx context.Context, id string, progress float64) error {
	return mapErr(x.w.SetDownloadProgress(ctx, gen.SetDownloadProgressParams{Progress: progress, ID: id}))
}

func (x downloadRepo) Delete(ctx context.Context, id string) error {
	n, err := x.w.DeleteDownload(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x downloadRepo) Expired(ctx context.Context, now time.Time) ([]*domain.Download, error) {
	rows, err := x.r.ListExpiredDownloads(ctx, nms(&now))
	if err != nil {
		return nil, mapErr(err)
	}
	return toDownloads(rows), nil
}

func (x downloadRepo) CountActive(ctx context.Context, userID string) (int64, error) {
	n, err := x.r.CountUserDownloads(ctx, userID)
	return n, mapErr(err)
}
