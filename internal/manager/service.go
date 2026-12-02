package manager

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
	"muncher/internal/secrets"
)

// KindApply is the job that applies or undoes a batch.
const KindApply = "manager.apply"

// ApplyPayload names the batch and the direction.
type ApplyPayload struct {
	BatchID string `json:"batchId"`
	Undo    bool   `json:"undo,omitempty"`
}

// Service ties the manager together for the API.
type Service struct {
	Store    db.Store
	Log      *slog.Logger
	Journal  *Journal
	Box      *secrets.Box
	Images   ImageFiles
	Guide    EpisodeGuide
	StageDir string // prepared content of planned writes
	// Rescan, if set, scans a library after a batch changed it.
	Rescan func(ctx context.Context, libraryID string)
}

// Register adds the apply job.
func (s *Service) Register(run *jobs.Runner) {
	run.Register(KindApply, jobs.KindConfig{
		Concurrency: 1,
		Timeout:     12 * time.Hour,
		Handler: func(ctx context.Context, j *domain.Job, p *jobs.Progress) error {
			var pl ApplyPayload
			if err := json.Unmarshal([]byte(j.Payload), &pl); err != nil {
				return jobs.Permanent(err)
			}
			return s.run(ctx, pl)
		},
	})
}

func (s *Service) run(ctx context.Context, pl ApplyPayload) error {
	b, err := s.Store.Manager().GetBatch(ctx, pl.BatchID)
	if errors.Is(err, db.ErrNotFound) {
		return jobs.Permanent(err)
	}
	if err != nil {
		return err
	}
	// Already where it should be (resumed at startup, or a repeated job).
	if (!pl.Undo && b.State == domain.BatchDone) || (pl.Undo && b.State == domain.BatchUndone) {
		return nil
	}
	if pl.Undo {
		err = s.Journal.Undo(ctx, pl.BatchID)
	} else {
		err = s.Journal.Apply(ctx, pl.BatchID)
	}
	if s.Rescan != nil {
		s.Rescan(ctx, b.LibraryID)
	}
	switch {
	case errors.Is(err, ErrBusy):
		return err // retried
	case err != nil:
		return jobs.Permanent(err) // recorded on the batch; undo is the way back
	}
	return nil
}

// Queue starts applying or undoing a batch in the background.
func (s *Service) Queue(ctx context.Context, run *jobs.Runner, batchID string, undo bool) (*domain.Job, error) {
	b, err := s.Store.Manager().GetBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	lib, err := s.Store.Libraries().Get(ctx, b.LibraryID)
	if err != nil {
		return nil, err
	}
	if lib.WriteMode != "managed" {
		return nil, ErrNotManaged
	}
	switch {
	case !undo && b.State != domain.BatchPlanned && b.State != domain.BatchFailed:
		return nil, ErrState
	case undo && b.State != domain.BatchDone && b.State != domain.BatchFailed:
		return nil, ErrState
	}
	j, _, err := run.Enqueue(ctx, KindApply, ApplyPayload{BatchID: batchID, Undo: undo},
		jobs.Options{DedupeKey: "manager:" + batchID, MaxAttempts: 3})
	return j, err
}

// Discard removes a batch that was never applied, with its prepared files.
func (s *Service) Discard(ctx context.Context, batchID string) error {
	if err := s.Store.Manager().DeleteBatch(ctx, batchID); err != nil {
		return err
	}
	if s.StageDir != "" && !strings.ContainsAny(batchID, `/\.`) {
		_ = os.RemoveAll(filepath.Join(s.StageDir, batchID))
	}
	return nil
}

// ── settings ─────────────────────────────────────────────────────────────

const subtitleSettingsKey = "manager.opensubtitles"

// SubtitleSettings are the OpenSubtitles account and preferred languages.
type SubtitleSettings struct {
	APIKey    string   `json:"apiKey"` // encrypted when stored
	Username  string   `json:"username"`
	Password  string   `json:"password"` // encrypted when stored
	Languages []string `json:"languages"`
}

// LoadSubtitleSettings reads the settings, decrypting the secrets.
func (s *Service) LoadSubtitleSettings(ctx context.Context) (SubtitleSettings, error) {
	var st SubtitleSettings
	raw, err := s.Store.Settings().Get(ctx, subtitleSettingsKey)
	if errors.Is(err, db.ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return SubtitleSettings{}, nil
	}
	// Secrets that cannot be decrypted (database moved to another server)
	// count as missing.
	st.APIKey, _ = s.Box.Decrypt(st.APIKey)
	st.Password, _ = s.Box.Decrypt(st.Password)
	return st, nil
}

// SaveSubtitleSettings stores the settings, encrypting the secrets.
func (s *Service) SaveSubtitleSettings(ctx context.Context, st SubtitleSettings) error {
	key, err := s.Box.Encrypt(st.APIKey)
	if err != nil {
		return err
	}
	pw, err := s.Box.Encrypt(st.Password)
	if err != nil {
		return err
	}
	st.APIKey, st.Password = key, pw
	raw, _ := json.Marshal(st)
	return s.Store.Settings().Set(ctx, subtitleSettingsKey, string(raw))
}

// Subtitles returns a client for the stored account.
func (s *Service) Subtitles(ctx context.Context) (*OpenSubtitles, SubtitleSettings, error) {
	st, err := s.LoadSubtitleSettings(ctx)
	if err != nil {
		return nil, st, err
	}
	if st.APIKey == "" {
		return nil, st, ErrNoSubtitleAccount
	}
	return NewOpenSubtitles(st.APIKey, st.Username, st.Password), st, nil
}

// SetTemplates stores a library's write mode and templates; blank ones
// are the defaults.
func (s *Service) SetTemplates(ctx context.Context, libraryID, writeMode string, t Templates) (*domain.Library, error) {
	t = t.WithDefaults()
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if writeMode != "managed" && writeMode != "readonly" {
		return nil, errors.New("write mode must be managed or readonly")
	}
	lib, err := s.Store.Libraries().Get(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	settings := map[string]any{}
	_ = json.Unmarshal([]byte(lib.Settings), &settings)
	settings["manager"] = t
	raw, _ := json.Marshal(settings)
	lib.Settings, lib.WriteMode, lib.UpdatedAt = string(raw), writeMode, db.Now()
	if err := s.Store.Libraries().Update(ctx, lib); err != nil {
		return nil, err
	}
	return lib, nil
}
