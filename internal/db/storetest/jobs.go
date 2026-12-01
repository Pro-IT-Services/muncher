package storetest

import (
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func newJob(kind string, prio int, runAt time.Time) *domain.Job {
	return &domain.Job{
		ID: db.NewID(), Kind: kind, Priority: prio, RunAt: runAt, MaxAttempts: 3, CreatedAt: db.Now(),
	}
}

func testJobLifecycle(t *testing.T, s db.Store) {
	now := db.Now()
	j := newJob("scan", 0, now)
	j.Payload = `{"library":"x"}`
	must(t, s.Jobs().Insert(ctx(), j))

	_, err := s.Jobs().Claim(ctx(), "other-kind", "w1", now)
	wantErr(t, err, db.ErrNotFound)

	got, err := s.Jobs().Claim(ctx(), "scan", "w1", now)
	must(t, err)
	if got.ID != j.ID || got.State != domain.JobRunning || got.Attempts != 1 || got.LockedBy != "w1" ||
		got.StartedAt == nil {
		t.Fatalf("claim result wrong: %+v", got)
	}
	jsonEqual(t, got.Payload, `{"library":"x"}`)
	_, err = s.Jobs().Claim(ctx(), "scan", "w2", now)
	wantErr(t, err, db.ErrNotFound) // nothing else queued

	must(t, s.Jobs().SetProgress(ctx(), j.ID, 0.5))
	got, err = s.Jobs().Get(ctx(), j.ID)
	must(t, err)
	if got.Progress != 0.5 {
		t.Fatalf("progress = %v", got.Progress)
	}

	// Retry puts it back with a later run time; it is not due yet.
	must(t, s.Jobs().Retry(ctx(), j.ID, now.Add(time.Minute), "boom"))
	_, err = s.Jobs().Claim(ctx(), "scan", "w1", now)
	wantErr(t, err, db.ErrNotFound)
	got, err = s.Jobs().Claim(ctx(), "scan", "w1", now.Add(time.Minute))
	must(t, err)
	if got.Attempts != 2 || got.LastError != "boom" {
		t.Fatalf("after retry: %+v", got)
	}

	must(t, s.Jobs().Complete(ctx(), j.ID, now))
	wantErr(t, s.Jobs().Complete(ctx(), j.ID, now), db.ErrNotFound) // not running any more
	got, err = s.Jobs().Get(ctx(), j.ID)
	must(t, err)
	if got.State != domain.JobSucceeded || got.Progress != 1 || got.FinishedAt == nil || got.LockedBy != "" {
		t.Fatalf("after complete: %+v", got)
	}

	// Failing and cancelling.
	f := newJob("scan", 0, now)
	must(t, s.Jobs().Insert(ctx(), f))
	_, err = s.Jobs().Claim(ctx(), "scan", "w1", now)
	must(t, err)
	must(t, s.Jobs().Fail(ctx(), f.ID, now, "fatal"))
	got, _ = s.Jobs().Get(ctx(), f.ID)
	if got.State != domain.JobFailed || got.LastError != "fatal" {
		t.Fatalf("after fail: %+v", got)
	}
	c := newJob("scan", 0, now)
	must(t, s.Jobs().Insert(ctx(), c))
	must(t, s.Jobs().Cancel(ctx(), c.ID, now))
	wantErr(t, s.Jobs().Cancel(ctx(), c.ID, now), db.ErrNotFound)
	_, err = s.Jobs().Claim(ctx(), "scan", "w1", now)
	wantErr(t, err, db.ErrNotFound)

	list, err := s.Jobs().List(ctx(), 10)
	must(t, err)
	if len(list) != 3 {
		t.Fatalf("List = %d jobs, want 3", len(list))
	}
	n, err := s.Jobs().DeleteFinishedBefore(ctx(), now.Add(time.Second))
	must(t, err)
	if n != 3 {
		t.Fatalf("deleted %d finished jobs, want 3", n)
	}
}

func testJobClaimOrder(t *testing.T, s db.Store) {
	now := db.Now()
	low := newJob("k", 0, now.Add(-time.Minute))
	high := newJob("k", 10, now)
	early := newJob("k", 0, now.Add(-time.Hour))
	future := newJob("k", 100, now.Add(time.Hour))
	for _, j := range []*domain.Job{low, high, early, future} {
		must(t, s.Jobs().Insert(ctx(), j))
	}
	for _, want := range []*domain.Job{high, early, low} {
		got, err := s.Jobs().Claim(ctx(), "k", "w", now)
		must(t, err)
		if got.ID != want.ID {
			t.Fatalf("claimed %s (prio %d), want %s (prio %d)", got.ID, got.Priority, want.ID, want.Priority)
		}
	}
	_, err := s.Jobs().Claim(ctx(), "k", "w", now)
	wantErr(t, err, db.ErrNotFound) // the future job is not due
}

func testJobDedupe(t *testing.T, s db.Store) {
	now := db.Now()
	a := newJob("scan", 0, now)
	a.DedupeKey = "scan:lib1"
	must(t, s.Jobs().Insert(ctx(), a))
	b := newJob("scan", 0, now)
	b.DedupeKey = "scan:lib1"
	wantErr(t, s.Jobs().Insert(ctx(), b), db.ErrConflict)

	got, err := s.Jobs().GetActiveByDedupe(ctx(), "scan:lib1")
	must(t, err)
	if got.ID != a.ID {
		t.Fatal("dedupe lookup returned the wrong job")
	}
	// Once the first job finishes, the key is free again.
	_, err = s.Jobs().Claim(ctx(), "scan", "w", now)
	must(t, err)
	must(t, s.Jobs().Complete(ctx(), a.ID, now))
	must(t, s.Jobs().Insert(ctx(), b))
	// Jobs without a key never conflict.
	must(t, s.Jobs().Insert(ctx(), newJob("scan", 0, now)))
	must(t, s.Jobs().Insert(ctx(), newJob("scan", 0, now)))
}

func testJobRequeue(t *testing.T, s db.Store) {
	now := db.Now()
	j := newJob("k", 0, now)
	must(t, s.Jobs().Insert(ctx(), j))
	_, err := s.Jobs().Claim(ctx(), "k", "dead-worker", now)
	must(t, err)
	n, err := s.Jobs().RequeueRunning(ctx())
	must(t, err)
	if n != 1 {
		t.Fatalf("requeued %d, want 1", n)
	}
	got, err := s.Jobs().Claim(ctx(), "k", "w", now)
	must(t, err)
	if got.ID != j.ID || got.Attempts != 2 {
		t.Fatalf("requeued job: %+v", got)
	}
}

func testScheduledTasks(t *testing.T, s db.Store) {
	now := db.Now()
	task := &domain.ScheduledTask{Key: "backup", Interval: 24 * time.Hour, Enabled: true, NextRunAt: now}
	must(t, s.Tasks().Ensure(ctx(), task))
	// Ensure keeps existing settings.
	must(t, s.Tasks().Ensure(ctx(), &domain.ScheduledTask{Key: "backup", Interval: time.Hour, Enabled: false, NextRunAt: now}))
	got, err := s.Tasks().Get(ctx(), "backup")
	must(t, err)
	if got.Interval != 24*time.Hour || !got.Enabled || got.LastRunAt != nil {
		t.Fatalf("task: %+v", got)
	}
	next := now.Add(24 * time.Hour)
	must(t, s.Tasks().MarkRun(ctx(), "backup", now, next))
	got, _ = s.Tasks().Get(ctx(), "backup")
	if got.LastRunAt == nil || !got.LastRunAt.Equal(now) || !got.NextRunAt.Equal(next) {
		t.Fatalf("after MarkRun: %+v", got)
	}
	got.Enabled, got.Interval = false, 6*time.Hour
	must(t, s.Tasks().Update(ctx(), got))
	list, err := s.Tasks().List(ctx())
	must(t, err)
	if len(list) != 1 || list[0].Enabled || list[0].Interval != 6*time.Hour {
		t.Fatalf("after Update: %+v", list[0])
	}
	wantErr(t, s.Tasks().Update(ctx(), &domain.ScheduledTask{Key: "nope", Interval: time.Hour}), db.ErrNotFound)
}
