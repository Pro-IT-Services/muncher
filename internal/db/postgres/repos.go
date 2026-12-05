package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

type repos struct {
	q   *gen.Queries
	raw gen.DBTX // for hand-written queries (full-text search)
}

func (s *Store) rp() repos { return repos{q: s.q, raw: s.pool} }

func (x repos) Settings() db.SettingsRepo { return settingsRepo(x) }
func (x repos) Users() db.UserRepo        { return userRepo(x) }
func (x repos) Devices() db.DeviceRepo    { return deviceRepo(x) }
func (x repos) Tokens() db.TokenRepo      { return tokenRepo(x) }
func (x repos) Activity() db.ActivityRepo { return activityRepo(x) }

// ── conversions ──────────────────────────────────────────────────────────

// pid parses an id. Ids that are not UUIDs cannot exist in the database, so
// callers treat a parse failure as "not found".
func pid(s string) (uuid.UUID, bool) {
	u, err := uuid.Parse(s)
	return u, err == nil
}

func mustID(s string) (uuid.UUID, error) {
	u, ok := pid(s)
	if !ok {
		return uuid.UUID{}, db.ErrNotFound
	}
	return u, nil
}

func optID(s string) (*uuid.UUID, error) {
	if s == "" {
		return nil, nil
	}
	u, err := mustID(s)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func idStr(u *uuid.UUID) string {
	if u == nil {
		return ""
	}
	return u.String()
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func optMs(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := db.Millis(*t)
	return &v
}

func msPtr(t time.Time) *int64 { v := db.Millis(t); return &v }

func tptr(v *int64) *time.Time {
	if v == nil {
		return nil
	}
	t := db.FromMillis(*v)
	return &t
}

// ── settings ─────────────────────────────────────────────────────────────

type settingsRepo repos

func (x settingsRepo) Get(ctx context.Context, key string) (string, error) {
	v, err := x.q.GetSetting(ctx, key)
	return v, mapErr(err)
}

func (x settingsRepo) Set(ctx context.Context, key, value string) error {
	return mapErr(x.q.UpsertSetting(ctx, gen.UpsertSettingParams{
		Key: key, Value: value, UpdatedAt: db.Millis(db.Now()),
	}))
}

func (x settingsRepo) All(ctx context.Context) (map[string]string, error) {
	rows, err := x.q.ListSettings(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.Key] = r.Value
	}
	return out, nil
}

// ── users ────────────────────────────────────────────────────────────────

type userRepo repos

func toUser(u gen.User) *domain.User {
	return &domain.User{
		ID:               u.ID.String(),
		Username:         u.Username,
		DisplayName:      u.DisplayName,
		PasswordHash:     u.PasswordHash,
		Role:             domain.Role(u.Role),
		Disabled:         u.IsDisabled,
		MaxContentRating: deref(u.MaxContentRating),
		Prefs:            u.Prefs,
		CreatedAt:        db.FromMillis(u.CreatedAt),
		LastLoginAt:      tptr(u.LastLoginAt),
		AllLibraries:     u.AllLibraries,
		MaxAge:           fromI32(u.MaxAge),
		BlockUnrated:     u.BlockUnrated,
		Language:         u.Language,
		MaxQualityHome:   u.MaxQualityHome,
		MaxQualityAway:   u.MaxQualityAway,
	}
}

func (x userRepo) Create(ctx context.Context, u *domain.User) error {
	id, err := mustID(u.ID)
	if err != nil {
		return err
	}
	if u.Prefs == "" {
		u.Prefs = "{}"
	}
	return mapErr(x.q.CreateUser(ctx, gen.CreateUserParams{
		ID:               id,
		Username:         u.Username,
		UsernameNorm:     domain.NormalizeUsername(u.Username),
		DisplayName:      u.DisplayName,
		PasswordHash:     u.PasswordHash,
		Role:             string(u.Role),
		IsDisabled:       u.Disabled,
		MaxContentRating: optStr(u.MaxContentRating),
		Prefs:            u.Prefs,
		CreatedAt:        db.Millis(u.CreatedAt),
		AllLibraries:     u.AllLibraries,
		MaxAge:           i32(u.MaxAge),
		BlockUnrated:     u.BlockUnrated,
	}))
}

func (x userRepo) Get(ctx context.Context, id string) (*domain.User, error) {
	uid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	u, err := x.q.GetUserByID(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toUser(u), nil
}

func (x userRepo) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	u, err := x.q.GetUserByUsernameNorm(ctx, domain.NormalizeUsername(username))
	if err != nil {
		return nil, mapErr(err)
	}
	return toUser(u), nil
}

func (x userRepo) List(ctx context.Context) ([]*domain.User, error) {
	rows, err := x.q.ListUsers(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.User, len(rows))
	for i, r := range rows {
		out[i] = toUser(r)
	}
	return out, nil
}

func (x userRepo) Count(ctx context.Context) (int64, error) {
	n, err := x.q.CountUsers(ctx)
	return n, mapErr(err)
}

func (x userRepo) CountByRole(ctx context.Context, role domain.Role) (int64, error) {
	n, err := x.q.CountUsersByRole(ctx, string(role))
	return n, mapErr(err)
}

func (x userRepo) SetLastLogin(ctx context.Context, id string, at time.Time) error {
	uid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetUserLastLogin(ctx, gen.SetUserLastLoginParams{LastLoginAt: msPtr(at), ID: uid}))
}

func (x userRepo) SetPasswordHash(ctx context.Context, id, hash string) error {
	uid, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.SetUserPasswordHash(ctx, gen.SetUserPasswordHashParams{PasswordHash: hash, ID: uid})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

// ── devices ──────────────────────────────────────────────────────────────

type deviceRepo repos

func toDevice(d gen.Device) *domain.Device {
	return &domain.Device{
		ID:             d.ID.String(),
		UserID:         d.UserID.String(),
		ClientDeviceID: d.ClientDeviceID,
		Name:           d.Name,
		Client:         d.Client,
		ClientVersion:  d.ClientVersion,
		Platform:       d.Platform,
		CreatedAt:      db.FromMillis(d.CreatedAt),
		LastSeenAt:     db.FromMillis(d.LastSeenAt),
		LastIP:         d.LastIp,
	}
}

func (x deviceRepo) Insert(ctx context.Context, d *domain.Device) error {
	id, err := mustID(d.ID)
	if err != nil {
		return err
	}
	uid, err := mustID(d.UserID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertDevice(ctx, gen.InsertDeviceParams{
		ID:             id,
		UserID:         uid,
		ClientDeviceID: d.ClientDeviceID,
		Name:           d.Name,
		Client:         d.Client,
		ClientVersion:  d.ClientVersion,
		Platform:       d.Platform,
		CreatedAt:      db.Millis(d.CreatedAt),
		LastSeenAt:     db.Millis(d.LastSeenAt),
		LastIp:         d.LastIP,
	}))
}

func (x deviceRepo) UpdateSeen(ctx context.Context, d *domain.Device) error {
	id, err := mustID(d.ID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpdateDeviceSeen(ctx, gen.UpdateDeviceSeenParams{
		Name:          d.Name,
		Client:        d.Client,
		ClientVersion: d.ClientVersion,
		Platform:      d.Platform,
		LastSeenAt:    db.Millis(d.LastSeenAt),
		LastIp:        d.LastIP,
		ID:            id,
	}))
}

func (x deviceRepo) Get(ctx context.Context, id string) (*domain.Device, error) {
	did, err := mustID(id)
	if err != nil {
		return nil, err
	}
	d, err := x.q.GetDevice(ctx, did)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDevice(d), nil
}

func (x deviceRepo) GetByClientID(ctx context.Context, userID, clientID string) (*domain.Device, error) {
	uid, err := mustID(userID)
	if err != nil {
		return nil, err
	}
	d, err := x.q.GetDeviceByClientID(ctx, gen.GetDeviceByClientIDParams{UserID: uid, ClientDeviceID: clientID})
	if err != nil {
		return nil, mapErr(err)
	}
	return toDevice(d), nil
}

func (x deviceRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Device, error) {
	uid, err := mustID(userID)
	if err != nil {
		return []*domain.Device{}, nil
	}
	rows, err := x.q.ListDevicesByUser(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Device, len(rows))
	for i, r := range rows {
		out[i] = toDevice(r)
	}
	return out, nil
}

func (x deviceRepo) Delete(ctx context.Context, id, userID string) error {
	did, err := mustID(id)
	if err != nil {
		return err
	}
	uid, err := mustID(userID)
	if err != nil {
		return err
	}
	n, err := x.q.DeleteDevice(ctx, gen.DeleteDeviceParams{ID: did, UserID: uid})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

// ── tokens ───────────────────────────────────────────────────────────────

type tokenRepo repos

func toToken(t gen.AuthToken) *domain.Token {
	return &domain.Token{
		ID:         t.ID.String(),
		UserID:     t.UserID.String(),
		DeviceID:   idStr(t.DeviceID),
		Kind:       domain.TokenKind(t.Kind),
		Name:       t.Name,
		Hash:       t.TokenHash,
		Scopes:     t.Scopes,
		CreatedAt:  db.FromMillis(t.CreatedAt),
		LastUsedAt: tptr(t.LastUsedAt),
		ExpiresAt:  tptr(t.ExpiresAt),
		RevokedAt:  tptr(t.RevokedAt),
	}
}

func (x tokenRepo) Insert(ctx context.Context, t *domain.Token) error {
	id, err := mustID(t.ID)
	if err != nil {
		return err
	}
	uid, err := mustID(t.UserID)
	if err != nil {
		return err
	}
	did, err := optID(t.DeviceID)
	if err != nil {
		return err
	}
	if t.Scopes == "" {
		t.Scopes = "[]"
	}
	return mapErr(x.q.InsertToken(ctx, gen.InsertTokenParams{
		ID:        id,
		UserID:    uid,
		DeviceID:  did,
		Kind:      string(t.Kind),
		Name:      t.Name,
		TokenHash: t.Hash,
		Scopes:    t.Scopes,
		CreatedAt: db.Millis(t.CreatedAt),
		ExpiresAt: optMs(t.ExpiresAt),
	}))
}

func (x tokenRepo) GetByHash(ctx context.Context, hash string) (*domain.Token, error) {
	t, err := x.q.GetTokenByHash(ctx, hash)
	if err != nil {
		return nil, mapErr(err)
	}
	return toToken(t), nil
}

func (x tokenRepo) Touch(ctx context.Context, id string, at time.Time) error {
	tid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.TouchToken(ctx, gen.TouchTokenParams{LastUsedAt: msPtr(at), ID: tid}))
}

func (x tokenRepo) Revoke(ctx context.Context, id string, at time.Time) error {
	tid, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.RevokeToken(ctx, gen.RevokeTokenParams{RevokedAt: msPtr(at), ID: tid})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x tokenRepo) RevokeForDevice(ctx context.Context, deviceID string, at time.Time) error {
	did, err := mustID(deviceID)
	if err != nil {
		return nil // no such device, nothing to revoke
	}
	return mapErr(x.q.RevokeTokensForDevice(ctx, gen.RevokeTokensForDeviceParams{
		RevokedAt: msPtr(at), DeviceID: &did,
	}))
}

func (x tokenRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Token, error) {
	uid, err := mustID(userID)
	if err != nil {
		return []*domain.Token{}, nil
	}
	rows, err := x.q.ListTokensByUser(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Token, len(rows))
	for i, r := range rows {
		out[i] = toToken(r)
	}
	return out, nil
}

// ── activity ─────────────────────────────────────────────────────────────

type activityRepo repos

func (x activityRepo) Add(ctx context.Context, a *domain.Activity) error {
	id, err := mustID(a.ID)
	if err != nil {
		return err
	}
	uid, err := optID(a.UserID)
	if err != nil {
		return err
	}
	if a.Data == "" {
		a.Data = "{}"
	}
	return mapErr(x.q.InsertActivity(ctx, gen.InsertActivityParams{
		ID:       id,
		At:       db.Millis(a.At),
		UserID:   uid,
		Severity: a.Severity,
		Kind:     a.Kind,
		Message:  a.Message,
		Data:     a.Data,
	}))
}

func (x activityRepo) List(ctx context.Context, limit int) ([]*domain.Activity, error) {
	rows, err := x.q.ListActivity(ctx, int32(min(limit, 10000)))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Activity, len(rows))
	for i, r := range rows {
		out[i] = &domain.Activity{
			ID:       r.ID.String(),
			At:       db.FromMillis(r.At),
			UserID:   idStr(r.UserID),
			Severity: r.Severity,
			Kind:     r.Kind,
			Message:  r.Message,
			Data:     r.Data,
		}
	}
	return out, nil
}
