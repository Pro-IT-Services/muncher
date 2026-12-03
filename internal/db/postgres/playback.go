package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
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
	id, err := mustID(m.ID)
	if err != nil {
		return err
	}
	vid, err := mustID(m.VersionID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertMarker(ctx, gen.UpsertMarkerParams{
		ID: id, VersionID: vid, Kind: m.Kind, StartMs: m.StartMs, EndMs: m.EndMs, Source: m.Source,
		Confidence: markerConfidence(m), Detail: m.Detail, CreatedAt: db.Millis(m.CreatedAt),
	}))
}

func (x playbackRepo) DeleteMarkers(ctx context.Context, versionID, source string) error {
	vid, ok := pid(versionID)
	if !ok {
		return nil
	}
	return mapErr(x.q.DeleteMarkersBySource(ctx, gen.DeleteMarkersBySourceParams{VersionID: vid, Source: source}))
}

func (x playbackRepo) DeleteMarker(ctx context.Context, versionID, kind string) error {
	vid, ok := pid(versionID)
	if !ok {
		return nil
	}
	return mapErr(x.q.DeleteMarker(ctx, gen.DeleteMarkerParams{VersionID: vid, Kind: kind}))
}

func (x playbackRepo) Markers(ctx context.Context, versionID string) ([]*domain.Marker, error) {
	vid, ok := pid(versionID)
	if !ok {
		return []*domain.Marker{}, nil
	}
	rows, err := x.q.ListMarkers(ctx, vid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Marker, len(rows))
	for i, m := range rows {
		out[i] = &domain.Marker{ID: m.ID.String(), VersionID: m.VersionID.String(), Kind: m.Kind, StartMs: m.StartMs,
			EndMs: m.EndMs, Source: m.Source, Confidence: m.Confidence, Detail: m.Detail, CreatedAt: db.FromMillis(m.CreatedAt)}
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
	vid, err := mustID(a.VersionID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertSegmentAnalysis(ctx, gen.UpsertSegmentAnalysisParams{
		VersionID: vid, Signature: a.Signature, Partners: int32(min(a.Partners, 1<<30)), Result: a.Result,
		AnalysedAt: db.Millis(a.AnalysedAt),
	}))
}

func (x playbackRepo) SegmentAnalysis(ctx context.Context, versionID string) (*domain.SegmentAnalysis, error) {
	vid, ok := pid(versionID)
	if !ok {
		return nil, db.ErrNotFound
	}
	r, err := x.q.GetSegmentAnalysis(ctx, vid)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.SegmentAnalysis{VersionID: r.VersionID.String(), Signature: r.Signature, Partners: int(r.Partners),
		Result: r.Result, AnalysedAt: db.FromMillis(r.AnalysedAt)}, nil
}

func (x playbackRepo) CountSegmentAnalyses(ctx context.Context) (int64, error) {
	n, err := x.q.CountSegmentAnalysis(ctx)
	return n, mapErr(err)
}

func (x playbackRepo) SetTrickplay(ctx context.Context, t *domain.Trickplay) error {
	if t.CreatedAt.IsZero() {
		t.CreatedAt = db.Now()
	}
	vid, err := mustID(t.VersionID)
	if err != nil {
		return err
	}
	fid, err := mustID(t.FileID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertTrickplay(ctx, gen.UpsertTrickplayParams{
		VersionID: vid, Width: int32(t.Width), Height: int32(t.Height), IntervalMs: t.IntervalMs,
		TileCols: int32(t.TileCols), TileRows: int32(t.TileRows), ThumbCount: int32(t.ThumbCount), FileID: fid,
		CreatedAt: db.Millis(t.CreatedAt),
	}))
}

func (x playbackRepo) Trickplay(ctx context.Context, versionID string) ([]*domain.Trickplay, error) {
	vid, ok := pid(versionID)
	if !ok {
		return []*domain.Trickplay{}, nil
	}
	rows, err := x.q.ListTrickplay(ctx, vid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Trickplay, len(rows))
	for i, t := range rows {
		out[i] = &domain.Trickplay{VersionID: t.VersionID.String(), Width: int(t.Width), Height: int(t.Height),
			IntervalMs: t.IntervalMs, TileCols: int(t.TileCols), TileRows: int(t.TileRows), ThumbCount: int(t.ThumbCount),
			FileID: t.FileID.String(), CreatedAt: db.FromMillis(t.CreatedAt)}
	}
	return out, nil
}

func (x playbackRepo) DeleteTrickplay(ctx context.Context, versionID string) error {
	vid, ok := pid(versionID)
	if !ok {
		return nil
	}
	return mapErr(x.q.DeleteTrickplay(ctx, vid))
}

func (x playbackRepo) VersionsWithoutTrickplay(ctx context.Context, limit int) ([]string, error) {
	rows, err := x.q.ListVersionsWithoutTrickplay(ctx, int32(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]string, len(rows))
	for i, id := range rows {
		out[i] = id.String()
	}
	return out, nil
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
	id, err := mustID(p.ID)
	if err != nil {
		return err
	}
	uid, err := mustID(p.UserID)
	if err != nil {
		return err
	}
	iid, err := mustID(p.ItemID)
	if err != nil {
		return err
	}
	vid, err := optID(p.VersionID)
	if err != nil {
		return err
	}
	did, err := optID(p.DeviceID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertPlay(ctx, gen.InsertPlayParams{
		ID: id, UserID: uid, ItemID: iid, VersionID: vid, DeviceID: did, StartedAt: db.Millis(p.StartedAt),
		StartPositionMs: p.StartPositionMs, Method: p.Method, TranscodeReasons: p.TranscodeReasons,
		Backend: p.Backend, Client: p.Client, Ip: p.IP,
	}))
}

func (x playbackRepo) StopPlay(ctx context.Context, id, userID string, at time.Time, end *int64, backend string) error {
	pidv, ok := pid(id)
	uid, ok2 := pid(userID)
	if !ok || !ok2 {
		return nil
	}
	return mapErr(x.q.StopPlay(ctx, gen.StopPlayParams{StoppedAt: msPtr(at), EndPositionMs: end, Backend: backend, ID: pidv, UserID: uid}))
}

func (x playbackRepo) RecentPlays(ctx context.Context, limit int) ([]*domain.Play, error) {
	rows, err := x.q.ListPlays(ctx, int32(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Play, len(rows))
	for i, p := range rows {
		out[i] = &domain.Play{ID: p.ID.String(), UserID: p.UserID.String(), ItemID: p.ItemID.String(),
			VersionID: idStr(p.VersionID), DeviceID: idStr(p.DeviceID), StartedAt: db.FromMillis(p.StartedAt),
			StoppedAt: tptr(p.StoppedAt), StartPositionMs: p.StartPositionMs, EndPositionMs: p.EndPositionMs,
			Method: p.Method, TranscodeReasons: p.TranscodeReasons, Backend: p.Backend, Client: p.Client, IP: p.Ip}
	}
	return out, nil
}
