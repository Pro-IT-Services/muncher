package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Invites() db.InviteRepo  { return inviteRepo(x) }
func (s *Store) Invites() db.InviteRepo { return s.rp().Invites() }

// ── invites ──────────────────────────────────────────────────────────────

type inviteRepo repos

func toInvite(i gen.Invite) *domain.Invite {
	return &domain.Invite{
		ID: i.ID.String(), CodeHash: i.CodeHash, CreatedBy: idStr(i.CreatedBy),
		CreatedAt: db.FromMillis(i.CreatedAt), ExpiresAt: db.FromMillis(i.ExpiresAt),
		MaxUses: int(i.MaxUses), Uses: int(i.Uses), RevokedAt: tptr(i.RevokedAt), Note: i.Note,
		Role: domain.Role(i.Role), AllLibraries: i.AllLibraries, LibraryIDs: []string{},
		MaxAge: fromI32(i.MaxAge), BlockUnrated: i.BlockUnrated,
		CanDownload: i.CanDownload, CanRequest: i.CanRequest, RequireTwoFactor: i.Require2fa,
	}
}

func (x inviteRepo) withLibraries(ctx context.Context, i gen.Invite) (*domain.Invite, error) {
	libs, err := x.q.InviteLibraries(ctx, i.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	inv := toInvite(i)
	for _, l := range libs {
		inv.LibraryIDs = append(inv.LibraryIDs, l.String())
	}
	return inv, nil
}

func (x inviteRepo) Insert(ctx context.Context, i *domain.Invite) error {
	id, err := mustID(i.ID)
	if err != nil {
		return err
	}
	by, err := optID(i.CreatedBy)
	if err != nil {
		return err
	}
	err = x.q.InsertInvite(ctx, gen.InsertInviteParams{
		ID: id, CodeHash: i.CodeHash, CreatedBy: by, CreatedAt: db.Millis(i.CreatedAt),
		ExpiresAt: db.Millis(i.ExpiresAt), MaxUses: int32(i.MaxUses), Note: i.Note, Role: string(i.Role),
		AllLibraries: i.AllLibraries, MaxAge: i32(i.MaxAge), BlockUnrated: i.BlockUnrated,
		CanDownload: i.CanDownload, CanRequest: i.CanRequest, Require2fa: i.RequireTwoFactor,
	})
	if err != nil {
		return mapErr(err)
	}
	for _, lib := range i.LibraryIDs {
		lid, err := mustID(lib)
		if err != nil {
			return err
		}
		if err := x.q.InsertInviteLibrary(ctx, gen.InsertInviteLibraryParams{InviteID: id, LibraryID: lid}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x inviteRepo) Get(ctx context.Context, id string) (*domain.Invite, error) {
	u, ok := pid(id)
	if !ok {
		return nil, db.ErrNotFound
	}
	i, err := x.q.GetInvite(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return x.withLibraries(ctx, i)
}

func (x inviteRepo) GetByHash(ctx context.Context, codeHash string) (*domain.Invite, error) {
	i, err := x.q.GetInviteByHash(ctx, codeHash)
	if err != nil {
		return nil, mapErr(err)
	}
	return x.withLibraries(ctx, i)
}

func (x inviteRepo) List(ctx context.Context) ([]*domain.Invite, error) {
	rows, err := x.q.ListInvites(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	libs, err := x.q.ListInviteLibraries(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	byInvite := map[string][]string{}
	for _, l := range libs {
		k := l.InviteID.String()
		byInvite[k] = append(byInvite[k], l.LibraryID.String())
	}
	out := make([]*domain.Invite, len(rows))
	for n, r := range rows {
		out[n] = toInvite(r)
		if ls := byInvite[out[n].ID]; ls != nil {
			out[n].LibraryIDs = ls
		}
	}
	return out, nil
}

func (x inviteRepo) Use(ctx context.Context, codeHash string, now time.Time) (*domain.Invite, error) {
	// On READ COMMITTED the row lock makes a concurrent use wait for this
	// transaction and then re-check uses < max_uses against the new count.
	i, err := x.q.UseInvite(ctx, gen.UseInviteParams{CodeHash: codeHash, Now: db.Millis(now)})
	if err != nil {
		return nil, mapErr(err)
	}
	return x.withLibraries(ctx, i)
}

func (x inviteRepo) Revoke(ctx context.Context, id string, at time.Time) error {
	u, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.RevokeInvite(ctx, gen.RevokeInviteParams{RevokedAt: msPtr(at), ID: u})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x inviteRepo) DeleteFinishedBefore(ctx context.Context, before time.Time) (int64, error) {
	n, err := x.q.DeleteFinishedInvites(ctx, db.Millis(before))
	return n, mapErr(err)
}

func (x inviteRepo) AddUse(ctx context.Context, u domain.InviteUse) error {
	iid, err := mustID(u.InviteID)
	if err != nil {
		return err
	}
	uid, err := mustID(u.UserID)
	if err != nil {
		return err
	}
	return mapErr(x.q.AddInviteUse(ctx, gen.AddInviteUseParams{InviteID: iid, UserID: uid, UsedAt: db.Millis(u.At)}))
}

func (x inviteRepo) Uses(ctx context.Context) ([]domain.InviteUse, error) {
	rows, err := x.q.ListInviteUses(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.InviteUse, len(rows))
	for n, r := range rows {
		out[n] = domain.InviteUse{InviteID: r.InviteID.String(), UserID: r.UserID.String(), Username: r.Username,
			At: db.FromMillis(r.UsedAt)}
	}
	return out, nil
}

func (x inviteRepo) HoldMaker(ctx context.Context, userID string, role domain.Role) (bool, error) {
	u, ok := pid(userID)
	if !ok {
		return false, nil
	}
	also := string(domain.RoleAdmin)
	if role == domain.RoleAdmin {
		also = string(domain.RoleOwner)
	}
	n, err := x.q.HoldInviteMaker(ctx, gen.HoldInviteMakerParams{ID: u, AlsoRole: also})
	return n > 0, mapErr(err)
}

// ── what was decided for a person beyond their role ─────────────────────

func (x userRepo) Rights(ctx context.Context, userID string) (*domain.UserRights, error) {
	u, ok := pid(userID)
	if !ok {
		return nil, db.ErrNotFound
	}
	r, err := x.q.GetUserRights(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.UserRights{UserID: userID, CanDownload: r.CanDownload, RequireTwoFactor: r.Require2fa,
		UpdatedAt: db.FromMillis(r.UpdatedAt)}, nil
}

func (x userRepo) SetRights(ctx context.Context, r *domain.UserRights) error {
	u, err := mustID(r.UserID)
	if err != nil {
		return err
	}
	if r.CanDownload == nil && !r.RequireTwoFactor {
		return mapErr(x.q.DeleteUserRights(ctx, u))
	}
	r.UpdatedAt = db.Now()
	return mapErr(x.q.UpsertUserRights(ctx, gen.UpsertUserRightsParams{UserID: u, CanDownload: r.CanDownload,
		Require2fa: r.RequireTwoFactor, UpdatedAt: db.Millis(r.UpdatedAt)}))
}
