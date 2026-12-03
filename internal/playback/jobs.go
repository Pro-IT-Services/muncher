package playback

import (
	"context"
	"encoding/json"
	"time"

	"muncher/internal/domain"
	"muncher/internal/jobs"
)

// Job kinds and scheduled tasks.
const (
	KindTrickplay = "playback.trickplay"
	KindMarkers   = "playback.markers"
	// KindMarkersItem is an admin's analysis of one title: its own queue,
	// so it does not wait behind a library analysis that is paused.
	KindMarkersItem = "playback.markers.item"
	TaskTrickplay   = "playback.trickplay"
	TaskMarkers     = "playback.markers"
)

// MarkersPayload is what one segment analysis job covers.
type MarkersPayload = SegmentTarget

// Register adds the analysis jobs and their scheduled runs.
func (s *Service) Register(run *jobs.Runner, sch *jobs.Scheduler) {
	run.Register(KindTrickplay, jobs.KindConfig{
		Concurrency: 1,
		Timeout:     24 * time.Hour,
		Handler: func(ctx context.Context, _ *domain.Job, p *jobs.Progress) error {
			st, err := s.LoadSettings(ctx)
			if err != nil || !st.Trickplay {
				return err
			}
			return s.Trick.GenerateMissing(ctx, p.Set)
		},
	})
	analyse := func(ctx context.Context, j *domain.Job, p *jobs.Progress) error {
		st, err := s.LoadSettings(ctx)
		if err != nil {
			return err
		}
		var t SegmentTarget
		_ = json.Unmarshal([]byte(j.Payload), &t)
		// Turned off: only an admin's request for a title still runs.
		if !st.Markers && t.ItemID == "" {
			return nil
		}
		if !s.Markers.Fingerprinting(ctx) {
			s.warn("this FFmpeg has no Chromaprint: intros and credits come from chapter names and the picture only")
		}
		n, err := s.AnalyseSegments(ctx, t, p.Set)
		if n > 0 && s.Log != nil {
			s.Log.Info("intros and credits analysed", "versions", n, "library", t.LibraryID, "item", t.ItemID)
		}
		return err
	}
	// One background analysis at a time: it uses as many processor threads
	// as the settings allow by itself. A paused analysis waits for viewers
	// to finish, which may be long.
	run.Register(KindMarkers, jobs.KindConfig{Concurrency: 1, Timeout: 72 * time.Hour, Handler: analyse})
	run.Register(KindMarkersItem, jobs.KindConfig{Concurrency: 1, Timeout: 6 * time.Hour, Handler: analyse})
	sch.Register(jobs.TaskDef{Key: TaskTrickplay, Kind: KindTrickplay, Interval: 24 * time.Hour, Enabled: true,
		Description: "Make seek preview thumbnails for titles that have none"})
	// New and changed titles only, and only while nobody watches: cheap
	// to run often.
	sch.Register(jobs.TaskDef{Key: TaskMarkers, Kind: KindMarkers, Interval: 6 * time.Hour, Enabled: true,
		Description: "Find intros and credits in new and changed titles, while nobody is watching"})
}

// QueueAnalysis queues thumbnails and markers after a scan found new files.
func (s *Service) QueueAnalysis(ctx context.Context, run *jobs.Runner, libraryID string) {
	if _, _, err := run.Enqueue(ctx, KindTrickplay, struct{}{}, jobs.Options{DedupeKey: "trickplay", Priority: -5}); err != nil {
		s.warn("queue thumbnails", "err", err)
	}
	if _, _, err := run.Enqueue(ctx, KindMarkers, SegmentTarget{LibraryID: libraryID},
		jobs.Options{DedupeKey: "markers:" + libraryID, Priority: -5}); err != nil {
		s.warn("queue markers", "err", err)
	}
}

// QueueSegments queues an analysis an admin asked for.
func (s *Service) QueueSegments(ctx context.Context, run *jobs.Runner, t SegmentTarget) (*domain.Job, error) {
	kind, key := KindMarkers, "markers:"+t.LibraryID
	if t.ItemID != "" {
		kind, key = KindMarkersItem, "markers:item:"+t.ItemID
	}
	j, _, err := run.Enqueue(ctx, kind, t, jobs.Options{DedupeKey: key, Priority: 5})
	return j, err
}
