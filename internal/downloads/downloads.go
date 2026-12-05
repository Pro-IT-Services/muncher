// Package downloads lets people take titles with them: the original file
// as it is, or a smaller MP4 copy (1080p, 720p or 480p, H.264 and stereo
// AAC, with the file's text subtitles) that the server makes in the
// background and keeps for a few days.
package downloads

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/jobs"
	"muncher/internal/library"
	"muncher/internal/probe"
	"muncher/internal/subtitle"
)

// Job kinds and the scheduled task.
const (
	KindConvert = "downloads.convert"
	KindCleanup = "downloads.cleanup"
	TaskCleanup = "downloads.cleanup"
)

// Errors the API turns into answers.
var (
	ErrNotAllowed = errors.New("your account may not download")
	ErrNoFFmpeg   = errors.New("smaller copies need FFmpeg on the server")
	ErrTooMany    = errors.New("you have too many copies; remove some first")
	ErrBadInput   = errors.New("invalid download")
	ErrNotReady   = errors.New("the copy is not ready")
)

const keySettings = "downloads.settings"

// Settings say who may download and how long copies are kept. Admins may
// always download.
type Settings struct {
	Enabled          bool `json:"enabled"`
	UsersCan         bool `json:"usersCan"`
	ChildrenCan      bool `json:"childrenCan"`
	Converted        bool `json:"converted"` // smaller copies may be made
	KeepDays         int  `json:"keepDays"`
	MaxCopiesPerUser int  `json:"maxCopiesPerUser"`
}

// DefaultSettings are used until an admin changes them.
func DefaultSettings() Settings {
	return Settings{Enabled: true, UsersCan: true, Converted: true, KeepDays: 7, MaxCopiesPerUser: 20}
}

// Validate checks the numbers.
func (s Settings) Validate() error {
	if s.KeepDays < 1 || s.KeepDays > 90 {
		return errors.New("copies are kept 1 to 90 days")
	}
	if s.MaxCopiesPerUser < 1 || s.MaxCopiesPerUser > 500 {
		return errors.New("each person may have 1 to 500 copies")
	}
	return nil
}

// Service makes and serves downloads.
type Service struct {
	Store  db.Store
	FFmpeg string
	Dir    string // where copies are kept (in the cache folder)
	Log    *slog.Logger
	Bus    *events.Bus
	Runner *jobs.Runner
}

// LoadSettings reads the settings.
func (s *Service) LoadSettings(ctx context.Context) (Settings, error) {
	st := DefaultSettings()
	raw, err := s.Store.Settings().Get(ctx, keySettings)
	if errors.Is(err, db.ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if json.Unmarshal([]byte(raw), &st) != nil {
		return DefaultSettings(), nil
	}
	return st, nil
}

// SaveSettings stores the settings.
func (s *Service) SaveSettings(ctx context.Context, st Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(st)
	return s.Store.Settings().Set(ctx, keySettings, string(b))
}

// Allowed reports whether u may download, and whether smaller copies can be made.
func (s *Service) Allowed(ctx context.Context, u *domain.User) (files, copies bool, err error) {
	st, err := s.LoadSettings(ctx)
	if err != nil {
		return false, false, err
	}
	// An admin (or the invite the account came from) may have decided for
	// this person instead of the rule for their role.
	var own *bool
	if !u.Role.IsAdmin() {
		rt, err := s.Store.Users().Rights(ctx, u.ID)
		switch {
		case err == nil:
			own = rt.CanDownload
		case !errors.Is(err, db.ErrNotFound):
			return false, false, err
		}
	}
	switch {
	case u.Disabled:
		files = false
	case u.Role.IsAdmin():
		files = true
	case !st.Enabled:
		files = false
	case own != nil:
		files = *own
	case u.Role == domain.RoleChild:
		files = st.ChildrenCan
	default:
		files = st.UsersCan
	}
	return files, files && st.Converted && s.FFmpeg != "", nil
}

// Path is where a copy's file is kept.
func (s *Service) Path(d *domain.Download) string { return filepath.Join(s.Dir, d.ID+".mp4") }

var unsafeName = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]+`)

// FileName is a title's name for a file, e.g. "Lost S01E02 Pilot.mp4".
func FileName(it *domain.Item, showTitle, suffix, ext string) string {
	name := it.Title
	if it.Kind == domain.ItemEpisode && it.ParentIndexNumber != nil && it.IndexNumber != nil {
		name = fmt.Sprintf("%s S%02dE%02d %s", showTitle, *it.ParentIndexNumber, *it.IndexNumber, it.Title)
	} else if it.Year != nil {
		name = fmt.Sprintf("%s (%d)", it.Title, *it.Year)
	}
	if suffix != "" {
		name += " " + suffix
	}
	name = strings.TrimSpace(unsafeName.ReplaceAllString(name, " "))
	if name == "" {
		name = "video"
	}
	return name + "." + strings.TrimPrefix(ext, ".")
}

// Create asks for a smaller copy of an item's version.
func (s *Service) Create(ctx context.Context, u *domain.User, it *domain.Item, versionID, quality string) (*domain.Download, error) {
	_, copies, err := s.Allowed(ctx, u)
	if err != nil {
		return nil, err
	}
	if !copies {
		if s.FFmpeg == "" {
			return nil, ErrNoFFmpeg
		}
		return nil, ErrNotAllowed
	}
	if !it.Kind.Playable() || !slices.Contains(domain.DownloadQualities, quality) {
		return nil, ErrBadInput
	}
	if vis, err := s.Store.Items().Visible(ctx, u.ID, it.ID); err != nil {
		return nil, err
	} else if !vis {
		return nil, db.ErrNotFound
	}
	versions, err := s.Store.Media().ListVersions(ctx, it.ID)
	if err != nil {
		return nil, err
	}
	var v *domain.Version
	for _, cand := range versions {
		if versionID == "" || cand.ID == versionID {
			v = cand
			break
		}
	}
	if v == nil {
		return nil, ErrBadInput
	}
	st, err := s.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	if n, err := s.Store.Downloads().CountActive(ctx, u.ID); err != nil {
		return nil, err
	} else if n >= int64(st.MaxCopiesPerUser) && !u.Role.IsAdmin() {
		return nil, ErrTooMany
	}
	show := ""
	if it.ShowID != "" {
		if sh, err := s.Store.Items().Get(ctx, it.ShowID); err == nil {
			show = sh.Title
		}
	}
	d := &domain.Download{UserID: u.ID, ItemID: it.ID, VersionID: v.ID, Quality: quality, State: domain.DownloadQueued,
		FileName: FileName(it, show, quality, "mp4")}
	if err := s.Store.Downloads().Insert(ctx, d); err != nil {
		return nil, err
	}
	if _, _, err := s.Runner.Enqueue(ctx, KindConvert, map[string]string{"downloadId": d.ID},
		jobs.Options{DedupeKey: "download:" + d.ID, MaxAttempts: 2}); err != nil {
		return nil, err
	}
	s.publish(d)
	return d, nil
}

// Delete removes a copy and its file.
func (s *Service) Delete(ctx context.Context, d *domain.Download) error {
	if err := s.Store.Downloads().Delete(ctx, d.ID); err != nil {
		return err
	}
	_ = os.Remove(s.Path(d))
	_ = os.Remove(s.Path(d) + ".part")
	d.State = "deleted"
	s.publish(d)
	return nil
}

func (s *Service) publish(d *domain.Download) {
	if s.Bus == nil {
		return
	}
	s.Bus.Publish(events.Event{Type: "download", UserID: d.UserID,
		Data: map[string]any{"id": d.ID, "state": d.State, "progress": d.Progress}})
}

// Register adds the conversion job and the clean-up task.
func (s *Service) Register(run *jobs.Runner, sch *jobs.Scheduler) {
	run.Register(KindConvert, jobs.KindConfig{
		Concurrency: 1,
		Timeout:     6 * time.Hour,
		Handler: func(ctx context.Context, j *domain.Job, p *jobs.Progress) error {
			var pl struct {
				DownloadID string `json:"downloadId"`
			}
			if err := json.Unmarshal([]byte(j.Payload), &pl); err != nil {
				return jobs.Permanent(err)
			}
			return s.convert(ctx, pl.DownloadID, p.Set, j.Attempts >= j.MaxAttempts)
		},
	})
	run.Register(KindCleanup, jobs.KindConfig{
		Handler: func(ctx context.Context, _ *domain.Job, _ *jobs.Progress) error {
			_, err := s.Cleanup(ctx)
			return err
		},
	})
	sch.Register(jobs.TaskDef{Key: TaskCleanup, Kind: KindCleanup, Interval: time.Hour, Enabled: true,
		Description: "Remove copies made for offline viewing once their time is up"})
}

// Cleanup removes expired copies' files; the records stay as "expired" so
// people see what happened.
func (s *Service) Cleanup(ctx context.Context) (int, error) {
	list, err := s.Store.Downloads().Expired(ctx, db.Now())
	if err != nil {
		return 0, err
	}
	for _, d := range list {
		_ = os.Remove(s.Path(d))
		d.State = domain.DownloadExpired
		if err := s.Store.Downloads().SetState(ctx, d); err != nil {
			return 0, err
		}
		s.publish(d)
	}
	s.sweep(ctx)
	return len(list), nil
}

// copyName matches the copies this service writes: <uuid>.mp4 and its
// .part while converting.
var copyName = regexp.MustCompile(`^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.mp4(\.part)?$`)

// sweep removes copies left in the downloads folder with no copy that
// needs them: deleted while converting, or still open (on Windows) when they
// were deleted or expired. It looks only in the service's own folder (never
// at library media) and only at file names it writes itself.
func (s *Service) sweep(ctx context.Context) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		m := copyName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < time.Hour {
			continue // being written, or too fresh to judge
		}
		d, err := s.Store.Downloads().Get(ctx, m[1])
		keep := err == nil && (d.State == domain.DownloadReady && m[2] == "" ||
			d.State == domain.DownloadConverting || d.State == domain.DownloadQueued)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			continue
		}
		if !keep {
			_ = os.Remove(filepath.Join(s.Dir, e.Name()))
		}
	}
}

// qualities: height, quality factor and peak bit rate.
var qualities = map[string]struct {
	height  int
	crf     string
	maxrate string
}{
	"1080p": {1080, "22", "8M"},
	"720p":  {720, "23", "4M"},
	"480p":  {480, "24", "1500k"},
}

// Args builds FFmpeg's arguments for a copy. audio is the ffprobe index of
// the audio track (-1 for none); subs lists text subtitle indexes to keep.
func Args(input, output, quality string, videoIndex, audio int, subs []int) []string {
	q := qualities[quality]
	a := []string{"-hide_banner", "-nostdin", "-nostats", "-loglevel", "error", "-y", "-i", probe.Input(input),
		"-map", "0:" + strconv.Itoa(videoIndex)}
	if audio >= 0 {
		a = append(a, "-map", "0:"+strconv.Itoa(audio))
	}
	for _, s := range subs {
		a = append(a, "-map", "0:"+strconv.Itoa(s))
	}
	a = append(a, "-map_metadata", "-1", "-map_chapters", "0",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", q.crf, "-maxrate", q.maxrate, "-bufsize", q.maxrate,
		"-vf", fmt.Sprintf("scale=-2:'min(%d,ih)':flags=lanczos,format=yuv420p", q.height),
		"-profile:v", "high", "-level:v", "4.1")
	if audio >= 0 {
		a = append(a, "-c:a", "aac", "-ac", "2", "-b:a", "160k")
	}
	if len(subs) > 0 {
		a = append(a, "-c:s", "mov_text")
	}
	return append(a, "-movflags", "+faststart", "-progress", "pipe:1", "-f", "mp4", output)
}

// convert makes one copy. last is true on the job's final try.
func (s *Service) convert(ctx context.Context, id string, progress func(float64), last bool) error {
	d, err := s.Store.Downloads().Get(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return nil // removed meanwhile
	}
	if err != nil {
		return err
	}
	if d.State != domain.DownloadQueued && d.State != domain.DownloadConverting {
		return nil
	}
	fail := func(cause error) error {
		now := db.Now()
		d.State, d.Error, d.FinishedAt = domain.DownloadFailed, cause.Error(), &now
		if err := s.Store.Downloads().SetState(ctx, d); err != nil {
			return err
		}
		s.publish(d)
		return jobs.Permanent(cause)
	}
	if s.FFmpeg == "" {
		return fail(ErrNoFFmpeg)
	}
	files, err := s.Store.Media().ListFilesByVersion(ctx, d.VersionID)
	if err != nil {
		return err
	}
	var file *domain.MediaFile
	for _, f := range files {
		if f.MissingSince == nil {
			file = f
			break
		}
	}
	if file == nil {
		return fail(errors.New("the file is missing"))
	}
	input, err := library.ResolveFile(ctx, s.Store, file)
	if err != nil {
		return fail(errors.New("the file cannot be read"))
	}
	streams, err := s.Store.Media().ListStreams(ctx, file.ID)
	if err != nil {
		return err
	}
	video, audio := -1, -1
	var subs []int
	for _, st := range streams {
		switch {
		case st.External:
		case st.Kind == "video" && video < 0:
			video = st.Index
		case st.Kind == "audio" && (audio < 0 || st.Default):
			if audio < 0 || st.Default {
				audio = st.Index
			}
		case st.Kind == "subtitle" && subtitle.IsText(st.Codec) && len(subs) < 8:
			subs = append(subs, st.Index)
		}
	}
	if video < 0 {
		return fail(errors.New("the file has no picture"))
	}
	duration := 0.0
	if file.DurationMs != nil {
		duration = float64(*file.DurationMs) / 1000
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	d.State, d.Progress = domain.DownloadConverting, 0
	if err := s.Store.Downloads().SetState(ctx, d); err != nil {
		return err
	}
	s.publish(d)

	part := s.Path(d) + ".part"
	// Deleting the copy meanwhile stops FFmpeg (checked with each progress
	// save) and leaves no file behind.
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	deleted := false
	gone := func() bool {
		_, err := s.Store.Downloads().Get(ctx, d.ID)
		return errors.Is(err, db.ErrNotFound)
	}
	cmd := exec.CommandContext(cctx, s.FFmpeg, Args(input, part, d.Quality, video, audio, subs)...)
	cmd.WaitDelay = 10 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("FFmpeg did not start: %w", err))
	}
	lastSave := time.Now()
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok || k != "out_time_us" || duration <= 0 {
			continue
		}
		us, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			continue
		}
		f := min(0.99, float64(us)/1e6/duration)
		progress(f)
		if time.Since(lastSave) > 2*time.Second {
			lastSave = time.Now()
			if gone() {
				deleted = true
				stop()
				break
			}
			d.Progress = f
			_ = s.Store.Downloads().SetProgress(ctx, d.ID, f)
			s.publish(d)
		}
	}
	if deleted {
		_ = cmd.Wait()
		_ = os.Remove(part)
		return nil
	}
	if err := cmd.Wait(); err != nil {
		_ = os.Remove(part)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		cause := fmt.Errorf("converting failed: %s", msg)
		if !last {
			return cause
		}
		return fail(cause)
	}
	if gone() {
		_ = os.Remove(part)
		return nil
	}
	if err := os.Rename(part, s.Path(d)); err != nil {
		return err
	}
	st, err := s.LoadSettings(ctx)
	if err != nil {
		return err
	}
	info, _ := os.Stat(s.Path(d))
	now := db.Now()
	exp := now.AddDate(0, 0, st.KeepDays)
	d.State, d.Progress, d.FinishedAt, d.ExpiresAt, d.Error = domain.DownloadReady, 1, &now, &exp, ""
	if info != nil {
		size := info.Size()
		d.Size = &size
	}
	if err := s.Store.Downloads().SetState(ctx, d); err != nil {
		return err
	}
	s.publish(d)
	if s.Log != nil {
		s.Log.Info("copy for offline viewing ready", "download", d.ID, "quality", d.Quality)
	}
	return nil
}
