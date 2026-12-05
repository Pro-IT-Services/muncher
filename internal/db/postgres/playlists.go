package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
	"muncher/internal/smartpl"
)

func (x repos) Playlists() db.PlaylistRepo  { return playlistRepo(x) }
func (s *Store) Playlists() db.PlaylistRepo { return s.rp().Playlists() }

type playlistRepo repos

func toPlaylist(id, user uuid.UUID, name, rules string, created, updated, count, dur int64) *domain.Playlist {
	return &domain.Playlist{ID: id.String(), UserID: user.String(), Name: name, CreatedAt: db.FromMillis(created),
		UpdatedAt: db.FromMillis(updated), Count: count, DurationMs: dur, Rules: smartpl.DecodeLoose(rules)}
}

func (x playlistRepo) Insert(ctx context.Context, p *domain.Playlist) error {
	if p.ID == "" {
		p.ID = db.NewID()
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = db.Now()
	}
	p.UpdatedAt = p.CreatedAt
	u, err := ids(p.ID, p.UserID)
	if err != nil {
		return err
	}
	rules, err := smartpl.Encode(p.Rules)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertPlaylist(ctx, gen.InsertPlaylistParams{ID: u[0], UserID: u[1], Name: p.Name, Rules: rules,
		CreatedAt: db.Millis(p.CreatedAt), UpdatedAt: db.Millis(p.UpdatedAt)}))
}

func (x playlistRepo) Get(ctx context.Context, id string) (*domain.Playlist, error) {
	u, err := mustID(id)
	if err != nil {
		return nil, err
	}
	r, err := x.q.GetPlaylist(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	return toPlaylist(r.ID, r.UserID, r.Name, r.Rules, r.CreatedAt, r.UpdatedAt, r.EntryCount, r.DurationMs), nil
}

func (x playlistRepo) ListByUser(ctx context.Context, userID string) ([]*domain.Playlist, error) {
	u, err := mustID(userID)
	if err != nil {
		return []*domain.Playlist{}, nil
	}
	rows, err := x.q.ListUserPlaylists(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Playlist, len(rows))
	for i, r := range rows {
		out[i] = toPlaylist(r.ID, r.UserID, r.Name, r.Rules, r.CreatedAt, r.UpdatedAt, r.EntryCount, r.DurationMs)
	}
	return out, nil
}

func (x playlistRepo) Rename(ctx context.Context, id, name string, now time.Time) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.RenamePlaylist(ctx, gen.RenamePlaylistParams{Name: name, UpdatedAt: db.Millis(now), ID: u})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x playlistRepo) Delete(ctx context.Context, id string) error {
	u, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.DeletePlaylist(ctx, u)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x playlistRepo) Entries(ctx context.Context, playlistID string) ([]*domain.PlaylistEntry, error) {
	u, err := mustID(playlistID)
	if err != nil {
		return []*domain.PlaylistEntry{}, nil
	}
	rows, err := x.q.ListPlaylistEntries(ctx, u)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.PlaylistEntry, len(rows))
	for i, e := range rows {
		out[i] = &domain.PlaylistEntry{ID: e.ID.String(), PlaylistID: e.PlaylistID.String(), ItemID: e.ItemID.String(),
			Position: int(e.Position), AddedAt: db.FromMillis(e.AddedAt)}
	}
	return out, nil
}

func (x playlistRepo) CountEntries(ctx context.Context, playlistID string) (int64, error) {
	u, err := mustID(playlistID)
	if err != nil {
		return 0, err
	}
	n, err := x.q.CountPlaylistEntries(ctx, u)
	return n, mapErr(err)
}

func (x playlistRepo) AddEntries(ctx context.Context, playlistID string, itemIDs []string, now time.Time) ([]*domain.PlaylistEntry, error) {
	pid, err := mustID(playlistID)
	if err != nil {
		return nil, err
	}
	last, err := x.q.LastPlaylistPosition(ctx, pid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.PlaylistEntry, 0, len(itemIDs))
	for i, id := range itemIDs {
		iid, err := mustID(id)
		if err != nil {
			return nil, err
		}
		e := &domain.PlaylistEntry{ID: db.NewID(), PlaylistID: playlistID, ItemID: id, Position: int(last) + 1 + i, AddedAt: now}
		eid, err := mustID(e.ID)
		if err != nil {
			return nil, err
		}
		if err := x.q.InsertPlaylistEntry(ctx, gen.InsertPlaylistEntryParams{ID: eid, PlaylistID: pid, ItemID: iid,
			Position: int32(e.Position), AddedAt: db.Millis(now)}); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, e)
	}
	return out, mapErr(x.q.TouchPlaylist(ctx, gen.TouchPlaylistParams{UpdatedAt: db.Millis(now), ID: pid}))
}

func (x playlistRepo) RemoveEntry(ctx context.Context, playlistID, entryID string, now time.Time) error {
	u, err := ids(playlistID, entryID)
	if err != nil {
		return db.ErrNotFound
	}
	n, err := x.q.DeletePlaylistEntry(ctx, gen.DeletePlaylistEntryParams{ID: u[1], PlaylistID: u[0]})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return mapErr(x.q.TouchPlaylist(ctx, gen.TouchPlaylistParams{UpdatedAt: db.Millis(now), ID: u[0]}))
}

func (x playlistRepo) SetOrder(ctx context.Context, playlistID string, entryIDs []string, now time.Time) error {
	pid, err := mustID(playlistID)
	if err != nil {
		return err
	}
	for i, id := range entryIDs {
		eid, err := mustID(id)
		if err != nil {
			return err
		}
		if err := x.q.SetPlaylistEntryPosition(ctx, gen.SetPlaylistEntryPositionParams{Position: int32(i), ID: eid, PlaylistID: pid}); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(x.q.TouchPlaylist(ctx, gen.TouchPlaylistParams{UpdatedAt: db.Millis(now), ID: pid}))
}

func (x playlistRepo) SetRules(ctx context.Context, id string, rules domain.SmartRules, now time.Time) error {
	enc, err := smartpl.Encode(&rules)
	if err != nil {
		return err
	}
	u, err := mustID(id)
	if err != nil {
		return err
	}
	n, err := x.q.SetPlaylistRules(ctx, gen.SetPlaylistRulesParams{Rules: enc, UpdatedAt: db.Millis(now), ID: u})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}
