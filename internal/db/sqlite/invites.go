package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Invites() db.InviteRepo  { return inviteRepo(x) }
func (s *Store) Invites() db.InviteRepo { return s.rp().Invites() }

// ── invites ──────────────────────────────────────────────────────────────

type inviteRepo repos

func toInvite(i gen.Invite) *domain.Invite {
	return &domain.Invite{
		ID: i.ID, CodeHash: i.CodeHash, CreatedBy: i.CreatedBy.String,
		CreatedAt: db.FromMillis(i.CreatedAt), ExpiresAt: db.FromMillis(i.ExpiresAt),
		MaxUses: int(i.MaxUses), Uses: int(i.Uses), RevokedAt: tptr(i.RevokedAt), Note: i.Note,
		Role: domain.Role(i.Role), AllLibraries: i.AllLibraries != 0, LibraryIDs: []string{},
		MaxAge: intp(i.MaxAge), BlockUnrated: i.BlockUnrated != 0,
		CanDownload: boolp(i.CanDownload), CanRequest: boolp(i.CanRequest), RequireTwoFactor: i.Require2fa != 0,
	}
}

func (x inviteRepo) withLibraries(ctx context.Context, i *domain.Invite) (*domain.Invite, error) {
	libs, err := x.r.InviteLibraries(ctx, i.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	i.LibraryIDs = libs
	return i, nil
}

func (x inviteRepo) Insert(ctx context.Context, i *domain.Invite) error {
	err := x.w.InsertInvite(ctx, gen.InsertInviteParams{
		ID: i.ID, CodeHash: i.CodeHash, CreatedBy: nstr(i.CreatedBy), CreatedAt: db.Millis(i.CreatedAt),
		ExpiresAt: db.Millis(i.ExpiresAt), MaxUses: int64(i.MaxUses), Note: i.Note, Role: string(i.Role),
		AllLibraries: b2i(i.AllLibraries), MaxAge: nint(i.MaxAge), BlockUnrated: b2i(i.BlockUnrated),
		CanDownload: nbool(i.CanDownload), CanRequest: nbool(i.CanRequest), Require2fa: b2i(i.RequireTwoFactor),
	})
	if err != nil {
		return mapErr(err)
	}
	for _, lib := range i.LibraryIDs {
		if err := x.w.InsertInviteLibrary(ctx, gen.InsertInviteLibraryParams{InviteID: i.ID, LibraryID: lib}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x inviteRepo) Get(ctx context.Context, id string) (*domain.Invite, error) {
	i, err := x.r.GetInvite(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return x.withLibraries(ctx, toInvite(i))
}

func (x inviteRepo) GetByHash(ctx context.Context, codeHash string) (*domain.Invite, error) {
	i, err := x.r.GetInviteByHash(ctx, codeHash)
	if err != nil {
		return nil, mapErr(err)
	}
	return x.withLibraries(ctx, toInvite(i))
}

func (x inviteRepo) List(ctx context.Context) ([]*domain.Invite, error) {
	rows, err := x.r.ListInvites(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	libs, err := x.r.ListInviteLibraries(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	byInvite := map[string][]string{}
	for _, l := range libs {
		byInvite[l.InviteID] = append(byInvite[l.InviteID], l.LibraryID)
	}
	out := make([]*domain.Invite, len(rows))
	for n, r := range rows {
		out[n] = toInvite(r)
		if ls := byInvite[r.ID]; ls != nil {
			out[n].LibraryIDs = ls
		}
	}
	return out, nil
}

func (x inviteRepo) Use(ctx context.Context, codeHash string, now time.Time) (*domain.Invite, error) {
	// SQLite has one writer: the conditional increment cannot interleave
	// with another.
	i, err := x.w.UseInvite(ctx, gen.UseInviteParams{CodeHash: codeHash, Now: db.Millis(now)})
	if err != nil {
		return nil, mapErr(err)
	}
	libs, err := x.w.InviteLibraries(ctx, i.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	inv := toInvite(i)
	inv.LibraryIDs = libs
	return inv, nil
}

func (x inviteRepo) Revoke(ctx context.Context, id string, at time.Time) error {
	n, err := x.w.RevokeInvite(ctx, gen.RevokeInviteParams{RevokedAt: ms(at), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x inviteRepo) DeleteFinishedBefore(ctx context.Context, before time.Time) (int64, error) {
	n, err := x.w.DeleteFinishedInvites(ctx, db.Millis(before))
	return n, mapErr(err)
}

func (x inviteRepo) AddUse(ctx context.Context, u domain.InviteUse) error {
	return mapErr(x.w.AddInviteUse(ctx, gen.AddInviteUseParams{InviteID: u.InviteID, UserID: u.UserID, UsedAt: db.Millis(u.At)}))
}

func (x inviteRepo) Uses(ctx context.Context) ([]domain.InviteUse, error) {
	rows, err := x.r.ListInviteUses(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.InviteUse, len(rows))
	for n, r := range rows {
		out[n] = domain.InviteUse{InviteID: r.InviteID, UserID: r.UserID, Username: r.Username, At: db.FromMillis(r.UsedAt)}
	}
	return out, nil
}

func (x inviteRepo) HoldMaker(ctx context.Context, userID string, role domain.Role) (bool, error) {
	also := string(domain.RoleAdmin)
	if role == domain.RoleAdmin {
		also = string(domain.RoleOwner)
	}
	n, err := x.w.HoldInviteMaker(ctx, gen.HoldInviteMakerParams{ID: userID, AlsoRole: also})
	return n > 0, mapErr(err)
}

// ── what was decided for a person beyond their role ─────────────────────

func (x userRepo) Rights(ctx context.Context, userID string) (*domain.UserRights, error) {
	r, err := x.r.GetUserRights(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.UserRights{UserID: r.UserID, CanDownload: boolp(r.CanDownload), RequireTwoFactor: r.Require2fa != 0,
		UpdatedAt: db.FromMillis(r.UpdatedAt)}, nil
}

func (x userRepo) SetRights(ctx context.Context, r *domain.UserRights) error {
	if r.CanDownload == nil && !r.RequireTwoFactor {
		return mapErr(x.w.DeleteUserRights(ctx, r.UserID))
	}
	r.UpdatedAt = db.Now()
	return mapErr(x.w.UpsertUserRights(ctx, gen.UpsertUserRightsParams{UserID: r.UserID, CanDownload: nbool(r.CanDownload),
		Require2fa: b2i(r.RequireTwoFactor), UpdatedAt: db.Millis(r.UpdatedAt)}))
}
