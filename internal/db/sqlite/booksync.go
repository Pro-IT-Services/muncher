package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) AppPasswords() db.AppPasswordRepo  { return appPasswordRepo(x) }
func (s *Store) AppPasswords() db.AppPasswordRepo { return s.rp().AppPasswords() }
func (x repos) BookSync() db.BookSyncRepo         { return bookSyncRepo(x) }
func (s *Store) BookSync() db.BookSyncRepo        { return s.rp().BookSync() }

// ── app passwords ────────────────────────────────────────────────────────

type appPasswordRepo repos

func (x appPasswordRepo) Insert(ctx context.Context, p *domain.AppPassword) error {
	if p.Scope == "" {
		p.Scope = domain.AppPasswordScopeBooks
	}
	return mapErr(x.w.InsertAppPassword(ctx, gen.InsertAppPasswordParams{
		ID: p.ID, UserID: p.UserID, Name: p.Name, Scope: p.Scope, PasswordHash: p.Hash,
		KosyncHash: p.KOSyncHash, CreatedAt: db.Millis(p.CreatedAt),
	}))
}

func (x appPasswordRepo) ListByUser(ctx context.Context, userID string) ([]*domain.AppPassword, error) {
	rows, err := x.r.ListAppPasswordsByUser(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.AppPassword, len(rows))
	for i, r := range rows {
		out[i] = &domain.AppPassword{ID: r.ID, UserID: r.UserID, Name: r.Name, Scope: r.Scope, Hash: r.PasswordHash,
			KOSyncHash: r.KosyncHash, CreatedAt: db.FromMillis(r.CreatedAt), LastUsedAt: tptr(r.LastUsedAt), LastIP: r.LastIp}
	}
	return out, nil
}

func (x appPasswordRepo) CountByUser(ctx context.Context, userID string) (int64, error) {
	n, err := x.r.CountAppPasswordsByUser(ctx, userID)
	return n, mapErr(err)
}

func (x appPasswordRepo) Touch(ctx context.Context, id string, at time.Time, ip string) error {
	return mapErr(x.w.TouchAppPassword(ctx, gen.TouchAppPasswordParams{LastUsedAt: ms(at), LastIp: ip, ID: id}))
}

func (x appPasswordRepo) DeleteByUser(ctx context.Context, userID string) (int64, error) {
	n, err := x.w.DeleteAppPasswordsByUser(ctx, userID)
	return n, mapErr(err)
}

func (x appPasswordRepo) Delete(ctx context.Context, id, userID string) error {
	n, err := x.w.DeleteAppPassword(ctx, gen.DeleteAppPasswordParams{ID: id, UserID: userID})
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
	rows, err := x.r.ListBookDigestsByLibrary(ctx, libraryID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.BookDigest, len(rows))
	for i, r := range rows {
		out[i] = domain.BookDigest{FileID: r.FileID, Digest: r.Digest, Size: r.Size, Mtime: db.FromMillis(r.Mtime)}
	}
	return out, nil
}

func (x bookSyncRepo) SetDigest(ctx context.Context, d domain.BookDigest) error {
	return mapErr(x.w.UpsertBookDigest(ctx, gen.UpsertBookDigestParams{
		FileID: d.FileID, Digest: d.Digest, Size: d.Size, Mtime: db.Millis(d.Mtime),
	}))
}

func (x bookSyncRepo) FilesByDigest(ctx context.Context, digest string) ([]string, error) {
	ids, err := x.r.ListFilesByDigest(ctx, digest)
	return ids, mapErr(err)
}

func (x bookSyncRepo) GetProgress(ctx context.Context, userID, document string) (*domain.KOSyncProgress, error) {
	r, err := x.r.GetKOSyncProgress(ctx, gen.GetKOSyncProgressParams{UserID: userID, Document: document})
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.KOSyncProgress{UserID: r.UserID, Document: r.Document, Progress: r.Progress, Percentage: r.Percentage,
		Device: r.Device, DeviceID: r.DeviceID, Locator: r.Locator, UpdatedAt: db.FromMillis(r.UpdatedAt)}, nil
}

func (x bookSyncRepo) SetProgress(ctx context.Context, p *domain.KOSyncProgress) error {
	return mapErr(x.w.UpsertKOSyncProgress(ctx, gen.UpsertKOSyncProgressParams{
		UserID: p.UserID, Document: p.Document, Progress: p.Progress, Percentage: p.Percentage, Device: p.Device,
		DeviceID: p.DeviceID, Locator: p.Locator, UpdatedAt: db.Millis(p.UpdatedAt),
	}))
}

func (x bookSyncRepo) CountProgress(ctx context.Context, userID string) (int64, error) {
	n, err := x.r.CountKOSyncProgress(ctx, userID)
	return n, mapErr(err)
}

// LockProgress has nothing to do: write transactions take the database's
// write lock as they begin (_txlock=immediate), so they run one at a time.
func (x bookSyncRepo) LockProgress(ctx context.Context, userID string) error { return nil }
