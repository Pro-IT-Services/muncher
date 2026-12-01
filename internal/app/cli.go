package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"muncher/internal/backup"
	"muncher/internal/buildinfo"
	"muncher/internal/config"
	"muncher/internal/db"
	"muncher/internal/setup"
)

// BackupCommand writes a backup of the configured database. out may be empty
// (the backups folder in the data directory).
func BackupCommand(ctx context.Context, dataDir, out string) (string, *backup.Manifest, error) {
	boot, _, found, err := config.Load(dataDir)
	if err != nil {
		return "", nil, err
	}
	if !found {
		return "", nil, errors.New("no configuration in " + dataDir + "; nothing to back up")
	}
	store, err := setup.OpenStore(ctx, dataDir, &boot.Database)
	if err != nil {
		return "", nil, err
	}
	defer store.Close()
	if st, err := store.SchemaState(ctx); err != nil {
		return "", nil, err
	} else if st != db.SchemaOurs {
		return "", nil, fmt.Errorf("the configured database holds no Muncher data (%s)", st)
	}
	if out == "" {
		out = filepath.Join(BackupDir(dataDir), backup.FileName(backup.KindManual, time.Now()))
	}
	m, err := backup.WriteFile(ctx, store, out, buildinfo.Version)
	return out, m, err
}

// RestoreCommand loads a backup into the configured database, which must be
// empty. Without a configuration it creates a SQLite database in the data
// directory and writes config.yaml, so the server then starts normally.
// Stop the server before restoring.
func RestoreCommand(ctx context.Context, dataDir, from string, log *slog.Logger) (*backup.Manifest, error) {
	if _, err := backup.ReadManifest(from); err != nil {
		return nil, err
	}
	boot, _, found, err := config.Load(dataDir)
	if err != nil {
		return nil, err
	}
	if !found {
		boot.Database = config.Database{Driver: db.DriverSQLite}
		log.Info("no configuration found; restoring into a new SQLite database", "data_dir", dataDir)
	}
	store, err := setup.OpenStore(ctx, dataDir, &boot.Database)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	m, err := backup.Restore(ctx, store, from)
	if err != nil {
		return nil, err
	}
	if !found {
		if err := config.Save(dataDir, boot); err != nil {
			return nil, fmt.Errorf("data restored, but writing config.yaml failed: %w", err)
		}
	}
	return m, nil
}
