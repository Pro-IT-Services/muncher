package sqlite

import (
	"context"
	"database/sql"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

// repos routes writes to w and reads to r. Inside a transaction both are the
// transaction's queries.
type repos struct {
	w   *gen.Queries
	r   *gen.Queries
	raw queryer // for hand-written queries (full-text search)
}

func (s *Store) rp() repos { return repos{w: s.qw, r: s.qr, raw: s.r} }

func (x repos) Settings() db.SettingsRepo { return settingsRepo(x) }
func (x repos) Users() db.UserRepo        { return userRepo(x) }
func (x repos) Devices() db.DeviceRepo    { return deviceRepo(x) }
func (x repos) Tokens() db.TokenRepo      { return tokenRepo(x) }
func (x repos) Activity() db.ActivityRepo { return activityRepo(x) }

// ── conversions ──────────────────────────────────────────────────────────

func nstr(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func nms(t *time.Time) sql.NullInt64 {
	if t == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: db.Millis(*t), Valid: true}
}

func ms(t time.Time) sql.NullInt64 { return sql.NullInt64{Int64: db.Millis(t), Valid: true} }

func tptr(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := db.FromMillis(n.Int64)
	return &t
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// ── settings ─────────────────────────────────────────────────────────────

type settingsRepo repos

func (x settingsRepo) Get(ctx context.Context, key string) (string, error) {
	v, err := x.r.GetSetting(ctx, key)
	return v, mapErr(err)
}

func (x settingsRepo) Set(ctx context.Context, key, value string) error {
	return mapErr(x.w.UpsertSetting(ctx, gen.UpsertSettingParams{
		Key: key, Value: value, UpdatedAt: db.Millis(db.Now()),
	}))
}

func (x settingsRepo) All(ctx context.Context) (map[string]string, error) {
	rows, err := x.r.ListSettings(ctx)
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
		ID:               u.ID,
		Username:         u.Username,
		DisplayName:      u.DisplayName,
		PasswordHash:     u.PasswordHash,
		Role:             domain.Role(u.Role),
		Disabled:         u.IsDisabled != 0,
		MaxContentRating: u.MaxContentRating.String,
		Prefs:            u.Prefs,
		CreatedAt:        db.FromMillis(u.CreatedAt),
		LastLoginAt:      tptr(u.LastLoginAt),
		AllLibraries:     u.AllLibraries != 0,
		MaxAge:           intp(u.MaxAge),
		BlockUnrated:     u.BlockUnrated != 0,
		Language:         u.Language,
		MaxQualityHome:   u.MaxQualityHome,
		MaxQualityAway:   u.MaxQualityAway,
	}
}

func (x userRepo) Create(ctx context.Context, u *domain.User) error {
	if u.Prefs == "" {
		u.Prefs = "{}"
	}
	return mapErr(x.w.CreateUser(ctx, gen.CreateUserParams{
		ID:               u.ID,
		Username:         u.Username,
		UsernameNorm:     domain.NormalizeUsername(u.Username),
		DisplayName:      u.DisplayName,
		PasswordHash:     u.PasswordHash,
		Role:             string(u.Role),
		IsDisabled:       b2i(u.Disabled),
		MaxContentRating: nstr(u.MaxContentRating),
		Prefs:            u.Prefs,
		CreatedAt:        db.Millis(u.CreatedAt),
		AllLibraries:     b2i(u.AllLibraries),
		MaxAge:           nint(u.MaxAge),
		BlockUnrated:     b2i(u.BlockUnrated),
	}))
}

func (x userRepo) Get(ctx context.Context, id string) (*domain.User, error) {
	u, err := x.r.GetUserByID(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toUser(u), nil
}

func (x userRepo) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	u, err := x.r.GetUserByUsernameNorm(ctx, domain.NormalizeUsername(username))
	if err != nil {
		return nil, mapErr(err)
	}
	return toUser(u), nil
}

func (x userRepo) List(ctx context.Context) ([]*domain.User, error) {
	rows, err := x.r.ListUsers(ctx)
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
	n, err := x.r.CountUsers(ctx)
	return n, mapErr(err)
}

func (x userRepo) CountByRole(ctx context.Context, role domain.Role) (int64, error) {
	n, err := x.r.CountUsersByRole(ctx, string(role))
	return n, mapErr(err)
}

func (x userRepo) SetLastLogin(ctx context.Context, id string, at time.Time) error {
	return mapErr(x.w.SetUserLastLogin(ctx, gen.SetUserLastLoginParams{LastLoginAt: ms(at), ID: id}))
}

func (x userRepo) SetPasswordHash(ctx context.Context, id, hash string) error {
	n, err := x.w.SetUserPasswordHash(ctx, gen.SetUserPasswordHashParams{PasswordHash: hash, ID: id})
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
		ID:             d.ID,
		UserID:         d.UserID,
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
	return mapErr(x.w.InsertDevice(ctx, gen.InsertDeviceParams{
		ID:             d.ID,
		UserID:         d.UserID,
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
	return mapErr(x.w.UpdateDeviceSeen(ctx, gen.UpdateDeviceSeenParams{
		Name:          d.Name,
		Client:        d.Client,
		ClientVersion: d.ClientVersion,
		Platform:      d.Platform,
		LastSeenAt:    db.Millis(d.LastSeenAt),
		LastIp:        d.LastIP,
		ID:            d.ID,
	}))
}

func (x deviceRepo) Get(ctx context.Context, id string) (*domain.Device, error) {
	d, err := x.r.GetDevice(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toDevice(d), nil
}

func (x deviceRepo) GetByClientID(ctx context.Context, userID, clientID string) (*domain.Device, error) {
	d, err := x.r.GetDeviceByClientID(ctx, gen.GetDeviceByClientIDParams{UserID: userID, ClientDeviceID: clientID})
	if err != nil {
		return nil, mapErr(err)
	}
	return toDevice(d), nil
}

func (x deviceRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Device, error) {
	rows, err := x.r.ListDevicesByUser(ctx, userID)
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
	n, err := x.w.DeleteDevice(ctx, gen.DeleteDeviceParams{ID: id, UserID: userID})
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
		ID:         t.ID,
		UserID:     t.UserID,
		DeviceID:   t.DeviceID.String,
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
	if t.Scopes == "" {
		t.Scopes = "[]"
	}
	return mapErr(x.w.InsertToken(ctx, gen.InsertTokenParams{
		ID:        t.ID,
		UserID:    t.UserID,
		DeviceID:  nstr(t.DeviceID),
		Kind:      string(t.Kind),
		Name:      t.Name,
		TokenHash: t.Hash,
		Scopes:    t.Scopes,
		CreatedAt: db.Millis(t.CreatedAt),
		ExpiresAt: nms(t.ExpiresAt),
	}))
}

func (x tokenRepo) GetByHash(ctx context.Context, hash string) (*domain.Token, error) {
	t, err := x.r.GetTokenByHash(ctx, hash)
	if err != nil {
		return nil, mapErr(err)
	}
	return toToken(t), nil
}

func (x tokenRepo) Touch(ctx context.Context, id string, at time.Time) error {
	return mapErr(x.w.TouchToken(ctx, gen.TouchTokenParams{LastUsedAt: ms(at), ID: id}))
}

func (x tokenRepo) Revoke(ctx context.Context, id string, at time.Time) error {
	n, err := x.w.RevokeToken(ctx, gen.RevokeTokenParams{RevokedAt: ms(at), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x tokenRepo) RevokeForDevice(ctx context.Context, deviceID string, at time.Time) error {
	return mapErr(x.w.RevokeTokensForDevice(ctx, gen.RevokeTokensForDeviceParams{
		RevokedAt: ms(at), DeviceID: nstr(deviceID),
	}))
}

func (x tokenRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Token, error) {
	rows, err := x.r.ListTokensByUser(ctx, userID)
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
	if a.Data == "" {
		a.Data = "{}"
	}
	return mapErr(x.w.InsertActivity(ctx, gen.InsertActivityParams{
		ID:       a.ID,
		At:       db.Millis(a.At),
		UserID:   nstr(a.UserID),
		Severity: a.Severity,
		Kind:     a.Kind,
		Message:  a.Message,
		Data:     a.Data,
	}))
}

func (x activityRepo) List(ctx context.Context, limit int) ([]*domain.Activity, error) {
	rows, err := x.r.ListActivity(ctx, int64(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Activity, len(rows))
	for i, r := range rows {
		out[i] = &domain.Activity{
			ID:       r.ID,
			At:       db.FromMillis(r.At),
			UserID:   r.UserID.String,
			Severity: r.Severity,
			Kind:     r.Kind,
			Message:  r.Message,
			Data:     r.Data,
		}
	}
	return out, nil
}
