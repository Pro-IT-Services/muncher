package postgres

import (
	"context"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Audio() db.AudioRepo  { return audioRepo(x) }
func (s *Store) Audio() db.AudioRepo { return s.rp().Audio() }

type audioRepo repos

func (x audioRepo) Set(ctx context.Context, a *domain.FileAudio) error {
	if a.UpdatedAt.IsZero() {
		a.UpdatedAt = db.Now()
	}
	id, err := mustID(a.FileID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertFileAudio(ctx, gen.UpsertFileAudioParams{FileID: id, TrackGain: a.TrackGain, TrackPeak: a.TrackPeak,
		AlbumGain: a.AlbumGain, AlbumPeak: a.AlbumPeak, DelaySamples: i32(a.DelaySamples), PaddingSamples: i32(a.PaddingSamples),
		Samples: a.Samples, HasLyrics: a.HasLyrics, SidecarLyrics: a.SidecarLyrics, UpdatedAt: db.Millis(a.UpdatedAt)}))
}

func (x audioRepo) SetIfMissing(ctx context.Context, a *domain.FileAudio) error {
	if a.UpdatedAt.IsZero() {
		a.UpdatedAt = db.Now()
	}
	id, err := mustID(a.FileID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertFileAudioIfMissing(ctx, gen.InsertFileAudioIfMissingParams{FileID: id, TrackGain: a.TrackGain,
		TrackPeak: a.TrackPeak, AlbumGain: a.AlbumGain, AlbumPeak: a.AlbumPeak, DelaySamples: i32(a.DelaySamples),
		PaddingSamples: i32(a.PaddingSamples), Samples: a.Samples, HasLyrics: a.HasLyrics, SidecarLyrics: a.SidecarLyrics,
		UpdatedAt: db.Millis(a.UpdatedAt)}))
}

func (x audioRepo) Get(ctx context.Context, fileID string) (*domain.FileAudio, error) {
	id, err := mustID(fileID)
	if err != nil {
		return nil, err
	}
	a, err := x.q.GetFileAudio(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.FileAudio{FileID: a.FileID.String(), TrackGain: a.TrackGain, TrackPeak: a.TrackPeak, AlbumGain: a.AlbumGain,
		AlbumPeak: a.AlbumPeak, DelaySamples: fromI32(a.DelaySamples), PaddingSamples: fromI32(a.PaddingSamples),
		Samples: a.Samples, HasLyrics: a.HasLyrics, SidecarLyrics: a.SidecarLyrics, UpdatedAt: db.FromMillis(a.UpdatedAt)}, nil
}

func (x audioRepo) SetSidecar(ctx context.Context, fileID string, sidecar bool) error {
	id, err := mustID(fileID)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetFileAudioSidecar(ctx, gen.SetFileAudioSidecarParams{SidecarLyrics: sidecar, FileID: id}))
}

func (x audioRepo) Sidecars(ctx context.Context, libraryID string) (map[string]bool, error) {
	id, err := mustID(libraryID)
	if err != nil {
		return map[string]bool{}, nil
	}
	rows, err := x.q.ListAudioSidecars(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.FileID.String()] = r.SidecarLyrics
	}
	return out, nil
}

func (x audioRepo) WithoutRow(ctx context.Context, max int) ([]*domain.MediaFile, error) {
	rows, err := x.q.ListFilesWithoutAudio(ctx, int32(max))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.MediaFile, len(rows))
	for i, r := range rows {
		out[i] = toFile(r)
	}
	return out, nil
}
