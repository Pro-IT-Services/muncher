package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// TaskDef is a recurring task: a job kind enqueued on an interval.
type TaskDef struct {
	Key         string
	Kind        string
	Payload     any
	Interval    time.Duration
	Enabled     bool
	Description string
}

// Scheduler enqueues recurring tasks when they are due. Schedules are stored
// in the database, so they survive restarts and can be changed by admins.
type Scheduler struct {
	store  db.Store
	runner *Runner
	log    *slog.Logger
	tick   time.Duration

	mu   sync.Mutex
	defs map[string]TaskDef
}

// NewScheduler returns a scheduler that enqueues through runner.
func NewScheduler(store db.Store, runner *Runner, log *slog.Logger) *Scheduler {
	return &Scheduler{store: store, runner: runner, log: log, tick: 30 * time.Second, defs: map[string]TaskDef{}}
}

// Register adds a task definition. Call before Start.
func (s *Scheduler) Register(d TaskDef) {
	s.mu.Lock()
	s.defs[d.Key] = d
	s.mu.Unlock()
}

// Def returns a registered definition.
func (s *Scheduler) Def(key string) (TaskDef, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.defs[key]
	return d, ok
}

// Defs returns all definitions sorted by key.
func (s *Scheduler) Defs() []TaskDef {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TaskDef, 0, len(s.defs))
	for _, d := range s.defs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Start stores missing schedules and runs the due-check loop until ctx ends.
func (s *Scheduler) Start(ctx context.Context) error {
	now := db.Now()
	for _, d := range s.Defs() {
		err := s.store.Tasks().Ensure(ctx, &domain.ScheduledTask{
			Key: d.Key, Interval: d.Interval, Enabled: d.Enabled, NextRunAt: now.Add(d.Interval),
		})
		if err != nil {
			return err
		}
	}
	go func() {
		t := time.NewTicker(s.tick)
		defer t.Stop()
		for {
			s.RunDue(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

// RunDue enqueues every enabled task whose time has come.
func (s *Scheduler) RunDue(ctx context.Context) {
	tasks, err := s.store.Tasks().List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("list scheduled tasks", "err", err)
		}
		return
	}
	now := db.Now()
	for _, t := range tasks {
		if !t.Enabled || now.Before(t.NextRunAt) {
			continue
		}
		if _, err := s.enqueue(ctx, t, now); err != nil {
			s.log.Error("enqueue scheduled task", "task", t.Key, "err", err)
		}
	}
}

// RunNow enqueues a task immediately, regardless of its schedule.
func (s *Scheduler) RunNow(ctx context.Context, key string) (*domain.Job, error) {
	t, err := s.store.Tasks().Get(ctx, key)
	if err != nil {
		return nil, err
	}
	return s.enqueue(ctx, t, db.Now())
}

func (s *Scheduler) enqueue(ctx context.Context, t *domain.ScheduledTask, now time.Time) (*domain.Job, error) {
	d, ok := s.Def(t.Key)
	if !ok {
		return nil, fmt.Errorf("%w: no definition for task %q", db.ErrNotFound, t.Key)
	}
	j, _, err := s.runner.Enqueue(ctx, d.Kind, d.Payload, Options{DedupeKey: "task:" + t.Key})
	if err != nil {
		return nil, err
	}
	if err := s.store.Tasks().MarkRun(ctx, t.Key, now, now.Add(t.Interval)); err != nil {
		return j, err
	}
	return j, nil
}

// Update changes a task's interval and enabled flag.
func (s *Scheduler) Update(ctx context.Context, key string, interval time.Duration, enabled bool) (*domain.ScheduledTask, error) {
	if _, ok := s.Def(key); !ok {
		return nil, db.ErrNotFound
	}
	if interval < time.Minute {
		return nil, errors.New("interval must be at least one minute")
	}
	t, err := s.store.Tasks().Get(ctx, key)
	if err != nil {
		return nil, err
	}
	base := db.Now()
	if t.LastRunAt != nil {
		base = *t.LastRunAt
	}
	t.Interval, t.Enabled, t.NextRunAt = interval, enabled, base.Add(interval)
	if err := s.store.Tasks().Update(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}
