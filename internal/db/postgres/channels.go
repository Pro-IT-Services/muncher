package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Channels() db.ChannelRepo  { return channelRepo(x) }
func (s *Store) Channels() db.ChannelRepo { return s.rp().Channels() }

type channelRepo repos

func toChannel(c gen.NotifyChannel) *domain.NotifyChannel {
	return &domain.NotifyChannel{ID: c.ID.String(), Kind: c.Kind, Name: c.Name, Enabled: c.Enabled, Config: c.Config,
		SecretEnc: c.SecretEnc, AllowLocal: c.AllowLocal, Events: c.Events, LastStatus: c.LastStatus,
		LastAt: tptr(c.LastAt), CreatedAt: db.FromMillis(c.CreatedAt), UpdatedAt: db.FromMillis(c.UpdatedAt)}
}

func (x channelRepo) List(ctx context.Context) ([]*domain.NotifyChannel, error) {
	rows, err := x.q.ListNotifyChannels(ctx)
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
	uid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	c, err := x.q.GetNotifyChannel(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toChannel(c), nil
}

func (x channelRepo) Insert(ctx context.Context, c *domain.NotifyChannel) error {
	if c.ID == "" {
		c.ID = db.NewID()
	}
	id, err := mustID(c.ID)
	if err != nil {
		return err
	}
	now := db.Now()
	c.CreatedAt, c.UpdatedAt = now, now
	return mapErr(x.q.InsertNotifyChannel(ctx, gen.InsertNotifyChannelParams{ID: id, Kind: c.Kind, Name: c.Name,
		Enabled: c.Enabled, Config: c.Config, SecretEnc: c.SecretEnc, AllowLocal: c.AllowLocal, Events: c.Events,
		CreatedAt: db.Millis(now), UpdatedAt: db.Millis(now)}))
}

func (x channelRepo) Update(ctx context.Context, c *domain.NotifyChannel) error {
	id, err := mustID(c.ID)
	if err != nil {
		return err
	}
	c.UpdatedAt = db.Now()
	n, err := x.q.UpdateNotifyChannel(ctx, gen.UpdateNotifyChannelParams{Name: c.Name, Enabled: c.Enabled,
		Config: c.Config, SecretEnc: c.SecretEnc, AllowLocal: c.AllowLocal, Events: c.Events,
		UpdatedAt: db.Millis(c.UpdatedAt), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x channelRepo) SetStatus(ctx context.Context, id, status string, at time.Time) error {
	uid, err := mustID(id)
	if err != nil {
		return err
	}
	m := db.Millis(at)
	return mapErr(x.q.SetNotifyChannelStatus(ctx, gen.SetNotifyChannelStatusParams{LastStatus: status, LastAt: &m, ID: uid}))
}

func (x channelRepo) Delete(ctx context.Context, id string) error {
	uid, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.DeleteNotifyChannel(ctx, uid)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x channelRepo) Prefs(ctx context.Context, userID string) (*domain.NotifyPrefs, error) {
	uid, err := mustID(userID)
	if err != nil {
		return nil, err
	}
	p, err := x.q.GetNotifyPrefs(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.NotifyPrefs{UserID: p.UserID.String(), Email: p.Email, NtfyTopic: p.NtfyTopic, Routes: p.Routes,
		UpdatedAt: db.FromMillis(p.UpdatedAt), EmailVerified: p.EmailVerified, VerifyHash: p.VerifyHash,
		VerifyExpires: db.FromMillis(p.VerifyExpires), VerifyAttempts: int(p.VerifyAttempts), VerifySent: p.VerifySent}, nil
}

func (x channelRepo) SavePrefs(ctx context.Context, p *domain.NotifyPrefs) error {
	uid, err := mustID(p.UserID)
	if err != nil {
		return err
	}
	p.UpdatedAt = db.Now()
	return mapErr(x.q.UpsertNotifyPrefs(ctx, gen.UpsertNotifyPrefsParams{UserID: uid, Email: p.Email,
		NtfyTopic: p.NtfyTopic, Routes: p.Routes, UpdatedAt: db.Millis(p.UpdatedAt), EmailVerified: p.EmailVerified,
		VerifyHash: p.VerifyHash, VerifyExpires: verifyMillis(p.VerifyExpires), VerifyAttempts: int32(p.VerifyAttempts),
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
	sm := db.Millis(since)
	ids, err := x.q.ListUsersPlayingSince(ctx, gen.ListUsersPlayingSinceParams{Since: &sm, PlaysSince: db.Millis(playsSince)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out, nil
}
