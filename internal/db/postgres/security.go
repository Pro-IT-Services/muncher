package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x userRepo) UpdateIf(ctx context.Context, u *domain.User, oldRole domain.Role, oldDisabled bool) error {
	id, ok := pid(u.ID)
	if !ok {
		return db.ErrNotFound
	}
	// On READ COMMITTED the row lock makes PostgreSQL re-check the WHERE
	// clause, so a role change committed meanwhile matches no row.
	n, err := x.q.UpdateUserIf(ctx, gen.UpdateUserIfParams{
		DisplayName: u.DisplayName, Role: string(u.Role), IsDisabled: u.Disabled,
		MaxContentRating: optStr(u.MaxContentRating), MaxAge: i32(u.MaxAge), BlockUnrated: u.BlockUnrated,
		AllLibraries: u.AllLibraries, ID: id, OldRole: string(oldRole), OldIsDisabled: oldDisabled,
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
	uid, ok := pid(id)
	if !ok {
		return false, nil
	}
	n, err := x.q.SetUserLastLoginIfCredential(ctx, gen.SetUserLastLoginIfCredentialParams{LastLoginAt: msPtr(at), ID: uid, PasswordHash: hash})
	return n > 0, mapErr(err)
}

func (x userRepo) GetTOTP(ctx context.Context, userID string) (*domain.TOTP, error) {
	uid, ok := pid(userID)
	if !ok {
		return nil, db.ErrNotFound
	}
	t, err := x.q.GetUserTOTP(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, db.ErrNotFound
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.TOTP{UserID: userID, Secret: t.Secret, Pending: t.Pending, Enabled: t.Enabled,
		LastStep: t.LastStep, Recovery: t.Recovery, UpdatedAt: db.FromMillis(t.UpdatedAt)}, nil
}

func (x userRepo) SaveTOTP(ctx context.Context, t *domain.TOTP) error {
	uid, err := mustID(t.UserID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertUserTOTP(ctx, gen.UpsertUserTOTPParams{UserID: uid, Secret: t.Secret, Pending: t.Pending,
		Enabled: t.Enabled, LastStep: t.LastStep, Recovery: t.Recovery, UpdatedAt: db.Millis(t.UpdatedAt)}))
}

func (x userRepo) UseTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	uid, ok := pid(userID)
	if !ok {
		return false, nil
	}
	n, err := x.q.UseUserTOTPStep(ctx, gen.UseUserTOTPStepParams{Step: step, UserID: uid})
	return n > 0, mapErr(err)
}

func (x userRepo) UseTOTPRecovery(ctx context.Context, userID, old, updated string) (bool, error) {
	uid, ok := pid(userID)
	if !ok {
		return false, nil
	}
	n, err := x.q.UseUserTOTPRecovery(ctx, gen.UseUserTOTPRecoveryParams{Recovery: updated, UserID: uid, OldRecovery: old})
	return n > 0, mapErr(err)
}

func (x userRepo) DeleteTOTP(ctx context.Context, userID string) error {
	uid, ok := pid(userID)
	if !ok {
		return nil
	}
	return mapErr(x.q.DeleteUserTOTP(ctx, uid))
}

func (x userRepo) ListTOTPUsers(ctx context.Context) ([]string, error) {
	ids, err := x.q.ListTOTPEnabledUsers(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out, nil
}
