package sqlite

import (
	"context"
	"errors"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Imports() db.ImportRepo  { return importRepo(x) }
func (s *Store) Imports() db.ImportRepo { return s.rp().Imports() }

type importRepo repos

func importRunOf(r gen.ImportRun) *domain.ImportRun {
	return &domain.ImportRun{ID: r.ID, SourceKind: r.SourceKind, SourceKey: r.SourceKey, Label: r.Label,
		Settings: r.Settings, State: r.State, Report: r.Report, Error: r.Error, JobID: r.JobID,
		CreatedBy: r.CreatedBy.String, CreatedAt: db.FromMillis(r.CreatedAt), UpdatedAt: db.FromMillis(r.UpdatedAt),
		FinishedAt: tptr(r.FinishedAt)}
}

func (x importRepo) InsertRun(ctx context.Context, r *domain.ImportRun) error {
	return mapErr(x.w.InsertImportRun(ctx, gen.InsertImportRunParams{
		ID: r.ID, SourceKind: r.SourceKind, SourceKey: r.SourceKey, Label: r.Label, Settings: r.Settings,
		State: r.State, Report: r.Report, Error: r.Error, JobID: r.JobID, CreatedBy: nstr(r.CreatedBy),
		CreatedAt: db.Millis(r.CreatedAt), UpdatedAt: db.Millis(r.UpdatedAt), FinishedAt: nms(r.FinishedAt),
	}))
}

func (x importRepo) GetRun(ctx context.Context, id string) (*domain.ImportRun, error) {
	r, err := x.r.GetImportRun(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return importRunOf(r), nil
}

func (x importRepo) ListRuns(ctx context.Context, limit int) ([]*domain.ImportRun, error) {
	rows, err := x.r.ListImportRuns(ctx, int64(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ImportRun, len(rows))
	for i, r := range rows {
		out[i] = importRunOf(r)
	}
	return out, nil
}

func (x importRepo) UpdateRun(ctx context.Context, r *domain.ImportRun) error {
	n, err := x.w.UpdateImportRun(ctx, gen.UpdateImportRunParams{
		SourceKey: r.SourceKey, Label: r.Label, Settings: r.Settings, State: r.State, Report: r.Report,
		Error: r.Error, JobID: r.JobID, UpdatedAt: db.Millis(r.UpdatedAt), FinishedAt: nms(r.FinishedAt), ID: r.ID,
	})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x importRepo) DeleteRun(ctx context.Context, id string) error {
	n, err := x.w.DeleteImportRun(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x importRepo) Link(ctx context.Context, sourceKey, sourcePlaylist, userID string) (string, error) {
	id, err := x.r.GetImportLink(ctx, gen.GetImportLinkParams{SourceKey: sourceKey, SourcePlaylist: sourcePlaylist, UserID: userID})
	return id, mapErr(err)
}

func (x importRepo) SetLink(ctx context.Context, l *domain.ImportLink) error {
	return mapErr(x.w.UpsertImportLink(ctx, gen.UpsertImportLinkParams{
		SourceKey: l.SourceKey, SourcePlaylist: l.SourcePlaylist, UserID: l.UserID, PlaylistID: l.PlaylistID,
		UpdatedAt: db.Millis(l.UpdatedAt),
	}))
}

func (x importRepo) CountLinks(ctx context.Context, sourceKey string) (int64, error) {
	n, err := x.r.CountImportLinks(ctx, sourceKey)
	return n, mapErr(err)
}

func (x importRepo) Catalog(ctx context.Context) (*domain.ImportCatalog, error) {
	items, err := x.r.ImportCatalogItems(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	ids, err := x.r.ImportCatalogExternalIDs(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	paths, err := x.r.ImportCatalogPaths(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	c := &domain.ImportCatalog{
		Items:       make([]domain.ImportCatalogItem, len(items)),
		ExternalIDs: make([]domain.ImportExternalID, len(ids)),
		Paths:       make([]domain.ImportPath, len(paths)),
	}
	for i, r := range items {
		c.Items[i] = domain.ImportCatalogItem{ID: r.ID, Kind: domain.ItemKind(r.Kind), Title: r.Title,
			OriginalTitle: r.OriginalTitle, Year: intp(r.Year), ShowID: r.ShowID.String, Season: intp(r.ParentIndexNumber),
			Episode: intp(r.IndexNumber), EpisodeEnd: intp(r.IndexNumberEnd), RuntimeMs: int64p(r.RuntimeMs)}
	}
	for i, r := range ids {
		c.ExternalIDs[i] = domain.ImportExternalID{ItemID: r.ItemID, Provider: r.Provider, Value: r.ExternalID}
	}
	for i, r := range paths {
		c.Paths[i] = domain.ImportPath{ItemID: r.ItemID, Path: r.Path}
	}
	return c, nil
}

func (x importRepo) SetJob(ctx context.Context, id, jobID string) error {
	_, err := x.w.SetImportRunJob(ctx, gen.SetImportRunJobParams{JobID: jobID, ID: id})
	return mapErr(err)
}

func (x importRepo) BusyRuns(ctx context.Context) ([]*domain.ImportRun, error) {
	rows, err := x.r.ListBusyImportRuns(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ImportRun, len(rows))
	for i, r := range rows {
		out[i] = importRunOf(r)
	}
	return out, nil
}

// WriteUserData writes only if the row is still as seen, like PostgreSQL's
// conditional write. SQLite runs one writing transaction at a time, so
// reading the row again here, in the caller's transaction, is enough.
func (x importRepo) WriteUserData(ctx context.Context, next, seen *domain.UserItemData) (bool, error) {
	cur, err := userDataRepo(x).Get(ctx, next.UserID, next.ItemID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		if seen != nil {
			return false, nil
		}
	case err != nil:
		return false, err
	case seen == nil || !sameUserData(cur, seen):
		return false, nil
	}
	if err := userDataRepo(x).Upsert(ctx, next); err != nil {
		return false, err
	}
	return true, nil
}

func sameUserData(a, b *domain.UserItemData) bool {
	if a.Played != b.Played || a.PlayCount != b.PlayCount || a.PositionMs != b.PositionMs || a.Favorite != b.Favorite ||
		db.Millis(a.UpdatedAt) != db.Millis(b.UpdatedAt) || (a.LastPlayedAt == nil) != (b.LastPlayedAt == nil) {
		return false
	}
	return a.LastPlayedAt == nil || db.Millis(*a.LastPlayedAt) == db.Millis(*b.LastPlayedAt)
}

func (x importRepo) AddRating(ctx context.Context, userID, itemID string, rating int, at time.Time) (bool, error) {
	n, err := x.w.AddImportRating(ctx, gen.AddImportRatingParams{UserID: userID, ItemID: itemID, Rating: int64(rating),
		UpdatedAt: db.Millis(at)})
	return n > 0, mapErr(err)
}
