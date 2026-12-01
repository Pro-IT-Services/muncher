package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/events"
)

func newStore(t *testing.T) db.Store {
	t.Helper()
	s, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func newRunner(t *testing.T, s db.Store) (*Runner, *events.Bus) {
	bus := events.New()
	r := NewRunner(s, bus, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.poll = 10 * time.Millisecond
	r.backoff = func(int) time.Duration { return 0 }
	return r, bus
}

// waitState polls until the job reaches state or the deadline passes.
func waitState(t *testing.T, s db.Store, id string, want domain.JobState) *domain.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := s.Jobs().Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == want {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s: state %s, want %s (last error %q)", id, j.State, want, j.LastError)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func start(t *testing.T, r *Runner) {
	t.Helper()
	if err := r.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop(5 * time.Second) })
}

func TestSuccessAndProgressEvents(t *testing.T) {
	s := newStore(t)
	r, bus := newRunner(t, s)
	sub := bus.Subscribe(100)
	defer sub.Close()
	var gotPayload string
	r.Register("ok", KindConfig{Handler: func(ctx context.Context, j *domain.Job, p *Progress) error {
		gotPayload = j.Payload
		p.Set(0.5)
		return nil
	}})
	start(t, r)
	j, created, err := r.Enqueue(context.Background(), "ok", map[string]int{"n": 1}, Options{})
	if err != nil || !created {
		t.Fatal(err)
	}
	done := waitState(t, s, j.ID, domain.JobSucceeded)
	if gotPayload != `{"n":1}` || done.Progress != 1 || done.Attempts != 1 {
		t.Fatalf("payload %q, job %+v", gotPayload, done)
	}
	states := map[string]bool{}
	timeout := time.After(time.Second)
	for !states["succeeded"] {
		select {
		case e := <-sub.C:
			if e.Type != "job.updated" || !e.AdminOnly {
				t.Fatalf("unexpected event %+v", e)
			}
			states[e.Data.(JobView).State] = true
		case <-timeout:
			t.Fatalf("events seen: %v", states)
		}
	}
	if !states["queued"] || !states["running"] {
		t.Fatalf("missing lifecycle events: %v", states)
	}
}

func TestRetryThenFail(t *testing.T) {
	s := newStore(t)
	r, _ := newRunner(t, s)
	var calls atomic.Int32
	r.Register("flaky", KindConfig{Handler: func(context.Context, *domain.Job, *Progress) error {
		calls.Add(1)
		return errors.New("still broken")
	}})
	start(t, r)
	j, _, err := r.Enqueue(context.Background(), "flaky", nil, Options{MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	got := waitState(t, s, j.ID, domain.JobFailed)
	if calls.Load() != 3 || got.Attempts != 3 || got.LastError != "still broken" {
		t.Fatalf("calls %d, job %+v", calls.Load(), got)
	}
}

func TestPermanentErrorAndPanicDoNotRetry(t *testing.T) {
	s := newStore(t)
	r, _ := newRunner(t, s)
	r.Register("perm", KindConfig{Handler: func(context.Context, *domain.Job, *Progress) error {
		return Permanent(errors.New("bad input"))
	}})
	r.Register("panics", KindConfig{Handler: func(context.Context, *domain.Job, *Progress) error {
		panic("oops")
	}})
	start(t, r)
	a, _, _ := r.Enqueue(context.Background(), "perm", nil, Options{MaxAttempts: 5})
	b, _, _ := r.Enqueue(context.Background(), "panics", nil, Options{MaxAttempts: 5})
	if got := waitState(t, s, a.ID, domain.JobFailed); got.Attempts != 1 {
		t.Fatalf("permanent error retried: %+v", got)
	}
	if got := waitState(t, s, b.ID, domain.JobFailed); got.Attempts != 1 {
		t.Fatalf("panic retried: %+v", got)
	}
}

func TestCancelRunningAndQueued(t *testing.T) {
	s := newStore(t)
	r, _ := newRunner(t, s)
	started := make(chan struct{}, 1)
	r.Register("slow", KindConfig{Handler: func(ctx context.Context, _ *domain.Job, _ *Progress) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}})
	start(t, r)
	ctx := context.Background()
	a, _, _ := r.Enqueue(ctx, "slow", nil, Options{})
	b, _, _ := r.Enqueue(ctx, "slow", nil, Options{}) // waits: concurrency 1
	<-started
	if err := r.Cancel(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, b.ID, domain.JobCancelled)
	if err := r.Cancel(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, a.ID, domain.JobCancelled)
	if err := r.Cancel(ctx, a.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("cancelling a finished job: %v", err)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	s := newStore(t)
	r, _ := newRunner(t, s)
	var running, peak atomic.Int32
	r.Register("work", KindConfig{Concurrency: 2, Handler: func(context.Context, *domain.Job, *Progress) error {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		running.Add(-1)
		return nil
	}})
	start(t, r)
	var ids []string
	for range 6 {
		j, _, _ := r.Enqueue(context.Background(), "work", nil, Options{})
		ids = append(ids, j.ID)
	}
	for _, id := range ids {
		waitState(t, s, id, domain.JobSucceeded)
	}
	if peak.Load() != 2 {
		t.Fatalf("peak concurrency %d, want 2", peak.Load())
	}
}

func TestEnqueueDedupeAndUnknownKind(t *testing.T) {
	s := newStore(t)
	r, _ := newRunner(t, s)
	r.Register("k", KindConfig{Handler: func(context.Context, *domain.Job, *Progress) error { return nil }})
	ctx := context.Background()
	a, created, err := r.Enqueue(ctx, "k", nil, Options{DedupeKey: "x"})
	if err != nil || !created {
		t.Fatal(err)
	}
	b, created, err := r.Enqueue(ctx, "k", nil, Options{DedupeKey: "x"})
	if err != nil || created || b.ID != a.ID {
		t.Fatalf("dedupe: created=%v err=%v", created, err)
	}
	if _, _, err := r.Enqueue(ctx, "nope", nil, Options{}); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestStartRequeuesInterruptedJobs(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	j := &domain.Job{ID: db.NewID(), Kind: "k", RunAt: db.Now(), MaxAttempts: 3, CreatedAt: db.Now()}
	if err := s.Jobs().Insert(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Jobs().Claim(ctx, "k", "crashed-process", db.Now()); err != nil {
		t.Fatal(err)
	}
	r, _ := newRunner(t, s)
	r.Register("k", KindConfig{Handler: func(context.Context, *domain.Job, *Progress) error { return nil }})
	start(t, r)
	waitState(t, s, j.ID, domain.JobSucceeded)
}

func TestScheduler(t *testing.T) {
	s := newStore(t)
	r, _ := newRunner(t, s)
	var runs atomic.Int32
	r.Register("tick", KindConfig{Handler: func(context.Context, *domain.Job, *Progress) error {
		runs.Add(1)
		return nil
	}})
	start(t, r)
	sch := NewScheduler(s, r, slog.New(slog.NewTextHandler(io.Discard, nil)))
	sch.tick = time.Hour // drive RunDue by hand
	sch.Register(TaskDef{Key: "t", Kind: "tick", Interval: time.Hour, Enabled: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sch.Start(ctx); err != nil {
		t.Fatal(err)
	}
	// Not due yet: first run is one interval after creation.
	sch.RunDue(ctx)
	task, _ := s.Tasks().Get(ctx, "t")
	if task.LastRunAt != nil {
		t.Fatal("task ran before it was due")
	}
	j, err := sch.RunNow(ctx, "t")
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, s, j.ID, domain.JobSucceeded)
	task, _ = s.Tasks().Get(ctx, "t")
	if task.LastRunAt == nil || !task.NextRunAt.After(*task.LastRunAt) {
		t.Fatalf("schedule not advanced: %+v", task)
	}
	if _, err := sch.Update(ctx, "t", time.Second, true); err == nil {
		t.Fatal("interval under a minute accepted")
	}
	if _, err := sch.Update(ctx, "t", 2*time.Hour, false); err != nil {
		t.Fatal(err)
	}
	if _, err := sch.RunNow(ctx, "missing"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("missing task: %v", err)
	}
	if runs.Load() != 1 {
		t.Fatalf("runs = %d", runs.Load())
	}
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second}
	for i, w := range want {
		if got := Backoff(i + 1); got != w {
			t.Errorf("Backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
	if Backoff(50) != time.Hour {
		t.Error("backoff not capped at one hour")
	}
}
