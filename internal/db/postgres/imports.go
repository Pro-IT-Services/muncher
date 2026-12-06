package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Imports() db.ImportRepo  { return importRepo(x) }
func (s *Store) Imports() db.ImportRepo { return s.rp().Imports() }

type importRepo repos

func importRunOf(r gen.ImportRun) *domain.ImportRun {
	return &domain.ImportRun{ID: r.ID.String(), SourceKind: r.SourceKind, SourceKey: r.SourceKey, Label: r.Label,
		Settings: r.Settings, State: r.State, Report: r.Report, Error: r.Error, JobID: r.JobID,
		CreatedBy: idStr(r.CreatedBy), CreatedAt: db.FromMillis(r.CreatedAt), UpdatedAt: db.FromMillis(r.UpdatedAt),
		FinishedAt: tptr(r.FinishedAt)}
}

func (x importRepo) InsertRun(ctx context.Context, r *domain.ImportRun) error {
	id, err := mustID(r.ID)
	if err != nil {
		return err
	}
	by, err := optID(r.CreatedBy)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertImportRun(ctx, gen.InsertImportRunParams{
		ID: id, SourceKind: r.SourceKind, SourceKey: r.SourceKey, Label: r.Label, Settings: r.Settings,
		State: r.State, Report: r.Report, Error: r.Error, JobID: r.JobID, CreatedBy: by,
		CreatedAt: db.Millis(r.CreatedAt), UpdatedAt: db.Millis(r.UpdatedAt), FinishedAt: optMs(r.FinishedAt),
	}))
}

func (x importRepo) GetRun(ctx context.Context, id string) (*domain.ImportRun, error) {
	u, ok := pid(id)
	if !ok {
		return nil, db.ErrNotFound
	}
	r, err := x.q.GetImportRun(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return importRunOf(r), nil
}

func (x importRepo) ListRuns(ctx context.Context, limit int) ([]*domain.ImportRun, error) {
	rows, err := x.q.ListImportRuns(ctx, int32(limit))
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
	id, ok := pid(r.ID)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.UpdateImportRun(ctx, gen.UpdateImportRunParams{
		SourceKey: r.SourceKey, Label: r.Label, Settings: r.Settings, State: r.State, Report: r.Report,
		Error: r.Error, JobID: r.JobID, UpdatedAt: db.Millis(r.UpdatedAt), FinishedAt: optMs(r.FinishedAt), ID: id,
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
	u, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.DeleteImportRun(ctx, u)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x importRepo) Link(ctx context.Context, sourceKey, sourcePlaylist, userID string) (string, error) {
	uid, ok := pid(userID)
	if !ok {
		return "", db.ErrNotFound
	}
	id, err := x.q.GetImportLink(ctx, gen.GetImportLinkParams{SourceKey: sourceKey, SourcePlaylist: sourcePlaylist, UserID: uid})
	if err != nil {
		return "", mapErr(err)
	}
	return id.String(), nil
}

func (x importRepo) SetLink(ctx context.Context, l *domain.ImportLink) error {
	uid, err := mustID(l.UserID)
	if err != nil {
		return err
	}
	plid, err := mustID(l.PlaylistID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertImportLink(ctx, gen.UpsertImportLinkParams{
		SourceKey: l.SourceKey, SourcePlaylist: l.SourcePlaylist, UserID: uid, PlaylistID: plid,
		UpdatedAt: db.Millis(l.UpdatedAt),
	}))
}

func (x importRepo) CountLinks(ctx context.Context, sourceKey string) (int64, error) {
	n, err := x.q.CountImportLinks(ctx, sourceKey)
	return n, mapErr(err)
}

func (x importRepo) Catalog(ctx context.Context) (*domain.ImportCatalog, error) {
	items, err := x.q.ImportCatalogItems(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	ids, err := x.q.ImportCatalogExternalIDs(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	paths, err := x.q.ImportCatalogPaths(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	c := &domain.ImportCatalog{
		Items:       make([]domain.ImportCatalogItem, len(items)),
		ExternalIDs: make([]domain.ImportExternalID, len(ids)),
		Paths:       make([]domain.ImportPath, len(paths)),
	}
	for i, r := range items {
		c.Items[i] = domain.ImportCatalogItem{ID: r.ID.String(), Kind: domain.ItemKind(r.Kind), Title: r.Title,
			OriginalTitle: r.OriginalTitle, Year: fromI32(r.Year), ShowID: idStr(r.ShowID),
			Season: fromI32(r.ParentIndexNumber), Episode: fromI32(r.IndexNumber), EpisodeEnd: fromI32(r.IndexNumberEnd), RuntimeMs: r.RuntimeMs}
	}
	for i, r := range ids {
		c.ExternalIDs[i] = domain.ImportExternalID{ItemID: r.ItemID.String(), Provider: r.Provider, Value: r.ExternalID}
	}
	for i, r := range paths {
		c.Paths[i] = domain.ImportPath{ItemID: r.ItemID.String(), Path: r.Path}
	}
	return c, nil
}

func (x importRepo) SetJob(ctx context.Context, id, jobID string) error {
	u, ok := pid(id)
	if !ok {
		return nil // no such run
	}
	_, err := x.q.SetImportRunJob(ctx, gen.SetImportRunJobParams{JobID: jobID, ID: u})
	return mapErr(err)
}

func (x importRepo) BusyRuns(ctx context.Context) ([]*domain.ImportRun, error) {
	rows, err := x.q.ListBusyImportRuns(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ImportRun, len(rows))
	for i, r := range rows {
		out[i] = importRunOf(r)
	}
	return out, nil
}

// WriteUserData writes only if the row is still as seen: transactions here
// may run side by side, and a play saved after the import read the row
// must not be overwritten by state merged from the older read.
func (x importRepo) WriteUserData(ctx context.Context, next, seen *domain.UserItemData) (bool, error) {
	u, err := ids(next.UserID, next.ItemID)
	if err != nil {
		return false, err
	}
	p := gen.ImportUserItemDataParams{UserID: u[0], ItemID: u[1], Played: next.Played, PlayCount: int32(next.PlayCount),
		PositionMs: next.PositionMs, LastPlayedAt: optMs(next.LastPlayedAt), IsFavorite: next.Favorite,
		UpdatedAt: db.Millis(next.UpdatedAt), SeenUpdatedAt: -1, SeenLastPlayedAt: -1}
	if seen != nil {
		p.SeenUpdatedAt, p.SeenPlayed, p.SeenPlayCount = db.Millis(seen.UpdatedAt), seen.Played, int64(seen.PlayCount)
		p.SeenPositionMs, p.SeenFavorite = seen.PositionMs, seen.Favorite
		if seen.LastPlayedAt != nil {
			p.SeenLastPlayedAt = db.Millis(*seen.LastPlayedAt)
		}
	}
	n, err := x.q.ImportUserItemData(ctx, p)
	return n > 0, mapErr(err)
}

func (x importRepo) AddRating(ctx context.Context, userID, itemID string, rating int, at time.Time) (bool, error) {
	u, err := ids(userID, itemID)
	if err != nil {
		return false, err
	}
	n, err := x.q.AddImportRating(ctx, gen.AddImportRatingParams{UserID: u[0], ItemID: u[1], Rating: int16(rating),
		UpdatedAt: db.Millis(at)})
	return n > 0, mapErr(err)
}
