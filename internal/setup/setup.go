// Package setup runs the first-start wizard: choose the database, create the
// owner account, write the bootstrap configuration.
package setup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"muncher/internal/auth"
	"muncher/internal/config"
	"muncher/internal/db"
	"muncher/internal/db/postgres"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/lang"
)

var (
	ErrBadToken      = errors.New("setup token is not valid")
	ErrAlreadyDone   = errors.New("setup is already complete")
	ErrOwnerExists   = errors.New("an owner account already exists")
	ErrForeignSchema = errors.New("the database contains tables that are not Muncher's; use an empty database")
)

// ValidationError is a problem with the submitted answers.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Wizard holds the state of an unfinished setup.
type Wizard struct {
	mu        sync.Mutex
	token     string
	dataDir   string
	boot      *config.Bootstrap
	store     db.Store // set once the database is chosen (or given at start)
	saved     bool     // bootstrap file written
	done      bool
	log       *slog.Logger
	onDone    func(db.Store)
	openStore func(ctx context.Context, dataDir string, d *config.Database) (db.Store, error)
	// SaveMetadata stores the wizard's metadata answers (the app sets it;
	// the keys are stored encrypted, which this package knows nothing of).
	SaveMetadata func(ctx context.Context, store db.Store, m MetadataChoice) error
}

// New returns a wizard. store is nil when the database still has to be chosen;
// otherwise the bootstrap already exists and only the owner is missing.
// onDone is called once with the ready store after setup completes.
func New(token, dataDir string, boot *config.Bootstrap, store db.Store, log *slog.Logger, onDone func(db.Store)) *Wizard {
	return &Wizard{
		token: token, dataDir: dataDir, boot: boot, store: store,
		saved: store != nil, log: log, onDone: onDone, openStore: OpenStore,
	}
}

// Status describes what the wizard still needs.
type Status struct {
	NeedsDatabase bool `json:"needsDatabase"`
	NeedsOwner    bool `json:"needsOwner"`
}

// Status reports the remaining steps.
func (w *Wizard) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Status{NeedsDatabase: w.store == nil || !w.saved, NeedsOwner: !w.done}
}

// Token is the setup token, for callers that are trusted without typing it
// (the API lets requests from this computer and the local network through).
func (w *Wizard) Token() string { return w.token }

// CheckToken verifies the setup token.
func (w *Wizard) CheckToken(t string) error {
	if !auth.EqualSecret(t, w.token) {
		return ErrBadToken
	}
	return nil
}

// OpenStore opens the configured backend.
func OpenStore(ctx context.Context, dataDir string, d *config.Database) (db.Store, error) {
	switch d.Driver {
	case db.DriverSQLite:
		return sqlite.Open(ctx, d.SQLitePath(dataDir))
	case db.DriverPostgres:
		return postgres.Open(ctx, d.PostgresDSN())
	}
	return nil, fmt.Errorf("unknown database driver %q", d.Driver)
}

// DBTestResult is the outcome of a connection test.
type DBTestResult struct {
	OK      bool   `json:"ok"`
	Version string `json:"version,omitempty"`
	Schema  string `json:"schema,omitempty"` // empty, ours, foreign
	Message string `json:"message"`
}

// TestDatabase checks that a database can be used, without changing it.
func TestDatabase(ctx context.Context, dataDir string, d *config.Database) DBTestResult {
	if err := d.Validate(); err != nil {
		return DBTestResult{Message: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if d.Driver == db.DriverSQLite {
		path := d.SQLitePath(dataDir)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			if err := checkWritableDir(filepath.Dir(path)); err != nil {
				return DBTestResult{Message: "cannot create the database file: " + err.Error()}
			}
			return DBTestResult{OK: true, Version: "SQLite (embedded)", Schema: string(db.SchemaEmpty),
				Message: "A new database will be created at " + path}
		}
	}

	s, err := OpenStore(ctx, dataDir, d)
	if err != nil {
		return DBTestResult{Message: "connection failed: " + err.Error()}
	}
	defer s.Close()
	ver, err := s.ServerVersion(ctx)
	if err != nil {
		return DBTestResult{Message: "could not read the server version: " + err.Error()}
	}
	res := DBTestResult{Version: ver}
	if ps, ok := s.(*postgres.Store); ok {
		n, err := ps.ServerVersionNum(ctx)
		if err != nil {
			res.Message = err.Error()
			return res
		}
		if n < postgres.MinServerVersionNum {
			res.Message = "PostgreSQL " + strconv.Itoa(postgres.MinServerVersionNum/10000) + " or newer is required"
			return res
		}
		if ok, err := ps.CanCreateTables(ctx); err != nil || !ok {
			res.Message = "the user may not create tables in this database"
			return res
		}
	}
	st, err := s.SchemaState(ctx)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	res.Schema = string(st)
	switch st {
	case db.SchemaForeign:
		res.Message = ErrForeignSchema.Error()
	case db.SchemaOurs:
		res.OK, res.Message = true, "Existing Muncher database found; it will be upgraded if needed"
	default:
		res.OK, res.Message = true, "Connection works and the database is empty"
	}
	return res
}

func checkWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".muncher-write-test-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

// MetadataChoice is how titles get their details: the language and country,
// and whether Muncher's built-in keys or the admin's own are used.
type MetadataChoice struct {
	Language   string `json:"language"`
	Country    string `json:"country"`
	UseBuiltIn bool   `json:"useBuiltIn"`
	TMDbKey    string `json:"tmdbKey,omitempty"`
	FanartKey  string `json:"fanartKey,omitempty"`
	OMDbKey    string `json:"omdbKey,omitempty"`
}

// CompleteRequest carries the wizard's answers.
type CompleteRequest struct {
	Token    string           `json:"token"`
	Database *config.Database `json:"database,omitempty"`
	// Metadata is optional; without it the defaults apply (built-in keys,
	// en-US).
	Metadata *MetadataChoice `json:"metadata,omitempty"`
	Owner    struct {
		Username string `json:"username"`
		Password string `json:"password"`
	} `json:"owner"`
}

// Complete applies the answers. Each step is safe to retry if a later one fails.
func (w *Wizard) Complete(ctx context.Context, req CompleteRequest) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done {
		return ErrAlreadyDone
	}
	if err := w.CheckToken(req.Token); err != nil {
		return err
	}
	// Validate everything before touching any state.
	if err := domain.ValidateUsername(req.Owner.Username); err != nil {
		return &ValidationError{err.Error()}
	}
	if err := auth.ValidatePassword(req.Owner.Password, req.Owner.Username); err != nil {
		return &ValidationError{err.Error()}
	}

	if w.store == nil {
		if req.Database == nil {
			return &ValidationError{"choose a database"}
		}
		if err := req.Database.Validate(); err != nil {
			return &ValidationError{err.Error()}
		}
		if res := TestDatabase(ctx, w.dataDir, req.Database); !res.OK {
			return &ValidationError{res.Message}
		}
		s, err := w.openStore(ctx, w.dataDir, req.Database)
		if err != nil {
			return err
		}
		if err := s.Migrate(ctx); err != nil {
			s.Close()
			return err
		}
		w.store = s
		w.boot.Database = *req.Database
	}
	if !w.saved {
		if err := config.Save(w.dataDir, w.boot); err != nil {
			return fmt.Errorf("write configuration: %w", err)
		}
		w.saved = true
	}

	// Before the owner, so that a failure here can be retried.
	if req.Metadata != nil && w.SaveMetadata != nil {
		if err := w.SaveMetadata(ctx, w.store, *req.Metadata); err != nil {
			return fmt.Errorf("save the metadata choice: %w", err)
		}
	}

	hash, err := auth.HashPassword(req.Owner.Password)
	if err != nil {
		return err
	}
	now := db.Now()
	owner := &domain.User{
		ID: db.NewID(), Username: req.Owner.Username, DisplayName: req.Owner.Username,
		PasswordHash: hash, Role: domain.RoleOwner, CreatedAt: now,
	}
	if req.Metadata != nil && lang.Valid(lang.Of(req.Metadata.Language)) {
		owner.Language = lang.Of(req.Metadata.Language)
	}
	err = w.store.InTx(ctx, func(r db.Repos) error {
		n, err := r.Users().CountByRole(ctx, domain.RoleOwner)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrOwnerExists
		}
		if err := r.Users().Create(ctx, owner); err != nil {
			return err
		}
		if owner.Language != "" {
			if err := r.Users().SetLanguage(ctx, owner.ID, owner.Language); err != nil {
				return err
			}
		}
		if err := r.Settings().Set(ctx, "setup.completed_at", strconv.FormatInt(db.Millis(now), 10)); err != nil {
			return err
		}
		return r.Activity().Add(ctx, &domain.Activity{
			ID: db.NewID(), At: now, UserID: owner.ID, Severity: "info", Kind: "setup.completed",
			Message: "Setup completed; owner account " + owner.Username + " created",
		})
	})
	if err != nil {
		return err
	}
	w.done = true
	w.log.Info("setup complete", "owner", owner.Username, "database", w.store.Dialect())
	w.onDone(w.store)
	return nil
}
