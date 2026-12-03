package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x userRepo) UpdateIf(ctx context.Context, u *domain.User, oldRole domain.Role, oldDisabled bool) error {
	n, err := x.w.UpdateUserIf(ctx, gen.UpdateUserIfParams{
		DisplayName: u.DisplayName, Role: string(u.Role), IsDisabled: b2i(u.Disabled),
		MaxContentRating: nstr(u.MaxContentRating), MaxAge: nint(u.MaxAge), BlockUnrated: b2i(u.BlockUnrated),
		AllLibraries: b2i(u.AllLibraries), ID: u.ID, OldRole: string(oldRole), OldIsDisabled: b2i(oldDisabled),
	})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrConflict
	}
	return nil
}

func (x userRepo) SetLastLoginIfCredential(ctx context.Context, id string, at time.Time, hash string) (bool, error) {
	n, err := x.w.SetUserLastLoginIfCredential(ctx, gen.SetUserLastLoginIfCredentialParams{LastLoginAt: ms(at), ID: id, PasswordHash: hash})
	return n > 0, mapErr(err)
}

func (x userRepo) GetTOTP(ctx context.Context, userID string) (*domain.TOTP, error) {
	t, err := x.r.GetUserTOTP(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, db.ErrNotFound
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.TOTP{UserID: t.UserID, Secret: t.Secret, Pending: t.Pending, Enabled: t.Enabled != 0,
		LastStep: t.LastStep, Recovery: t.Recovery, UpdatedAt: db.FromMillis(t.UpdatedAt)}, nil
}

func (x userRepo) SaveTOTP(ctx context.Context, t *domain.TOTP) error {
	return mapErr(x.w.UpsertUserTOTP(ctx, gen.UpsertUserTOTPParams{UserID: t.UserID, Secret: t.Secret, Pending: t.Pending,
		Enabled: b2i(t.Enabled), LastStep: t.LastStep, Recovery: t.Recovery, UpdatedAt: db.Millis(t.UpdatedAt)}))
}

func (x userRepo) UseTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	n, err := x.w.UseUserTOTPStep(ctx, gen.UseUserTOTPStepParams{Step: step, UserID: userID})
	return n > 0, mapErr(err)
}

func (x userRepo) UseTOTPRecovery(ctx context.Context, userID, old, updated string) (bool, error) {
	n, err := x.w.UseUserTOTPRecovery(ctx, gen.UseUserTOTPRecoveryParams{Recovery: updated, UserID: userID, OldRecovery: old})
	return n > 0, mapErr(err)
}

func (x userRepo) DeleteTOTP(ctx context.Context, userID string) error {
	return mapErr(x.w.DeleteUserTOTP(ctx, userID))
}

func (x userRepo) ListTOTPUsers(ctx context.Context) ([]string, error) {
	ids, err := x.r.ListTOTPEnabledUsers(ctx)
	return ids, mapErr(err)
}
