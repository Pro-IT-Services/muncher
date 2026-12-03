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
	"muncher/internal/domain"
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
	// Two-factor secrets are encrypted with the old server's secret.key,
	// which a backup does not hold.
	if ids, err := store.Users().ListTOTPUsers(ctx); err == nil && len(ids) > 0 {
		log.Warn("accounts with two-factor sign-in need the old server's secret.key in the data directory; "+
			"without it they sign in with a recovery code and set two-factor sign-in up again "+
			"(muncher reset-2fa -user NAME turns it off for one account)", "accounts", len(ids))
	}
	return m, nil
}

// ResetTwoFactorCommand turns off two-factor sign-in for one account (a lost
// phone, and no recovery code left). Anyone who can run it can already
// change the server's files.
func ResetTwoFactorCommand(ctx context.Context, dataDir, username string) error {
	boot, _, found, err := config.Load(dataDir)
	if err != nil {
		return err
	}
	if !found {
		return errors.New("no configuration in " + dataDir)
	}
	store, err := setup.OpenStore(ctx, dataDir, &boot.Database)
	if err != nil {
		return err
	}
	defer store.Close()
	u, err := store.Users().GetByUsername(ctx, username)
	if errors.Is(err, db.ErrNotFound) {
		return fmt.Errorf("no account named %q", username)
	}
	if err != nil {
		return err
	}
	if err := store.Users().DeleteTOTP(ctx, u.ID); err != nil {
		return err
	}
	_ = store.Activity().Add(ctx, &domain.Activity{ID: db.NewID(), At: db.Now(), UserID: u.ID, Severity: "warn",
		Kind: "auth.2fa_disabled", Message: "Two-factor sign-in turned off for " + u.Username + " from the command line", Data: "{}"})
	return nil
}
