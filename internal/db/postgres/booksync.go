package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) AppPasswords() db.AppPasswordRepo  { return appPasswordRepo(x) }
func (s *Store) AppPasswords() db.AppPasswordRepo { return s.rp().AppPasswords() }
func (x repos) BookSync() db.BookSyncRepo         { return bookSyncRepo(x) }
func (s *Store) BookSync() db.BookSyncRepo        { return s.rp().BookSync() }

// ── app passwords ────────────────────────────────────────────────────────

type appPasswordRepo repos

func (x appPasswordRepo) Insert(ctx context.Context, p *domain.AppPassword) error {
	id, err := mustID(p.ID)
	if err != nil {
		return err
	}
	uid, err := mustID(p.UserID)
	if err != nil {
		return err
	}
	if p.Scope == "" {
		p.Scope = domain.AppPasswordScopeBooks
	}
	return mapErr(x.q.InsertAppPassword(ctx, gen.InsertAppPasswordParams{
		ID: id, UserID: uid, Name: p.Name, Scope: p.Scope, PasswordHash: p.Hash,
		KosyncHash: p.KOSyncHash, CreatedAt: db.Millis(p.CreatedAt),
	}))
}

func (x appPasswordRepo) ListByUser(ctx context.Context, userID string) ([]*domain.AppPassword, error) {
	uid, ok := pid(userID)
	if !ok {
		return []*domain.AppPassword{}, nil
	}
	rows, err := x.q.ListAppPasswordsByUser(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.AppPassword, len(rows))
	for i, r := range rows {
		out[i] = &domain.AppPassword{ID: r.ID.String(), UserID: r.UserID.String(), Name: r.Name, Scope: r.Scope,
			Hash: r.PasswordHash, KOSyncHash: r.KosyncHash, CreatedAt: db.FromMillis(r.CreatedAt),
			LastUsedAt: tptr(r.LastUsedAt), LastIP: r.LastIp}
	}
	return out, nil
}

func (x appPasswordRepo) CountByUser(ctx context.Context, userID string) (int64, error) {
	uid, ok := pid(userID)
	if !ok {
		return 0, nil
	}
	n, err := x.q.CountAppPasswordsByUser(ctx, uid)
	return n, mapErr(err)
}

func (x appPasswordRepo) Touch(ctx context.Context, id string, at time.Time, ip string) error {
	pidv, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.TouchAppPassword(ctx, gen.TouchAppPasswordParams{LastUsedAt: msPtr(at), LastIp: ip, ID: pidv}))
}

func (x appPasswordRepo) DeleteByUser(ctx context.Context, userID string) (int64, error) {
	uid, ok := pid(userID)
	if !ok {
		return 0, nil
	}
	n, err := x.q.DeleteAppPasswordsByUser(ctx, uid)
	return n, mapErr(err)
}

func (x appPasswordRepo) Delete(ctx context.Context, id, userID string) error {
	pidv, ok1 := pid(id)
	uid, ok2 := pid(userID)
	if !ok1 || !ok2 {
		return db.ErrNotFound
	}
	n, err := x.q.DeleteAppPassword(ctx, gen.DeleteAppPasswordParams{ID: pidv, UserID: uid})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

// ── KOReader sync ────────────────────────────────────────────────────────

type bookSyncRepo repos

func (x bookSyncRepo) LibraryDigests(ctx context.Context, libraryID string) ([]domain.BookDigest, error) {
	lid, ok := pid(libraryID)
	if !ok {
		return []domain.BookDigest{}, nil
	}
	rows, err := x.q.ListBookDigestsByLibrary(ctx, lid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.BookDigest, len(rows))
	for i, r := range rows {
		out[i] = domain.BookDigest{FileID: r.FileID.String(), Digest: r.Digest, Size: r.Size, Mtime: db.FromMillis(r.Mtime)}
	}
	return out, nil
}

func (x bookSyncRepo) SetDigest(ctx context.Context, d domain.BookDigest) error {
	fid, err := mustID(d.FileID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertBookDigest(ctx, gen.UpsertBookDigestParams{
		FileID: fid, Digest: d.Digest, Size: d.Size, Mtime: db.Millis(d.Mtime),
	}))
}

func (x bookSyncRepo) FilesByDigest(ctx context.Context, digest string) ([]string, error) {
	ids, err := x.q.ListFilesByDigest(ctx, digest)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out, nil
}

func (x bookSyncRepo) GetProgress(ctx context.Context, userID, document string) (*domain.KOSyncProgress, error) {
	uid, ok := pid(userID)
	if !ok {
		return nil, db.ErrNotFound
	}
	r, err := x.q.GetKOSyncProgress(ctx, gen.GetKOSyncProgressParams{UserID: uid, Document: document})
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.KOSyncProgress{UserID: userID, Document: r.Document, Progress: r.Progress, Percentage: r.Percentage,
		Device: r.Device, DeviceID: r.DeviceID, Locator: r.Locator, UpdatedAt: db.FromMillis(r.UpdatedAt)}, nil
}

func (x bookSyncRepo) SetProgress(ctx context.Context, p *domain.KOSyncProgress) error {
	uid, err := mustID(p.UserID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertKOSyncProgress(ctx, gen.UpsertKOSyncProgressParams{
		UserID: uid, Document: p.Document, Progress: p.Progress, Percentage: p.Percentage, Device: p.Device,
		DeviceID: p.DeviceID, Locator: p.Locator, UpdatedAt: db.Millis(p.UpdatedAt),
	}))
}

func (x bookSyncRepo) CountProgress(ctx context.Context, userID string) (int64, error) {
	uid, ok := pid(userID)
	if !ok {
		return 0, nil
	}
	n, err := x.q.CountKOSyncProgress(ctx, uid)
	return n, mapErr(err)
}

func (x bookSyncRepo) LockProgress(ctx context.Context, userID string) error {
	uid, ok := pid(userID)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.LockKOSyncProgress(ctx, uid.String()))
}
