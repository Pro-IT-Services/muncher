package sqlite

import (
	"context"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Audio() db.AudioRepo  { return audioRepo(x) }
func (s *Store) Audio() db.AudioRepo { return s.rp().Audio() }

type audioRepo repos

func (x audioRepo) Set(ctx context.Context, a *domain.FileAudio) error {
	if a.UpdatedAt.IsZero() {
		a.UpdatedAt = db.Now()
	}
	return mapErr(x.w.UpsertFileAudio(ctx, gen.UpsertFileAudioParams{FileID: a.FileID, TrackGain: nfloat(a.TrackGain),
		TrackPeak: nfloat(a.TrackPeak), AlbumGain: nfloat(a.AlbumGain), AlbumPeak: nfloat(a.AlbumPeak),
		DelaySamples: nint(a.DelaySamples), PaddingSamples: nint(a.PaddingSamples), Samples: nint64(a.Samples),
		HasLyrics: b2i(a.HasLyrics), SidecarLyrics: b2i(a.SidecarLyrics), UpdatedAt: db.Millis(a.UpdatedAt)}))
}

func (x audioRepo) SetIfMissing(ctx context.Context, a *domain.FileAudio) error {
	if a.UpdatedAt.IsZero() {
		a.UpdatedAt = db.Now()
	}
	return mapErr(x.w.InsertFileAudioIfMissing(ctx, gen.InsertFileAudioIfMissingParams{FileID: a.FileID, TrackGain: nfloat(a.TrackGain),
		TrackPeak: nfloat(a.TrackPeak), AlbumGain: nfloat(a.AlbumGain), AlbumPeak: nfloat(a.AlbumPeak),
		DelaySamples: nint(a.DelaySamples), PaddingSamples: nint(a.PaddingSamples), Samples: nint64(a.Samples),
		HasLyrics: b2i(a.HasLyrics), SidecarLyrics: b2i(a.SidecarLyrics), UpdatedAt: db.Millis(a.UpdatedAt)}))
}

func (x audioRepo) Get(ctx context.Context, fileID string) (*domain.FileAudio, error) {
	a, err := x.r.GetFileAudio(ctx, fileID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.FileAudio{FileID: a.FileID, TrackGain: floatp(a.TrackGain), TrackPeak: floatp(a.TrackPeak),
		AlbumGain: floatp(a.AlbumGain), AlbumPeak: floatp(a.AlbumPeak), DelaySamples: intp(a.DelaySamples),
		PaddingSamples: intp(a.PaddingSamples), Samples: int64p(a.Samples), HasLyrics: a.HasLyrics != 0,
		SidecarLyrics: a.SidecarLyrics != 0, UpdatedAt: db.FromMillis(a.UpdatedAt)}, nil
}

func (x audioRepo) SetSidecar(ctx context.Context, fileID string, sidecar bool) error {
	return mapErr(x.w.SetFileAudioSidecar(ctx, gen.SetFileAudioSidecarParams{SidecarLyrics: b2i(sidecar), FileID: fileID}))
}

func (x audioRepo) Sidecars(ctx context.Context, libraryID string) (map[string]bool, error) {
	rows, err := x.r.ListAudioSidecars(ctx, libraryID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.FileID] = r.SidecarLyrics != 0
	}
	return out, nil
}

func (x audioRepo) WithoutRow(ctx context.Context, max int) ([]*domain.MediaFile, error) {
	rows, err := x.r.ListFilesWithoutAudio(ctx, int64(max))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.MediaFile, len(rows))
	for i, r := range rows {
		out[i] = toFile(r)
	}
	return out, nil
}
