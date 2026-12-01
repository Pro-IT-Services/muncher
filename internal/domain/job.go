package domain

import "time"

// JobState is the lifecycle state of a background job.
type JobState string

const (
	JobQueued    JobState = "queued"
	JobRunning   JobState = "running"
	JobSucceeded JobState = "succeeded"
	JobFailed    JobState = "failed"
	JobCancelled JobState = "cancelled"
)

// Finished reports whether the job will not run again.
func (s JobState) Finished() bool {
	return s == JobSucceeded || s == JobFailed || s == JobCancelled
}

// Job is one unit of background work.
type Job struct {
	ID          string
	Kind        string
	Payload     string // JSON
	State       JobState
	Priority    int
	RunAt       time.Time
	Attempts    int
	MaxAttempts int
	LastError   string
	DedupeKey   string // empty: no deduplication
	LockedBy    string
	Progress    float64 // 0..1
	CreatedAt   time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// ScheduledTask is a recurring job definition's persisted state.
type ScheduledTask struct {
	Key       string
	Interval  time.Duration
	Enabled   bool
	NextRunAt time.Time
	LastRunAt *time.Time
}
