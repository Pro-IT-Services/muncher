package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"muncher/internal/activity"
	"muncher/internal/backup"
	"muncher/internal/buildinfo"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
)

// Job kinds and scheduled task keys.
const (
	KindBackup      = "backup"
	KindJobsCleanup = "jobs.cleanup"

	TaskBackup      = "backup.daily"
	TaskJobsCleanup = "jobs.cleanup"

	keepScheduledBackups  = 7
	keepPreMigrateBackups = 5
	keepFinishedJobs      = 30 * 24 * time.Hour
)

// BackupPayload is the payload of a backup job.
type BackupPayload struct {
	Kind string `json:"kind"` // backup.KindManual or backup.KindScheduled
}

func registerJobs(r *jobs.Runner, s *jobs.Scheduler, store db.Store, act *activity.Log, backupDir string) {
	r.Register(KindBackup, jobs.KindConfig{
		Timeout: 2 * time.Hour,
		Handler: func(ctx context.Context, j *domain.Job, p *jobs.Progress) error {
			var pl BackupPayload
			if err := json.Unmarshal([]byte(j.Payload), &pl); err != nil {
				return jobs.Permanent(err)
			}
			if pl.Kind != backup.KindManual && pl.Kind != backup.KindScheduled {
				return jobs.Permanent(fmt.Errorf("unknown backup kind %q", pl.Kind))
			}
			name := backup.FileName(pl.Kind, time.Now())
			m, err := backup.WriteFile(ctx, store, filepath.Join(backupDir, name), buildinfo.Version)
			if err != nil {
				return err
			}
			p.Set(0.9)
			if pl.Kind == backup.KindScheduled {
				if _, err := backup.Prune(backupDir, backup.KindScheduled, keepScheduledBackups); err != nil {
					return fmt.Errorf("prune old backups: %w", err)
				}
			}
			var rows int64
			for _, t := range m.Tables {
				rows += t.Rows
			}
			act.Add(ctx, "", "info", "backup.created",
				fmt.Sprintf("Backup %s created (%d rows)", name, rows), map[string]any{"file": name})
			return nil
		},
	})
	r.Register(KindJobsCleanup, jobs.KindConfig{
		Handler: func(ctx context.Context, _ *domain.Job, _ *jobs.Progress) error {
			_, err := store.Jobs().DeleteFinishedBefore(ctx, db.Now().Add(-keepFinishedJobs))
			return err
		},
	})

	s.Register(jobs.TaskDef{
		Key: TaskBackup, Kind: KindBackup, Payload: BackupPayload{Kind: backup.KindScheduled},
		Interval: 24 * time.Hour, Enabled: true,
		Description: fmt.Sprintf("Back up the database; keeps the last %d", keepScheduledBackups),
	})
	s.Register(jobs.TaskDef{
		Key: TaskJobsCleanup, Kind: KindJobsCleanup, Interval: 24 * time.Hour, Enabled: true,
		Description: "Remove finished background tasks older than 30 days",
	})
}
