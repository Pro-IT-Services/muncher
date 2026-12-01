package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Jobs() db.JobRepo   { return jobRepo(x) }
func (x repos) Tasks() db.TaskRepo { return taskRepo(x) }

func (s *Store) Jobs() db.JobRepo   { return repos{w: s.qw, r: s.qr}.Jobs() }
func (s *Store) Tasks() db.TaskRepo { return repos{w: s.qw, r: s.qr}.Tasks() }

type jobRepo repos

func toJob(j gen.Job) *domain.Job {
	return &domain.Job{
		ID:          j.ID,
		Kind:        j.Kind,
		Payload:     j.Payload,
		State:       domain.JobState(j.State),
		Priority:    int(j.Priority),
		RunAt:       db.FromMillis(j.RunAt),
		Attempts:    int(j.Attempts),
		MaxAttempts: int(j.MaxAttempts),
		LastError:   j.LastError,
		DedupeKey:   j.DedupeKey.String,
		LockedBy:    j.LockedBy.String,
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
	if j.Payload == "" {
		j.Payload = "{}"
	}
	return mapErr(x.w.InsertJob(ctx, gen.InsertJobParams{
		ID: j.ID, Kind: j.Kind, Payload: j.Payload, Priority: int64(j.Priority),
		RunAt: db.Millis(j.RunAt), MaxAttempts: int64(j.MaxAttempts), DedupeKey: nstr(j.DedupeKey),
		CreatedAt: db.Millis(j.CreatedAt),
	}))
}

func (x jobRepo) Get(ctx context.Context, id string) (*domain.Job, error) {
	j, err := x.r.GetJob(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toJob(j), nil
}

func (x jobRepo) GetActiveByDedupe(ctx context.Context, key string) (*domain.Job, error) {
	j, err := x.r.GetActiveJobByDedupe(ctx, nstr(key))
	if err != nil {
		return nil, mapErr(err)
	}
	return toJob(j), nil
}

func (x jobRepo) Claim(ctx context.Context, kind, worker string, now time.Time) (*domain.Job, error) {
	j, err := x.w.ClaimJob(ctx, gen.ClaimJobParams{LockedBy: nstr(worker), Now: ms(now), Kind: kind})
	if err != nil {
		return nil, mapErr(err)
	}
	return toJob(j), nil
}

func (x jobRepo) Complete(ctx context.Context, id string, at time.Time) error {
	return rowsOne(x.w.CompleteJob(ctx, gen.CompleteJobParams{FinishedAt: ms(at), ID: id}))
}

func (x jobRepo) Retry(ctx context.Context, id string, runAt time.Time, lastErr string) error {
	return rowsOne(x.w.RetryJob(ctx, gen.RetryJobParams{RunAt: db.Millis(runAt), LastError: lastErr, ID: id}))
}

func (x jobRepo) Fail(ctx context.Context, id string, at time.Time, lastErr string) error {
	return rowsOne(x.w.FailJob(ctx, gen.FailJobParams{LastError: lastErr, FinishedAt: ms(at), ID: id}))
}

func (x jobRepo) Cancel(ctx context.Context, id string, at time.Time) error {
	return rowsOne(x.w.CancelJob(ctx, gen.CancelJobParams{FinishedAt: ms(at), ID: id}))
}

func (x jobRepo) SetProgress(ctx context.Context, id string, progress float64) error {
	return mapErr(x.w.SetJobProgress(ctx, gen.SetJobProgressParams{Progress: progress, ID: id}))
}

func (x jobRepo) RequeueRunning(ctx context.Context) (int64, error) {
	n, err := x.w.RequeueRunningJobs(ctx)
	return n, mapErr(err)
}

func (x jobRepo) List(ctx context.Context, limit int) ([]*domain.Job, error) {
	rows, err := x.r.ListJobs(ctx, int64(limit))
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
	n, err := x.w.DeleteFinishedJobsBefore(ctx, ms(before))
	return n, mapErr(err)
}

type taskRepo repos

func toTask(t gen.ScheduledTask) *domain.ScheduledTask {
	return &domain.ScheduledTask{
		Key:       t.Key,
		Interval:  time.Duration(t.IntervalMs) * time.Millisecond,
		Enabled:   t.Enabled != 0,
		NextRunAt: db.FromMillis(t.NextRunAt),
		LastRunAt: tptr(t.LastRunAt),
	}
}

func (x taskRepo) Ensure(ctx context.Context, t *domain.ScheduledTask) error {
	return mapErr(x.w.EnsureScheduledTask(ctx, gen.EnsureScheduledTaskParams{
		Key: t.Key, IntervalMs: t.Interval.Milliseconds(), Enabled: b2i(t.Enabled), NextRunAt: db.Millis(t.NextRunAt),
	}))
}

func (x taskRepo) Get(ctx context.Context, key string) (*domain.ScheduledTask, error) {
	t, err := x.r.GetScheduledTask(ctx, key)
	if err != nil {
		return nil, mapErr(err)
	}
	return toTask(t), nil
}

func (x taskRepo) List(ctx context.Context) ([]*domain.ScheduledTask, error) {
	rows, err := x.r.ListScheduledTasks(ctx)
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
	return mapErr(x.w.MarkScheduledTaskRun(ctx, gen.MarkScheduledTaskRunParams{
		LastRunAt: ms(ranAt), NextRunAt: db.Millis(next), Key: key,
	}))
}

func (x taskRepo) Update(ctx context.Context, t *domain.ScheduledTask) error {
	return rowsOne(x.w.UpdateScheduledTask(ctx, gen.UpdateScheduledTaskParams{
		IntervalMs: t.Interval.Milliseconds(), Enabled: b2i(t.Enabled), NextRunAt: db.Millis(t.NextRunAt), Key: t.Key,
	}))
}
