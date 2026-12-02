// Package jobs runs background work from the database-backed queue: workers
// per job kind with their own concurrency limit, retries with backoff,
// cancellation, progress reporting and crash recovery.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
)

// Handler does the work of one job. It must return promptly when ctx ends.
type Handler func(ctx context.Context, job *domain.Job, p *Progress) error

// KindConfig registers a job kind.
type KindConfig struct {
	Handler     Handler
	Concurrency int           // jobs of this kind running at once (default 1)
	Timeout     time.Duration // per attempt (default 1 hour)
}

// Options adjust a new job.
type Options struct {
	Priority    int
	RunAt       time.Time // zero: now
	MaxAttempts int       // zero: 3
	DedupeKey   string    // non-empty: at most one queued or running job per key
}

type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// Permanent marks an error as not worth retrying.
func Permanent(err error) error { return permanentError{err} }

// Runner executes queued jobs.
type Runner struct {
	store  db.Store
	bus    *events.Bus
	log    *slog.Logger
	worker string
	now    func() time.Time
	poll   time.Duration
	// backoff returns the wait before the next attempt (replaceable in tests).
	backoff func(attempt int) time.Duration

	mu      sync.Mutex
	kinds   map[string]*KindConfig
	running map[string]int                // kind -> running count
	cancels map[string]context.CancelFunc // job id -> cancel
	userCxl map[string]bool               // job ids cancelled by a user
	wake    chan struct{}
	wg      sync.WaitGroup
	stop    context.CancelFunc
	done    chan struct{}
}

// NewRunner returns a runner. Register kinds before Start.
func NewRunner(store db.Store, bus *events.Bus, log *slog.Logger) *Runner {
	host, _ := os.Hostname()
	return &Runner{
		store: store, bus: bus, log: log,
		worker:  fmt.Sprintf("%s/%d", host, os.Getpid()),
		now:     db.Now,
		poll:    time.Second,
		backoff: Backoff,
		kinds:   map[string]*KindConfig{},
		running: map[string]int{},
		cancels: map[string]context.CancelFunc{},
		userCxl: map[string]bool{},
		wake:    make(chan struct{}, 1),
	}
}

// Register adds a job kind.
func (r *Runner) Register(kind string, cfg KindConfig) {
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = time.Hour
	}
	r.mu.Lock()
	r.kinds[kind] = &cfg
	r.mu.Unlock()
}

// Kinds lists registered job kinds.
func (r *Runner) Kinds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.kinds))
	for k := range r.kinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Enqueue adds a job. If DedupeKey matches an active job, that job is
// returned with created=false.
func (r *Runner) Enqueue(ctx context.Context, kind string, payload any, opt Options) (job *domain.Job, created bool, err error) {
	r.mu.Lock()
	_, known := r.kinds[kind]
	r.mu.Unlock()
	if !known {
		return nil, false, fmt.Errorf("jobs: unknown kind %q", kind)
	}
	raw := []byte("{}")
	if payload != nil {
		if raw, err = json.Marshal(payload); err != nil {
			return nil, false, err
		}
	}
	now := r.now()
	j := &domain.Job{
		ID: db.NewID(), Kind: kind, Payload: string(raw), State: domain.JobQueued,
		Priority: opt.Priority, RunAt: opt.RunAt, MaxAttempts: opt.MaxAttempts,
		DedupeKey: opt.DedupeKey, CreatedAt: now,
	}
	if j.RunAt.IsZero() {
		j.RunAt = now
	}
	if j.MaxAttempts <= 0 {
		j.MaxAttempts = 3
	}
	err = r.store.Jobs().Insert(ctx, j)
	if errors.Is(err, db.ErrConflict) && j.DedupeKey != "" {
		existing, gerr := r.store.Jobs().GetActiveByDedupe(ctx, j.DedupeKey)
		if gerr == nil {
			return existing, false, nil
		}
		if !errors.Is(gerr, db.ErrNotFound) {
			return nil, false, gerr
		}
		// The other job finished in between; try once more.
		err = r.store.Jobs().Insert(ctx, j)
	}
	if err != nil {
		return nil, false, err
	}
	r.publish(j)
	r.Wake()
	return j, true, nil
}

// Wake makes the dispatcher look for work now.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Cancel stops a queued or running job.
func (r *Runner) Cancel(ctx context.Context, id string) error {
	r.mu.Lock()
	cancel, running := r.cancels[id]
	if running {
		r.userCxl[id] = true
	}
	r.mu.Unlock()
	if running {
		cancel() // the worker records the cancellation
		return nil
	}
	if err := r.store.Jobs().Cancel(ctx, id, r.now()); err != nil {
		return err
	}
	if j, err := r.store.Jobs().Get(ctx, id); err == nil {
		r.publish(j)
	}
	return nil
}

// Start recovers jobs from a previous run and starts dispatching.
func (r *Runner) Start(ctx context.Context) error {
	n, err := r.store.Jobs().RequeueRunning(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		r.log.Info("requeued jobs interrupted by the previous shutdown", "count", n)
	}
	ctx, r.stop = context.WithCancel(ctx)
	r.done = make(chan struct{})
	go r.loop(ctx)
	return nil
}

// Stop cancels running jobs and waits for them, up to timeout.
func (r *Runner) Stop(timeout time.Duration) {
	if r.stop == nil {
		return
	}
	r.stop()
	<-r.done
	finished := make(chan struct{})
	go func() { r.wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(timeout):
		r.log.Warn("some jobs did not stop in time; they will be retried on next start")
	}
}

func (r *Runner) loop(ctx context.Context) {
	defer close(r.done)
	t := time.NewTicker(r.poll)
	defer t.Stop()
	for {
		r.dispatch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-t.C:
		}
	}
}

func (r *Runner) dispatch(ctx context.Context) {
	for _, kind := range r.Kinds() {
		for ctx.Err() == nil {
			r.mu.Lock()
			cfg := r.kinds[kind]
			free := r.running[kind] < cfg.Concurrency
			if free {
				r.running[kind]++ // reserve the slot before claiming
			}
			r.mu.Unlock()
			if !free {
				break
			}
			j, err := r.store.Jobs().Claim(ctx, kind, r.worker, r.now())
			if err != nil {
				r.release(kind)
				if !errors.Is(err, db.ErrNotFound) && ctx.Err() == nil {
					r.log.Error("claim job", "kind", kind, "err", err)
				}
				break
			}
			r.wg.Add(1)
			go r.execute(ctx, cfg, j)
		}
	}
}

func (r *Runner) release(kind string) {
	r.mu.Lock()
	r.running[kind]--
	r.mu.Unlock()
}

func (r *Runner) execute(root context.Context, cfg *KindConfig, j *domain.Job) {
	defer r.wg.Done()
	defer r.release(j.Kind)
	defer r.Wake() // a slot is free

	ctx, cancel := context.WithTimeout(root, cfg.Timeout)
	defer cancel()
	r.mu.Lock()
	r.cancels[j.ID] = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.cancels, j.ID)
		delete(r.userCxl, j.ID)
		r.mu.Unlock()
	}()

	r.publish(j)
	log := r.log.With("job", j.ID, "kind", j.Kind, "attempt", j.Attempts)
	log.Debug("job started")
	p := &Progress{runner: r, job: j}
	err := safeRun(ctx, cfg.Handler, j, p)

	// Bookkeeping uses a fresh context so it still works during shutdown.
	bctx, bcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer bcancel()
	now := r.now()
	// The job stops counting as running before its final state is written:
	// a Cancel from here on goes to the store and finds the job finished.
	r.mu.Lock()
	userCancelled := r.userCxl[j.ID]
	delete(r.cancels, j.ID)
	delete(r.userCxl, j.ID)
	r.mu.Unlock()

	var dbErr error
	switch {
	case err == nil:
		dbErr = r.store.Jobs().Complete(bctx, j.ID, now)
		log.Info("job succeeded", "ms", now.Sub(*j.StartedAt).Milliseconds())
	case userCancelled:
		dbErr = r.store.Jobs().Cancel(bctx, j.ID, now)
		log.Info("job cancelled")
	case root.Err() != nil:
		// Shutting down: put it back without waiting.
		dbErr = r.store.Jobs().Retry(bctx, j.ID, now, "interrupted by shutdown")
	default:
		var perm permanentError
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("timed out after %s: %w", cfg.Timeout, err)
		}
		if errors.As(err, &perm) || j.Attempts >= j.MaxAttempts {
			dbErr = r.store.Jobs().Fail(bctx, j.ID, now, err.Error())
			log.Error("job failed", "err", err)
		} else {
			wait := r.backoff(j.Attempts)
			dbErr = r.store.Jobs().Retry(bctx, j.ID, now.Add(wait), err.Error())
			log.Warn("job failed, will retry", "err", err, "in", wait)
		}
	}
	if dbErr != nil {
		log.Error("could not record job result", "err", dbErr)
	}
	if fresh, gerr := r.store.Jobs().Get(bctx, j.ID); gerr == nil {
		r.publish(fresh)
	}
}

func safeRun(ctx context.Context, h Handler, j *domain.Job, p *Progress) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = Permanent(fmt.Errorf("panic: %v\n%s", v, debug.Stack()))
		}
	}()
	return h(ctx, j, p)
}

// Backoff returns the wait before retry number attempt+1: 10s, 20s, 40s ... up to 1h.
func Backoff(attempt int) time.Duration {
	d := 10 * time.Second
	for i := 1; i < attempt && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

func (r *Runner) publish(j *domain.Job) {
	if r.bus != nil {
		r.bus.Publish(events.Event{Type: "job.updated", Data: View(j), AdminOnly: true})
	}
}

// Progress reports how far a job has got. Database writes are throttled.
type Progress struct {
	runner    *Runner
	job       *domain.Job
	mu        sync.Mutex
	lastStore time.Time
	lastEvent time.Time
}

// Set records progress between 0 and 1.
func (p *Progress) Set(f float64) {
	f = max(0, min(1, f))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.job.Progress = f
	now := time.Now()
	if now.Sub(p.lastEvent) >= 250*time.Millisecond {
		p.lastEvent = now
		p.runner.publish(p.job)
	}
	if now.Sub(p.lastStore) >= 2*time.Second {
		p.lastStore = now
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.runner.store.Jobs().SetProgress(ctx, p.job.ID, f); err != nil {
			p.runner.log.Warn("store job progress", "err", err)
		}
	}
}

// JobView is the API and event representation of a job.
type JobView struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	State       string     `json:"state"`
	Progress    float64    `json:"progress"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"maxAttempts"`
	LastError   string     `json:"lastError,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	RunAt       time.Time  `json:"runAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// View converts a job for the API.
func View(j *domain.Job) JobView {
	return JobView{
		ID: j.ID, Kind: j.Kind, State: string(j.State), Progress: j.Progress, Attempts: j.Attempts,
		MaxAttempts: j.MaxAttempts, LastError: j.LastError, CreatedAt: j.CreatedAt, RunAt: j.RunAt,
		StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
	}
}
