package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Playback() db.PlaybackRepo  { return playbackRepo(x) }
func (s *Store) Playback() db.PlaybackRepo { return s.rp().Playback() }

type playbackRepo repos

func (x playbackRepo) SetMarker(ctx context.Context, m *domain.Marker) error {
	if m.ID == "" {
		m.ID = db.NewID()
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = db.Now()
	}
	return mapErr(x.w.UpsertMarker(ctx, gen.UpsertMarkerParams{
		ID: m.ID, VersionID: m.VersionID, Kind: m.Kind, StartMs: m.StartMs, EndMs: m.EndMs, Source: m.Source,
		Confidence: markerConfidence(m), Detail: m.Detail, CreatedAt: db.Millis(m.CreatedAt),
	}))
}

func (x playbackRepo) DeleteMarkers(ctx context.Context, versionID, source string) error {
	return mapErr(x.w.DeleteMarkersBySource(ctx, gen.DeleteMarkersBySourceParams{VersionID: versionID, Source: source}))
}

func (x playbackRepo) DeleteMarker(ctx context.Context, versionID, kind string) error {
	return mapErr(x.w.DeleteMarker(ctx, gen.DeleteMarkerParams{VersionID: versionID, Kind: kind}))
}

func (x playbackRepo) Markers(ctx context.Context, versionID string) ([]*domain.Marker, error) {
	rows, err := x.r.ListMarkers(ctx, versionID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Marker, len(rows))
	for i, m := range rows {
		out[i] = &domain.Marker{ID: m.ID, VersionID: m.VersionID, Kind: m.Kind, StartMs: m.StartMs, EndMs: m.EndMs,
			Source: m.Source, Confidence: m.Confidence, Detail: m.Detail, CreatedAt: db.FromMillis(m.CreatedAt)}
	}
	return out, nil
}

// markerConfidence is 1 for markers that are not detected and carry none.
func markerConfidence(m *domain.Marker) float64 {
	if m.Confidence <= 0 || m.Confidence > 1 {
		return 1
	}
	return m.Confidence
}

func (x playbackRepo) SetSegmentAnalysis(ctx context.Context, a *domain.SegmentAnalysis) error {
	if a.AnalysedAt.IsZero() {
		a.AnalysedAt = db.Now()
	}
	return mapErr(x.w.UpsertSegmentAnalysis(ctx, gen.UpsertSegmentAnalysisParams{
		VersionID: a.VersionID, Signature: a.Signature, Partners: int64(a.Partners), Result: a.Result,
		AnalysedAt: db.Millis(a.AnalysedAt),
	}))
}

func (x playbackRepo) SegmentAnalysis(ctx context.Context, versionID string) (*domain.SegmentAnalysis, error) {
	r, err := x.r.GetSegmentAnalysis(ctx, versionID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.SegmentAnalysis{VersionID: r.VersionID, Signature: r.Signature, Partners: int(r.Partners), Result: r.Result,
		AnalysedAt: db.FromMillis(r.AnalysedAt)}, nil
}

func (x playbackRepo) CountSegmentAnalyses(ctx context.Context) (int64, error) {
	n, err := x.r.CountSegmentAnalysis(ctx)
	return n, mapErr(err)
}

func (x playbackRepo) SetTrickplay(ctx context.Context, t *domain.Trickplay) error {
	if t.CreatedAt.IsZero() {
		t.CreatedAt = db.Now()
	}
	return mapErr(x.w.UpsertTrickplay(ctx, gen.UpsertTrickplayParams{
		VersionID: t.VersionID, Width: int64(t.Width), Height: int64(t.Height), IntervalMs: t.IntervalMs,
		TileCols: int64(t.TileCols), TileRows: int64(t.TileRows), ThumbCount: int64(t.ThumbCount), FileID: t.FileID,
		CreatedAt: db.Millis(t.CreatedAt),
	}))
}

func (x playbackRepo) Trickplay(ctx context.Context, versionID string) ([]*domain.Trickplay, error) {
	rows, err := x.r.ListTrickplay(ctx, versionID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Trickplay, len(rows))
	for i, t := range rows {
		out[i] = &domain.Trickplay{VersionID: t.VersionID, Width: int(t.Width), Height: int(t.Height),
			IntervalMs: t.IntervalMs, TileCols: int(t.TileCols), TileRows: int(t.TileRows), ThumbCount: int(t.ThumbCount),
			FileID: t.FileID, CreatedAt: db.FromMillis(t.CreatedAt)}
	}
	return out, nil
}

func (x playbackRepo) DeleteTrickplay(ctx context.Context, versionID string) error {
	return mapErr(x.w.DeleteTrickplay(ctx, versionID))
}

func (x playbackRepo) VersionsWithoutTrickplay(ctx context.Context, limit int) ([]string, error) {
	ids, err := x.r.ListVersionsWithoutTrickplay(ctx, int64(limit))
	return ids, mapErr(err)
}

func (x playbackRepo) StartPlay(ctx context.Context, p *domain.Play) error {
	if p.ID == "" {
		p.ID = db.NewID()
	}
	if p.StartedAt.IsZero() {
		p.StartedAt = db.Now()
	}
	if p.TranscodeReasons == "" {
		p.TranscodeReasons = "[]"
	}
	return mapErr(x.w.InsertPlay(ctx, gen.InsertPlayParams{
		ID: p.ID, UserID: p.UserID, ItemID: p.ItemID, VersionID: nstr(p.VersionID), DeviceID: nstr(p.DeviceID),
		StartedAt: db.Millis(p.StartedAt), StartPositionMs: p.StartPositionMs, Method: p.Method,
		TranscodeReasons: p.TranscodeReasons, Backend: p.Backend, Client: p.Client, Ip: p.IP,
	}))
}

func (x playbackRepo) StopPlay(ctx context.Context, id, userID string, at time.Time, end *int64, backend string) error {
	return mapErr(x.w.StopPlay(ctx, gen.StopPlayParams{StoppedAt: ms(at), EndPositionMs: nint64(end), Backend: backend, ID: id, UserID: userID}))
}

func (x playbackRepo) RecentPlays(ctx context.Context, limit int) ([]*domain.Play, error) {
	rows, err := x.r.ListPlays(ctx, int64(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Play, len(rows))
	for i, p := range rows {
		out[i] = &domain.Play{ID: p.ID, UserID: p.UserID, ItemID: p.ItemID, VersionID: p.VersionID.String,
			DeviceID: p.DeviceID.String, StartedAt: db.FromMillis(p.StartedAt), StoppedAt: tptr(p.StoppedAt),
			StartPositionMs: p.StartPositionMs, EndPositionMs: int64p(p.EndPositionMs), Method: p.Method,
			TranscodeReasons: p.TranscodeReasons, Backend: p.Backend, Client: p.Client, IP: p.Ip}
	}
	return out, nil
}
