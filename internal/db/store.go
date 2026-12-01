// Package db defines the storage interface every module uses. The sqlite and
// postgres packages implement it; only those two packages contain SQL.
package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"muncher/internal/domain"
)

var (
	// ErrNotFound is returned when a requested row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict is returned when a write violates a uniqueness rule.
	ErrConflict = errors.New("conflict")
)

// Driver names used in configuration.
const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
)

// SchemaState describes what a database contains before migrations run.
type SchemaState string

const (
	SchemaEmpty   SchemaState = "empty"   // no tables at all
	SchemaOurs    SchemaState = "ours"    // a Muncher schema (possibly older)
	SchemaForeign SchemaState = "foreign" // tables that are not Muncher's
)

// Store is the full storage interface.
//
// Repositories returned directly by a Store run each call in its own
// transaction. Use InTx to group writes; inside fn, use only the Repos passed
// in, never the outer Store, or SQLite's single writer will deadlock.
type Store interface {
	Repos
	Backupable
	Dialect() string
	Ping(ctx context.Context) error
	Close() error
	// SchemaState inspects the database without changing it.
	SchemaState(ctx context.Context) (SchemaState, error)
	// Migrate applies all pending migrations.
	Migrate(ctx context.Context) error
	// PendingMigrations reports how many migrations Migrate would apply.
	PendingMigrations(ctx context.Context) (int, error)
	// ServerVersion returns a human-readable database engine version.
	ServerVersion(ctx context.Context) (string, error)
	InTx(ctx context.Context, fn func(Repos) error) error
}

// Repos groups the per-area repositories.
type Repos interface {
	Settings() SettingsRepo
	Users() UserRepo
	Devices() DeviceRepo
	Tokens() TokenRepo
	Activity() ActivityRepo
	Jobs() JobRepo
	Tasks() TaskRepo
	Libraries() LibraryRepo
	Items() ItemRepo
	Media() MediaRepo
	UserData() UserDataRepo
}

// LibraryRepo stores libraries and their folders.
type LibraryRepo interface {
	Insert(ctx context.Context, l *domain.Library) error // also stores l.Paths
	Update(ctx context.Context, l *domain.Library) error // name and settings
	SetPaths(ctx context.Context, libraryID string, paths []string) error
	Delete(ctx context.Context, id string) error
	Get(ctx context.Context, id string) (*domain.Library, error) // with Paths
	List(ctx context.Context) ([]*domain.Library, error)         // with Paths
	AllPaths(ctx context.Context) ([]domain.LibraryPath, error)
	SetScanned(ctx context.Context, id string, at time.Time) error
	Counts(ctx context.Context, id string) (domain.LibraryCounts, error)
}

// Sort orders for browsing.
const (
	SortTitle = "title"
	SortAdded = "added"
	SortYear  = "year"
)

// ItemRepo stores the catalogue.
type ItemRepo interface {
	Insert(ctx context.Context, it *domain.Item) error
	Get(ctx context.Context, id string) (*domain.Item, error)
	GetByGroupKey(ctx context.Context, libraryID, key string) (*domain.Item, error)
	// UpdateNaming stores title, sort title, numbering, year and premiere date.
	UpdateNaming(ctx context.Context, it *domain.Item) error
	SetRuntime(ctx context.Context, id string, runtimeMs *int64) error
	Delete(ctx context.Context, id string) error
	CountChildren(ctx context.Context, parentID string) (int64, error)
	// RefreshAvailability recomputes Available for a whole library.
	RefreshAvailability(ctx context.Context, libraryID string) error
	// DeleteUnavailable removes items with no files present, and seasons and
	// shows left empty. Only ever called on an explicit admin request.
	DeleteUnavailable(ctx context.Context, libraryID string) (int64, error)

	TopCards(ctx context.Context, userID, libraryID, sort string, limit, offset int) ([]*domain.ItemCard, error)
	CountTop(ctx context.Context, libraryID string) (int64, error)
	ChildCards(ctx context.Context, userID, parentID string) ([]*domain.ItemCard, error)
	ContinueWatching(ctx context.Context, userID string, limit int) ([]*domain.ItemCard, error)
	RecentlyAdded(ctx context.Context, limit int) ([]*domain.ItemCard, error)
}

// MediaRepo stores versions, files, streams and chapters.
type MediaRepo interface {
	InsertVersion(ctx context.Context, v *domain.Version) error
	GetVersion(ctx context.Context, id string) (*domain.Version, error)
	GetVersionByKey(ctx context.Context, itemID, key string) (*domain.Version, error)
	UpdateVersionMedia(ctx context.Context, v *domain.Version) error
	ListVersions(ctx context.Context, itemID string) ([]*domain.Version, error)
	DeleteVersion(ctx context.Context, id string) error
	CountFilesInVersion(ctx context.Context, versionID string) (int64, error)
	CountVersions(ctx context.Context, itemID string) (int64, error)

	InsertFile(ctx context.Context, f *domain.MediaFile) error
	GetFile(ctx context.Context, id string) (*domain.MediaFile, error)
	ListFilesByLibrary(ctx context.Context, libraryID string) ([]*domain.MediaFile, error)
	ListFilesByVersion(ctx context.Context, versionID string) ([]*domain.MediaFile, error)
	// FindMissingByHash finds a missing file with the same content, to detect moves.
	FindMissingByHash(ctx context.Context, libraryID, hash string, size int64) (*domain.MediaFile, error)
	UpdateFileStat(ctx context.Context, id string, size int64, mtime time.Time, hash string) error
	UpdateFileProbe(ctx context.Context, f *domain.MediaFile) error
	MoveFile(ctx context.Context, id, path, versionID string, part int, mtime time.Time) error
	MarkFileMissing(ctx context.Context, id string, at time.Time) error
	ClearFileMissing(ctx context.Context, id string) error

	// ReplaceStreams swaps a file's streams; call inside a transaction.
	ReplaceStreams(ctx context.Context, fileID string, streams []*domain.Stream) error
	GetStream(ctx context.Context, id string) (*domain.Stream, error)
	ListStreams(ctx context.Context, fileID string) ([]*domain.Stream, error)
	ReplaceChapters(ctx context.Context, fileID string, chapters []*domain.Chapter) error
	ListChapters(ctx context.Context, fileID string) ([]*domain.Chapter, error)

	// ExternalSubtitlePaths returns, per file id, the external subtitle files recorded.
	ExternalSubtitlePaths(ctx context.Context, libraryID string) (map[string][]string, error)
	// DeleteMissingFiles and DeleteEmptyVersions clean up after an explicit
	// admin request; scans never call them.
	DeleteMissingFiles(ctx context.Context, libraryID string) (int64, error)
	DeleteEmptyVersions(ctx context.Context, libraryID string) (int64, error)
}

// UserDataRepo stores per-user watch state.
type UserDataRepo interface {
	Get(ctx context.Context, userID, itemID string) (*domain.UserItemData, error)
	Upsert(ctx context.Context, d *domain.UserItemData) error
	// Copy gives toItem the watch state of fromItem where it has none.
	Copy(ctx context.Context, fromItemID, toItemID string) error
}

// JobRepo stores the background job queue.
type JobRepo interface {
	// Insert queues a job. A job whose DedupeKey matches a queued or running
	// job fails with ErrConflict.
	Insert(ctx context.Context, j *domain.Job) error
	Get(ctx context.Context, id string) (*domain.Job, error)
	GetActiveByDedupe(ctx context.Context, key string) (*domain.Job, error)
	// Claim marks the next due job of kind as running; ErrNotFound if none.
	Claim(ctx context.Context, kind, worker string, now time.Time) (*domain.Job, error)
	Complete(ctx context.Context, id string, at time.Time) error
	Retry(ctx context.Context, id string, runAt time.Time, lastErr string) error
	Fail(ctx context.Context, id string, at time.Time, lastErr string) error
	// Cancel stops a queued or running job; ErrNotFound if it already finished.
	Cancel(ctx context.Context, id string, at time.Time) error
	SetProgress(ctx context.Context, id string, progress float64) error
	// RequeueRunning returns jobs left running by a stopped process to the queue.
	RequeueRunning(ctx context.Context) (int64, error)
	List(ctx context.Context, limit int) ([]*domain.Job, error)
	DeleteFinishedBefore(ctx context.Context, before time.Time) (int64, error)
}

// TaskRepo stores recurring task schedules.
type TaskRepo interface {
	// Ensure creates the task if it does not exist; existing settings are kept.
	Ensure(ctx context.Context, t *domain.ScheduledTask) error
	Get(ctx context.Context, key string) (*domain.ScheduledTask, error)
	List(ctx context.Context) ([]*domain.ScheduledTask, error)
	MarkRun(ctx context.Context, key string, ranAt, next time.Time) error
	Update(ctx context.Context, t *domain.ScheduledTask) error
}

// SettingsRepo stores server settings as JSON values.
type SettingsRepo interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, jsonValue string) error
	All(ctx context.Context) (map[string]string, error)
}

// UserRepo stores accounts.
type UserRepo interface {
	Create(ctx context.Context, u *domain.User) error
	Get(ctx context.Context, id string) (*domain.User, error)
	GetByUsername(ctx context.Context, username string) (*domain.User, error)
	List(ctx context.Context) ([]*domain.User, error)
	Count(ctx context.Context) (int64, error)
	CountByRole(ctx context.Context, role domain.Role) (int64, error)
	SetLastLogin(ctx context.Context, id string, at time.Time) error
	SetPasswordHash(ctx context.Context, id, hash string) error
}

// DeviceRepo stores signed-in client installations.
type DeviceRepo interface {
	Insert(ctx context.Context, d *domain.Device) error
	UpdateSeen(ctx context.Context, d *domain.Device) error
	Get(ctx context.Context, id string) (*domain.Device, error)
	GetByClientID(ctx context.Context, userID, clientDeviceID string) (*domain.Device, error)
	ListByUser(ctx context.Context, userID string) ([]*domain.Device, error)
	// Delete removes a device owned by userID, and with it the device's tokens.
	Delete(ctx context.Context, id, userID string) error
}

// TokenRepo stores hashed credentials.
type TokenRepo interface {
	Insert(ctx context.Context, t *domain.Token) error
	GetByHash(ctx context.Context, hash string) (*domain.Token, error)
	Touch(ctx context.Context, id string, at time.Time) error
	Revoke(ctx context.Context, id string, at time.Time) error
	RevokeForDevice(ctx context.Context, deviceID string, at time.Time) error
	ListByUser(ctx context.Context, userID string) ([]*domain.Token, error)
}

// ActivityRepo stores the activity log.
type ActivityRepo interface {
	Add(ctx context.Context, a *domain.Activity) error
	List(ctx context.Context, limit int) ([]*domain.Activity, error)
}

// NewID returns a new time-ordered UUIDv7 in canonical string form.
func NewID() string {
	return uuid.Must(uuid.NewV7()).String()
}

// Millis converts a time to the stored representation (Unix milliseconds, UTC).
func Millis(t time.Time) int64 { return t.UnixMilli() }

// FromMillis converts a stored timestamp back to a UTC time.
func FromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// Now returns the current time truncated to the stored precision.
func Now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
