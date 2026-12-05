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

func (x repos) Channels() db.ChannelRepo  { return channelRepo(x) }
func (s *Store) Channels() db.ChannelRepo { return s.rp().Channels() }

type channelRepo repos

func toChannel(c gen.NotifyChannel) *domain.NotifyChannel {
	return &domain.NotifyChannel{ID: c.ID, Kind: c.Kind, Name: c.Name, Enabled: c.Enabled != 0, Config: c.Config,
		SecretEnc: c.SecretEnc, AllowLocal: c.AllowLocal != 0, Events: c.Events, LastStatus: c.LastStatus,
		LastAt: tptr(c.LastAt), CreatedAt: db.FromMillis(c.CreatedAt), UpdatedAt: db.FromMillis(c.UpdatedAt)}
}

func (x channelRepo) List(ctx context.Context) ([]*domain.NotifyChannel, error) {
	rows, err := x.r.ListNotifyChannels(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.NotifyChannel, len(rows))
	for i, c := range rows {
		out[i] = toChannel(c)
	}
	return out, nil
}

func (x channelRepo) Get(ctx context.Context, id string) (*domain.NotifyChannel, error) {
	c, err := x.r.GetNotifyChannel(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, db.ErrNotFound
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return toChannel(c), nil
}

func (x channelRepo) Insert(ctx context.Context, c *domain.NotifyChannel) error {
	if c.ID == "" {
		c.ID = db.NewID()
	}
	now := db.Now()
	c.CreatedAt, c.UpdatedAt = now, now
	return mapErr(x.w.InsertNotifyChannel(ctx, gen.InsertNotifyChannelParams{ID: c.ID, Kind: c.Kind, Name: c.Name,
		Enabled: b2i(c.Enabled), Config: c.Config, SecretEnc: c.SecretEnc, AllowLocal: b2i(c.AllowLocal), Events: c.Events,
		CreatedAt: db.Millis(now), UpdatedAt: db.Millis(now)}))
}

func (x channelRepo) Update(ctx context.Context, c *domain.NotifyChannel) error {
	c.UpdatedAt = db.Now()
	n, err := x.w.UpdateNotifyChannel(ctx, gen.UpdateNotifyChannelParams{Name: c.Name, Enabled: b2i(c.Enabled),
		Config: c.Config, SecretEnc: c.SecretEnc, AllowLocal: b2i(c.AllowLocal), Events: c.Events,
		UpdatedAt: db.Millis(c.UpdatedAt), ID: c.ID})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x channelRepo) SetStatus(ctx context.Context, id, status string, at time.Time) error {
	return mapErr(x.w.SetNotifyChannelStatus(ctx, gen.SetNotifyChannelStatusParams{LastStatus: status, LastAt: ms(at), ID: id}))
}

func (x channelRepo) Delete(ctx context.Context, id string) error {
	n, err := x.w.DeleteNotifyChannel(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x channelRepo) Prefs(ctx context.Context, userID string) (*domain.NotifyPrefs, error) {
	p, err := x.r.GetNotifyPrefs(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, db.ErrNotFound
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.NotifyPrefs{UserID: p.UserID, Email: p.Email, NtfyTopic: p.NtfyTopic, Routes: p.Routes,
		UpdatedAt: db.FromMillis(p.UpdatedAt), EmailVerified: p.EmailVerified != 0, VerifyHash: p.VerifyHash,
		VerifyExpires: db.FromMillis(p.VerifyExpires), VerifyAttempts: int(p.VerifyAttempts), VerifySent: p.VerifySent}, nil
}

func (x channelRepo) SavePrefs(ctx context.Context, p *domain.NotifyPrefs) error {
	p.UpdatedAt = db.Now()
	return mapErr(x.w.UpsertNotifyPrefs(ctx, gen.UpsertNotifyPrefsParams{UserID: p.UserID, Email: p.Email,
		NtfyTopic: p.NtfyTopic, Routes: p.Routes, UpdatedAt: db.Millis(p.UpdatedAt), EmailVerified: b2i(p.EmailVerified),
		VerifyHash: p.VerifyHash, VerifyExpires: verifyMillis(p.VerifyExpires), VerifyAttempts: int64(p.VerifyAttempts),
		VerifySent: p.VerifySent}))
}

// verifyMillis stores "no expiry" as 0.
func verifyMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return db.Millis(t)
}

func (x channelRepo) PlayingSince(ctx context.Context, since, playsSince time.Time) ([]string, error) {
	ids, err := x.r.ListUsersPlayingSince(ctx, gen.ListUsersPlayingSinceParams{Since: ms(since), PlaysSince: db.Millis(playsSince)})
	if ids == nil {
		ids = []string{}
	}
	return ids, mapErr(err)
}
