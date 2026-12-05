package postgres

import (
	"context"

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
			Season: fromI32(r.ParentIndexNumber), Episode: fromI32(r.IndexNumber), EpisodeEnd: fromI32(r.IndexNumberEnd)}
	}
	for i, r := range ids {
		c.ExternalIDs[i] = domain.ImportExternalID{ItemID: r.ItemID.String(), Provider: r.Provider, Value: r.ExternalID}
	}
	for i, r := range paths {
		c.Paths[i] = domain.ImportPath{ItemID: r.ItemID.String(), Path: r.Path}
	}
	return c, nil
}
