package playback

import (
	"context"
	"encoding/json"
	"time"

	"muncher/internal/domain"
	"muncher/internal/jobs"
	"muncher/internal/playback/markers"
)

// Job kinds and scheduled tasks.
const (
	KindTrickplay = "playback.trickplay"
	KindMarkers   = "playback.markers"
	TaskTrickplay = "playback.trickplay"
	TaskMarkers   = "playback.markers"
)

// MarkersPayload limits marker detection to one library ("" for all).
type MarkersPayload struct {
	LibraryID string `json:"libraryId,omitempty"`
}

// Register adds the analysis jobs and their daily runs.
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
	run.Register(KindMarkers, jobs.KindConfig{
		Concurrency: 1,
		Timeout:     24 * time.Hour,
		Handler: func(ctx context.Context, j *domain.Job, p *jobs.Progress) error {
			st, err := s.LoadSettings(ctx)
			if err != nil || !st.Markers {
				return err
			}
			var pl MarkersPayload
			_ = json.Unmarshal([]byte(j.Payload), &pl)
			if !markers.Available(ctx, s.FFmpeg) && s.Log != nil {
				s.Log.Warn("this FFmpeg has no Chromaprint: only chapter names are used for intros and credits")
			}
			libs, err := s.Store.Libraries().List(ctx)
			if err != nil {
				return err
			}
			for i, l := range libs {
				if pl.LibraryID != "" && l.ID != pl.LibraryID {
					continue
				}
				if err := s.AnalyseLibrary(ctx, l.ID, nil); err != nil {
					return err
				}
				p.Set(float64(i+1) / float64(len(libs)))
			}
			return nil
		},
	})
	sch.Register(jobs.TaskDef{Key: TaskTrickplay, Kind: KindTrickplay, Interval: 24 * time.Hour, Enabled: true,
		Description: "Make seek preview thumbnails for titles that have none"})
	sch.Register(jobs.TaskDef{Key: TaskMarkers, Kind: KindMarkers, Interval: 24 * time.Hour, Enabled: true,
		Description: "Find intros and credits in new episodes"})
}

// QueueAnalysis queues thumbnails and markers after a scan found new files.
func (s *Service) QueueAnalysis(ctx context.Context, run *jobs.Runner, libraryID string) {
	if _, _, err := run.Enqueue(ctx, KindTrickplay, struct{}{}, jobs.Options{DedupeKey: "trickplay", Priority: -5}); err != nil && s.Log != nil {
		s.Log.Warn("queue thumbnails", "err", err)
	}
	if _, _, err := run.Enqueue(ctx, KindMarkers, MarkersPayload{LibraryID: libraryID},
		jobs.Options{DedupeKey: "markers:" + libraryID, Priority: -5}); err != nil && s.Log != nil {
		s.Log.Warn("queue markers", "err", err)
	}
}
