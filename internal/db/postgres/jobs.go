package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Jobs() db.JobRepo   { return jobRepo(x) }
func (x repos) Tasks() db.TaskRepo { return taskRepo(x) }

func (s *Store) Jobs() db.JobRepo   { return repos{q: s.q}.Jobs() }
func (s *Store) Tasks() db.TaskRepo { return repos{q: s.q}.Tasks() }

type jobRepo repos

func toJob(j gen.Job) *domain.Job {
	return &domain.Job{
		ID:          j.ID.String(),
		Kind:        j.Kind,
		Payload:     j.Payload,
		State:       domain.JobState(j.State),
		Priority:    int(j.Priority),
		RunAt:       db.FromMillis(j.RunAt),
		Attempts:    int(j.Attempts),
		MaxAttempts: int(j.MaxAttempts),
		LastError:   j.LastError,
		DedupeKey:   deref(j.DedupeKey),
		LockedBy:    deref(j.LockedBy),
		Progress:    j.Progress,
		CreatedAt:   db.FromMillis(j.CreatedAt),
		StartedAt:   tptr(j.StartedAt),
		FinishedAt:  tptr(j.FinishedAt),
	}
}

func rowsOne(n int64, err error) error {
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x jobRepo) Insert(ctx context.Context, j *domain.Job) error {
	id, err := mustID(j.ID)
	if err != nil {
		return err
	}
	if j.Payload == "" {
		j.Payload = "{}"
	}
	return mapErr(x.q.InsertJob(ctx, gen.InsertJobParams{
		ID: id, Kind: j.Kind, Payload: j.Payload, Priority: int32(j.Priority),
		RunAt: db.Millis(j.RunAt), MaxAttempts: int32(j.MaxAttempts), DedupeKey: optStr(j.DedupeKey),
		CreatedAt: db.Millis(j.CreatedAt),
	}))
}

func (x jobRepo) Get(ctx context.Context, id string) (*domain.Job, error) {
	jid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	j, err := x.q.GetJob(ctx, jid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toJob(j), nil
}

func (x jobRepo) GetActiveByDedupe(ctx context.Context, key string) (*domain.Job, error) {
	j, err := x.q.GetActiveJobByDedupe(ctx, &key)
	if err != nil {
		return nil, mapErr(err)
	}
	return toJob(j), nil
}

func (x jobRepo) Claim(ctx context.Context, kind, worker string, now time.Time) (*domain.Job, error) {
	j, err := x.q.ClaimJob(ctx, gen.ClaimJobParams{LockedBy: &worker, Now: msPtr(now), Kind: kind})
	if err != nil {
		return nil, mapErr(err)
	}
	return toJob(j), nil
}

func (x jobRepo) Complete(ctx context.Context, id string, at time.Time) error {
	jid, err := mustID(id)
	if err != nil {
		return err
	}
	return rowsOne(x.q.CompleteJob(ctx, gen.CompleteJobParams{FinishedAt: msPtr(at), ID: jid}))
}

func (x jobRepo) Retry(ctx context.Context, id string, runAt time.Time, lastErr string) error {
	jid, err := mustID(id)
	if err != nil {
		return err
	}
	return rowsOne(x.q.RetryJob(ctx, gen.RetryJobParams{RunAt: db.Millis(runAt), LastError: lastErr, ID: jid}))
}

func (x jobRepo) Fail(ctx context.Context, id string, at time.Time, lastErr string) error {
	jid, err := mustID(id)
	if err != nil {
		return err
	}
	return rowsOne(x.q.FailJob(ctx, gen.FailJobParams{LastError: lastErr, FinishedAt: msPtr(at), ID: jid}))
}

func (x jobRepo) Cancel(ctx context.Context, id string, at time.Time) error {
	jid, err := mustID(id)
	if err != nil {
		return err
	}
	return rowsOne(x.q.CancelJob(ctx, gen.CancelJobParams{FinishedAt: msPtr(at), ID: jid}))
}

func (x jobRepo) SetProgress(ctx context.Context, id string, progress float64) error {
	jid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetJobProgress(ctx, gen.SetJobProgressParams{Progress: progress, ID: jid}))
}

func (x jobRepo) RequeueRunning(ctx context.Context) (int64, error) {
	n, err := x.q.RequeueRunningJobs(ctx)
	return n, mapErr(err)
}

func (x jobRepo) List(ctx context.Context, limit int) ([]*domain.Job, error) {
	rows, err := x.q.ListJobs(ctx, int32(min(limit, 10000)))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Job, len(rows))
	for i, r := range rows {
		out[i] = toJob(r)
	}
	return out, nil
}

func (x jobRepo) DeleteFinishedBefore(ctx context.Context, before time.Time) (int64, error) {
	n, err := x.q.DeleteFinishedJobsBefore(ctx, msPtr(before))
	return n, mapErr(err)
}

type taskRepo repos

func toTask(t gen.ScheduledTask) *domain.ScheduledTask {
	return &domain.ScheduledTask{
		Key:       t.Key,
		Interval:  time.Duration(t.IntervalMs) * time.Millisecond,
		Enabled:   t.Enabled,
		NextRunAt: db.FromMillis(t.NextRunAt),
		LastRunAt: tptr(t.LastRunAt),
	}
}

func (x taskRepo) Ensure(ctx context.Context, t *domain.ScheduledTask) error {
	return mapErr(x.q.EnsureScheduledTask(ctx, gen.EnsureScheduledTaskParams{
		Key: t.Key, IntervalMs: t.Interval.Milliseconds(), Enabled: t.Enabled, NextRunAt: db.Millis(t.NextRunAt),
	}))
}

func (x taskRepo) Get(ctx context.Context, key string) (*domain.ScheduledTask, error) {
	t, err := x.q.GetScheduledTask(ctx, key)
	if err != nil {
		return nil, mapErr(err)
	}
	return toTask(t), nil
}

func (x taskRepo) List(ctx context.Context) ([]*domain.ScheduledTask, error) {
	rows, err := x.q.ListScheduledTasks(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ScheduledTask, len(rows))
	for i, r := range rows {
		out[i] = toTask(r)
	}
	return out, nil
}

func (x taskRepo) MarkRun(ctx context.Context, key string, ranAt, next time.Time) error {
	return mapErr(x.q.MarkScheduledTaskRun(ctx, gen.MarkScheduledTaskRunParams{
		LastRunAt: msPtr(ranAt), NextRunAt: db.Millis(next), Key: key,
	}))
}

func (x taskRepo) Update(ctx context.Context, t *domain.ScheduledTask) error {
	return rowsOne(x.q.UpdateScheduledTask(ctx, gen.UpdateScheduledTaskParams{
		IntervalMs: t.Interval.Milliseconds(), Enabled: t.Enabled, NextRunAt: db.Millis(t.NextRunAt), Key: t.Key,
	}))
}
