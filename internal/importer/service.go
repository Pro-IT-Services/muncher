package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"muncher/internal/activity"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
	"muncher/internal/notify"
)

// Job kinds.
const (
	KindPreview = "import.preview"
	KindApply   = "import.apply"
)

// jobTimeout limits one preview or apply.
const jobTimeout = 6 * time.Hour

// jobless is how long a run may wait without a job before it is taken as
// lost (the server stopped between storing the run and queuing its job).
const jobless = 2 * time.Minute

// Errors the API turns into answers.
var (
	// ErrBusy: the run is being previewed or applied.
	ErrBusy = errors.New("this import is running; wait for it to finish")
	// ErrAnotherRunning: one import runs at a time.
	ErrAnotherRunning = errors.New("another import is running; wait for it to finish")
	// ErrNotPreviewed: apply needs a preview that read the source's people.
	ErrNotPreviewed = errors.New("preview this import first")
	// errNoKey: the key went with a restart of the server.
	errNoKey = errors.New("the server restarted while this import waited, and the API key is only kept until then: enter it and start again")
	// errOtherServer: the address now answers as another server.
	errOtherServer = errors.New("the address now answers as a different server than the one previewed: preview again")
)

// InputError is a request that cannot be run as it is.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, a ...any) error { return &InputError{Msg: fmt.Sprintf(format, a...)} }

// Settings are what a run reads with, stored with it. The API key is never
// part of them.
type Settings struct {
	Address  string    `json:"address,omitempty"`
	Path     string    `json:"path,omitempty"`
	Rewrites []Rewrite `json:"rewrites,omitempty"`
	// Users maps source people to the accounts they are imported into
	// (set when applying); people left out are skipped.
	Users map[string]string `json:"users,omitempty"`
}

// Request starts a run.
type Request struct {
	Source   string    `json:"source"`
	Address  string    `json:"address"`
	APIKey   string    `json:"apiKey"`
	Path     string    `json:"path"`
	Rewrites []Rewrite `json:"rewrites"`
}

// Service runs imports as background jobs.
type Service struct {
	Store    db.Store
	Runner   *jobs.Runner
	Activity *activity.Log
	Log      *slog.Logger
	// Forget drops a person's cached recommendations after their watch
	// state changed (nil: nothing to drop).
	Forget func(userID string)
	// Client returns the HTTP client for a source (nil: the standard one,
	// which may reach the local network but not link-local addresses).
	Client func() *http.Client

	// starting makes starting a run and checking that no other runs one step.
	starting sync.Mutex

	mu      sync.Mutex
	keys    map[string]string // run id → API key, until its job starts
	jobRuns map[string]string // job id → run id, for keys still held
	now     func() time.Time
}

type payload struct {
	RunID  string `json:"runId"`
	UserID string `json:"userId"`
}

// Register adds the import jobs to the runner.
func (s *Service) Register(r *jobs.Runner) {
	r.Register(KindPreview, jobs.KindConfig{Handler: s.handler(false), Timeout: jobTimeout})
	r.Register(KindApply, jobs.KindConfig{Handler: s.handler(true), Timeout: jobTimeout})
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// apiKey is the shape of Jellyfin's and Emby's API keys (32 hex digits);
// anything a header could not carry safely is refused.
var apiKey = regexp.MustCompile(`^[A-Za-z0-9._-]{8,128}$`)

func checkText(s string, max int) bool {
	return s != "" && len(s) <= max && !strings.ContainsFunc(s, unicode.IsControl)
}

// validate checks a request and returns the settings it runs with.
func validate(req Request) (Settings, error) {
	var st Settings
	switch req.Source {
	case domain.ImportJellyfin, domain.ImportEmby:
		addr, err := notify.CheckURL(req.Address, true)
		if err != nil {
			return st, inputErr("address: %v", err)
		}
		if !apiKey.MatchString(req.APIKey) {
			return st, inputErr("enter the server's API key (Dashboard → API keys)")
		}
		st.Address = addr
	case domain.ImportPlex:
		fh, err := checkPlexFile(req.Path)
		if err != nil {
			return st, &InputError{Msg: err.Error()}
		}
		fh.Close()
		st.Path = req.Path
	default:
		return st, inputErr("the source must be jellyfin, emby or plex")
	}
	if len(req.Rewrites) > MaxRewrites {
		return st, inputErr("at most %d path rewrites", MaxRewrites)
	}
	for _, r := range req.Rewrites {
		if !checkText(r.From, 1024) || !checkText(r.To, 1024) {
			return st, inputErr("each path rewrite needs a start on the source and one here, of up to 1024 characters")
		}
		st.Rewrites = append(st.Rewrites, Rewrite{From: r.From, To: r.To})
	}
	return st, nil
}

func label(kind string, st Settings) string {
	if kind == domain.ImportPlex {
		parts := strings.Split(normPath(st.Path), "/")
		return clean(parts[len(parts)-1])
	}
	if _, rest, ok := strings.Cut(st.Address, "://"); ok {
		host, _, _ := strings.Cut(rest, "/")
		return clean(host)
	}
	return ""
}

// Preview starts a run: a job reads the source, matches its titles and
// reports what it found, writing nothing else.
func (s *Service) Preview(ctx context.Context, by string, req Request) (*domain.ImportRun, error) {
	st, err := validate(req)
	if err != nil {
		return nil, err
	}
	s.starting.Lock()
	defer s.starting.Unlock()
	if err := s.idle(ctx); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(st)
	now := s.clock()
	run := &domain.ImportRun{ID: db.NewID(), SourceKind: req.Source, Label: label(req.Source, st), Settings: string(raw),
		State: domain.ImportPreviewing, CreatedBy: by, CreatedAt: now, UpdatedAt: now}
	if err := s.Store.Imports().InsertRun(ctx, run); err != nil {
		return nil, err
	}
	return s.start(ctx, run, KindPreview, by, req.APIKey)
}

// idle fails while any run is being previewed or applied: one import runs
// at a time (each holds a whole catalogue and source in memory, and two
// writing into one account would race).
func (s *Service) idle(ctx context.Context) error {
	busy, err := s.Store.Imports().BusyRuns(ctx)
	if err != nil {
		return err
	}
	for _, run := range busy {
		run, err := s.settle(ctx, run)
		if err != nil {
			return err
		}
		if run.State == domain.ImportPreviewing || run.State == domain.ImportApplying {
			return ErrAnotherRunning
		}
	}
	return nil
}

// Apply runs an import that was previewed: a job reads the source again
// with the same settings and writes each person's records into the account
// chosen for them (users: source person id → account id).
func (s *Service) Apply(ctx context.Context, by, runID, key string, users map[string]string) (*domain.ImportRun, error) {
	s.starting.Lock()
	defer s.starting.Unlock()
	run, err := s.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.State == domain.ImportPreviewing || run.State == domain.ImportApplying {
		return nil, ErrBusy
	}
	if err := s.idle(ctx); err != nil {
		return nil, err
	}
	var rep Report
	if run.Report == "" || json.Unmarshal([]byte(run.Report), &rep) != nil || run.SourceKey == "" {
		return nil, ErrNotPreviewed
	}
	if run.SourceKind != domain.ImportPlex && !apiKey.MatchString(key) {
		return nil, inputErr("enter the server's API key again: it is not kept")
	}
	known := map[string]bool{}
	for _, u := range rep.Users {
		known[u.SourceID] = true
	}
	mapping := map[string]string{}
	for src, uid := range users {
		if uid == "" {
			continue
		}
		if !known[src] {
			return nil, inputErr("the source has no person %q", clean(src))
		}
		if _, err := s.Store.Users().Get(ctx, uid); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return nil, inputErr("there is no account %q", clean(uid))
			}
			return nil, err
		}
		mapping[src] = uid
	}
	if len(mapping) == 0 {
		return nil, inputErr("choose an account for at least one person")
	}
	var st Settings
	if err := json.Unmarshal([]byte(run.Settings), &st); err != nil {
		return nil, err
	}
	st.Users = mapping
	raw, _ := json.Marshal(st)
	// The preview's job id goes: settle would take its end for this run's.
	run.Settings, run.State, run.Error, run.JobID, run.UpdatedAt = string(raw), domain.ImportApplying, "", "", s.clock()
	if err := s.Store.Imports().UpdateRun(ctx, run); err != nil {
		return nil, err
	}
	return s.start(ctx, run, KindApply, by, key)
}

// start queues a run's job; the run is stored in its waiting state first.
// The key is held in memory for the job, which takes it as it starts.
func (s *Service) start(ctx context.Context, run *domain.ImportRun, kind, by, key string) (*domain.ImportRun, error) {
	if run.SourceKind != domain.ImportPlex {
		s.mu.Lock()
		if s.keys == nil {
			s.keys = map[string]string{}
		}
		s.keys[run.ID] = key
		s.mu.Unlock()
	}
	job, _, err := s.Runner.Enqueue(ctx, kind, payload{RunID: run.ID, UserID: by},
		jobs.Options{MaxAttempts: 1, DedupeKey: "import:" + run.ID})
	if err != nil {
		s.takeKey(run.ID)
		s.finish(run, nil, err, kind == KindApply)
		return nil, err
	}
	if run.SourceKind != domain.ImportPlex {
		s.mu.Lock()
		if _, held := s.keys[run.ID]; held {
			if s.jobRuns == nil {
				s.jobRuns = map[string]string{}
			}
			s.jobRuns[job.ID] = run.ID
		}
		s.mu.Unlock()
	}
	// Only the job id, and only while the run waits: a quick job may
	// already have stored how it ended. The job is queued now, so this is
	// done even if the request goes away meanwhile.
	keep := context.WithoutCancel(ctx)
	if err := s.Store.Imports().SetJob(keep, run.ID, job.ID); err != nil {
		s.abandon(keep, run, job.ID, kind == KindApply, err)
		return nil, err
	}
	run.JobID = job.ID
	return run, nil
}

// abandon stops a run whose job id could not be stored. Without it the run
// would look jobless and, after a while, let another import start while
// its job still runs. A queued job is cancelled and the run failed here; a
// running one is cancelled and fails the run itself as it stops; one that
// ended has stored how already.
func (s *Service) abandon(ctx context.Context, run *domain.ImportRun, jobID string, apply bool, cause error) {
	job, err := s.Store.Jobs().Get(ctx, jobID)
	queued := err == nil && job.State == domain.JobQueued
	if err := s.Runner.Cancel(ctx, jobID); err != nil {
		return // ended already
	}
	if !queued {
		return // running: its handler ends the run
	}
	s.takeKey(run.ID)
	cur, err := s.Store.Imports().GetRun(ctx, run.ID)
	if err != nil || (cur.State != domain.ImportPreviewing && cur.State != domain.ImportApplying) {
		return
	}
	s.finish(cur, nil, fmt.Errorf("the import's task could not be recorded: %w", cause), apply)
}

func (s *Service) takeKey(runID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.keys[runID]
	delete(s.keys, runID)
	for job, run := range s.jobRuns {
		if run == runID {
			delete(s.jobRuns, job)
		}
	}
	return k
}

// JobCancelled drops the key held for an import job cancelled before it
// started.
func (s *Service) JobCancelled(jobID string) {
	s.mu.Lock()
	runID, ok := s.jobRuns[jobID]
	s.mu.Unlock()
	if ok {
		s.takeKey(runID)
	}
}

// Delete removes a run that is not running. The playlists it made stay,
// and so does what remembers them for later runs.
func (s *Service) Delete(ctx context.Context, id string) error {
	run, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if run.State == domain.ImportPreviewing || run.State == domain.ImportApplying {
		return ErrBusy
	}
	return s.Store.Imports().DeleteRun(ctx, id)
}

func (s *Service) source(kind string, st Settings, key string) (interface {
	Fetch(context.Context, func(float64)) (*Snapshot, error)
}, error) {
	switch kind {
	case domain.ImportPlex:
		return &plex{path: st.Path}, nil
	case domain.ImportJellyfin, domain.ImportEmby:
		if key == "" {
			return nil, errNoKey
		}
		client := notify.HTTPClientFor(true, nil, RequestTimeout)
		if s.Client != nil {
			client = s.Client()
		}
		return &mediaBrowser{kind: kind, base: st.Address, key: key, client: client}, nil
	}
	return nil, fmt.Errorf("unknown source %q", kind)
}

func (s *Service) handler(apply bool) jobs.Handler {
	return func(ctx context.Context, job *domain.Job, p *jobs.Progress) error {
		var pl payload
		if err := json.Unmarshal([]byte(job.Payload), &pl); err != nil {
			return jobs.Permanent(err)
		}
		key := s.takeKey(pl.RunID)
		run, err := s.Store.Imports().GetRun(ctx, pl.RunID)
		if err != nil {
			return jobs.Permanent(err)
		}
		want := domain.ImportPreviewing
		if apply {
			want = domain.ImportApplying
		}
		if run.State != want {
			// A task brought back after a restart, for a run that ended
			// since (it was marked failed as the server stopped).
			return jobs.Permanent(errors.New("this import no longer waits for this task; start it again"))
		}
		rep, err := s.run(ctx, run, key, apply, p.Set)
		// The activity entry first: once the run shows as ended, its entry is there.
		s.note(run, rep, err, apply, pl.UserID)
		s.finish(run, rep, err, apply)
		if err != nil {
			// Shown to admins with the task: cleaned like the run's error.
			return jobs.Permanent(errors.New(clean(errorText(err))))
		}
		return nil
	}
}

// run reads the source, matches, and (when applying) writes.
func (s *Service) run(ctx context.Context, run *domain.ImportRun, key string, apply bool, progress func(float64)) (*Report, error) {
	var st Settings
	if err := json.Unmarshal([]byte(run.Settings), &st); err != nil {
		return nil, err
	}
	src, err := s.source(run.SourceKind, st, key)
	if err != nil {
		return nil, err
	}
	share := 0.6
	if !apply {
		share = 0.9
	}
	snap, err := src.Fetch(ctx, func(f float64) { progress(f * share) })
	if err != nil {
		return nil, err
	}
	snap.tidy(s.clock())
	if apply && snap.SourceKey != run.SourceKey {
		return nil, errOtherServer
	}
	run.SourceKey = snap.SourceKey
	if snap.Label != "" {
		run.Label = snap.Label
	}
	cat, err := s.Store.Imports().Catalog(ctx)
	if err != nil {
		return nil, err
	}
	m := NewMatcher(cat, st.Rewrites)
	users, err := s.Store.Users().List(ctx)
	if err != nil {
		return nil, err
	}
	accounts := make([]account, len(users))
	for i, u := range users {
		accounts[i] = account{ID: u.ID, Username: u.Username}
	}
	rep := preview(run.SourceKind, snap, m, accounts)
	if !apply {
		progress(1)
		return rep, nil
	}
	exists := map[string]bool{}
	for _, u := range users {
		exists[u.ID] = true
	}
	for i, u := range rep.Users {
		uid := st.Users[u.SourceID]
		if uid == "" || !exists[uid] {
			continue
		}
		c, err := s.applyUser(ctx, snap, m, u.SourceID, uid)
		if err != nil {
			return nil, err
		}
		u.UserID, u.Applied = uid, c
		if s.Forget != nil {
			s.Forget(uid)
		}
		progress(share + (1-share)*float64(i+1)/float64(len(rep.Users)))
	}
	return rep, nil
}

// finish stores how a run ended.
func (s *Service) finish(run *domain.ImportRun, rep *Report, err error, apply bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := s.clock()
	run.UpdatedAt, run.FinishedAt = now, &now
	switch {
	case err != nil:
		run.State, run.Error = domain.ImportFailed, clean(errorText(err))
	case apply:
		run.State, run.Error = domain.ImportApplied, ""
	default:
		run.State, run.Error = domain.ImportPreviewed, ""
	}
	if rep != nil {
		raw, _ := json.Marshal(rep)
		run.Report = string(raw)
	}
	if uerr := s.Store.Imports().UpdateRun(ctx, run); uerr != nil {
		s.log().Error("storing an import's result", "run", run.ID, "err", uerr)
	}
}

func errorText(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "took too long"
	}
	return err.Error()
}

// note writes the activity log entry of a finished preview or apply.
func (s *Service) note(run *domain.ImportRun, rep *Report, err error, apply bool, by string) {
	kind := KindPreview
	verb := "Import preview"
	if apply {
		kind, verb = KindApply, "Import"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	data := map[string]any{"run": run.ID, "source": run.SourceKind, "label": run.Label}
	if err != nil {
		// The source's text is cleaned before it is logged or shown.
		reason := clean(errorText(err))
		s.log().Warn("import failed", "run", run.ID, "kind", kind, "err", reason)
		if s.Activity != nil {
			s.Activity.Add(ctx, by, "warn", kind, fmt.Sprintf("%s from %s failed: %s", verb, run.Label, reason), data)
		}
		return
	}
	matched, total := 0, 0
	for _, t := range rep.Types {
		matched += t.Matched
		total += t.Total
	}
	data["titles"], data["matched"], data["people"] = total, matched, len(rep.Users)
	msg := fmt.Sprintf("%s from %s: %d of %d titles matched, %d people", verb, run.Label, matched, total, len(rep.Users))
	if apply {
		var sum AppliedCount
		people := 0
		for _, u := range rep.Users {
			if u.Applied != nil {
				sum.add(*u.Applied)
				people++
			}
		}
		data["applied"], data["imported"] = sum, people
		msg = fmt.Sprintf("%s from %s into %d accounts: %d played, %d positions, %d favourites, %d ratings, %d playlists",
			verb, run.Label, people, sum.Played, sum.Positions, sum.Favorites, sum.Ratings, sum.PlaylistsCreated+sum.PlaylistsUpdated)
	}
	if s.Activity != nil {
		s.Activity.Add(ctx, by, "info", kind, msg, data)
	}
}

// Get returns a run. A run whose job ended without it (the job was
// cancelled before it started, say) is marked failed first.
func (s *Service) Get(ctx context.Context, id string) (*domain.ImportRun, error) {
	run, err := s.Store.Imports().GetRun(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.settle(ctx, run)
}

// List returns the latest runs, newest first, settled like Get.
func (s *Service) List(ctx context.Context, limit int) ([]*domain.ImportRun, error) {
	runs, err := s.Store.Imports().ListRuns(ctx, limit)
	if err != nil {
		return nil, err
	}
	for i, run := range runs {
		if runs[i], err = s.settle(ctx, run); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

// settle marks a busy run failed when its job has ended: the job finishes
// only after the run's result is stored, so a busy run with an ended job
// will never finish.
func (s *Service) settle(ctx context.Context, run *domain.ImportRun) (*domain.ImportRun, error) {
	if run.State != domain.ImportPreviewing && run.State != domain.ImportApplying {
		return run, nil
	}
	if run.JobID == "" {
		// Between storing the run and queuing its job, unless the server
		// stopped in between: then it never gets one.
		if s.clock().Sub(run.UpdatedAt) < jobless {
			return run, nil
		}
	} else {
		job, err := s.Store.Jobs().Get(ctx, run.JobID)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, err
		}
		if job != nil && !job.State.Finished() {
			return run, nil
		}
	}
	// Read again: the job may have stored the result in between.
	again, err := s.Store.Imports().GetRun(ctx, run.ID)
	if err != nil || (again.State != domain.ImportPreviewing && again.State != domain.ImportApplying) {
		return again, err
	}
	s.takeKey(run.ID)
	now := s.clock()
	again.State, again.Error, again.UpdatedAt, again.FinishedAt = domain.ImportFailed, "the job ended before the import finished", now, &now
	if err := s.Store.Imports().UpdateRun(ctx, again); err != nil {
		return nil, err
	}
	return again, nil
}
