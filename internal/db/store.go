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
	// ErrWatchlistFull is returned when adding to a watchlist that holds
	// its limit already.
	ErrWatchlistFull = errors.New("watchlist is full")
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
	Metadata() MetadataRepo
	Playback() PlaybackRepo
	Notifications() NotificationRepo
	Channels() ChannelRepo
	Manager() ManagerRepo
	Requests() RequestRepo
	Issues() IssueRepo
	Downloads() DownloadRepo
	Playlists() PlaylistRepo
	Photos() PhotoRepo
	Recommend() RecommendRepo
	Watchlist() WatchlistRepo
	Invites() InviteRepo
	OIDC() OIDCRepo
	Audio() AudioRepo
	AppPasswords() AppPasswordRepo
	BookSync() BookSyncRepo
	Imports() ImportRepo
}

// WatchlistRepo stores what people want to watch. Every call is for one
// person; entries are never read across people.
type WatchlistRepo interface {
	// List returns a person's entries, newest first.
	List(ctx context.Context, userID string) ([]*domain.WatchlistEntry, error)
	Count(ctx context.Context, userID string) (int64, error)
	// Add stores an entry (its ID is set). An entry already there is left
	// as it is; adding a library title also drops the person's waiting
	// entry for the same TMDb title. A list that holds limit entries
	// takes no new one (ErrWatchlistFull), but adding what is there
	// already succeeds. Call it inside InTx so the limit holds when
	// several adds run at once.
	Add(ctx context.Context, e *domain.WatchlistEntry, limit int) error
	// Has reports whether the person has the library title on their list.
	Has(ctx context.Context, userID, itemID string) (bool, error)
	// RemoveItem and RemoveTmdb delete the person's entry for a library
	// title or a TMDb title (waiting or arrived), and report whether
	// there was one.
	RemoveItem(ctx context.Context, userID, itemID string) (bool, error)
	RemoveTmdb(ctx context.Context, userID string, kind domain.ItemKind, tmdbID int) (bool, error)
	// Arrivals lists waiting entries whose TMDb title is now an available
	// title in some library: one person's when userID is given, else
	// everyone's. Whether the person may see it is for the caller to check.
	Arrivals(ctx context.Context, userID string) ([]domain.WatchlistArrival, error)
	// Link ties a waiting entry to the title that arrived. It reports
	// false when the entry is gone or no longer waiting; when the person
	// has the title on their list already, the waiting entry is dropped
	// (and false is reported).
	Link(ctx context.Context, entryID, itemID string, at time.Time) (bool, error)
}

// InviteRepo stores invite links and the accounts made with them.
type InviteRepo interface {
	// Insert stores an invite with its libraries (call in a transaction).
	Insert(ctx context.Context, i *domain.Invite) error
	Get(ctx context.Context, id string) (*domain.Invite, error)
	GetByHash(ctx context.Context, codeHash string) (*domain.Invite, error)
	// List returns every invite with its libraries, newest first.
	List(ctx context.Context) ([]*domain.Invite, error)
	// Use counts one use of the invite with that code hash if it is usable
	// at now and returns it (with the use counted); ErrNotFound otherwise.
	// Concurrent uses never exceed the limit.
	Use(ctx context.Context, codeHash string, now time.Time) (*domain.Invite, error)
	// Revoke withdraws an invite; ErrNotFound if it does not exist or was
	// withdrawn already.
	Revoke(ctx context.Context, id string, at time.Time) error
	// DeleteFinishedBefore removes invites that expired, were withdrawn or
	// were used up before the time, with their uses; it returns how many.
	DeleteFinishedBefore(ctx context.Context, before time.Time) (int64, error)
	AddUse(ctx context.Context, u domain.InviteUse) error
	// Uses lists the accounts made with invites (that still exist), oldest first.
	Uses(ctx context.Context) ([]domain.InviteUse, error)
	// HoldMaker reports whether a user may still grant an invite for role:
	// enabled, and the owner, or an admin for roles other than admin. In a
	// transaction it keeps the user's role from changing until the end.
	HoldMaker(ctx context.Context, userID string, role domain.Role) (bool, error)
}

// AudioRepo stores what an audio file's tags say about its sound.
type AudioRepo interface {
	// Set stores (or replaces) a file's ReplayGain and gapless details.
	Set(ctx context.Context, a *domain.FileAudio) error
	// Get returns them, or ErrNotFound when the file was never read for them.
	Get(ctx context.Context, fileID string) (*domain.FileAudio, error)
	// SetIfMissing stores them only when the file has no row yet (the
	// background fill-in, which must not undo what a scan wrote).
	SetIfMissing(ctx context.Context, a *domain.FileAudio) error
	// SetSidecar records whether a lyrics file lies beside a song.
	SetSidecar(ctx context.Context, fileID string, sidecar bool) error
	// Sidecars lists, for a library's files that have a row, whether a
	// lyrics file lies beside the song.
	Sidecars(ctx context.Context, libraryID string) (map[string]bool, error)
	// WithoutRow lists up to max probed song files that have no row.
	WithoutRow(ctx context.Context, max int) ([]*domain.MediaFile, error)
}

// AppPasswordRepo stores app passwords: per-person passwords for e-readers
// and apps, good only for the OPDS catalogue and KOReader sync.
type AppPasswordRepo interface {
	Insert(ctx context.Context, p *domain.AppPassword) error
	// ListByUser lists a person's app passwords, newest first.
	ListByUser(ctx context.Context, userID string) ([]*domain.AppPassword, error)
	CountByUser(ctx context.Context, userID string) (int64, error)
	// Touch records when and from where a password was last used.
	Touch(ctx context.Context, id string, at time.Time, ip string) error
	// Delete removes a password owned by userID.
	Delete(ctx context.Context, id, userID string) error
	// DeleteByUser removes all of a person's app passwords and says how many.
	DeleteByUser(ctx context.Context, userID string) (int64, error)
}

// ImportRepo stores imports from other media servers and the playlists they
// made, and reads the catalogue that imported titles are matched against.
type ImportRepo interface {
	InsertRun(ctx context.Context, r *domain.ImportRun) error
	GetRun(ctx context.Context, id string) (*domain.ImportRun, error)
	// ListRuns lists runs, newest first.
	ListRuns(ctx context.Context, limit int) ([]*domain.ImportRun, error)
	// UpdateRun stores everything but the kind, maker and creation time.
	UpdateRun(ctx context.Context, r *domain.ImportRun) error
	DeleteRun(ctx context.Context, id string) error
	// Link returns the playlist an import from a source made for a person
	// from a source playlist; ErrNotFound when there is none (or the person
	// deleted it).
	Link(ctx context.Context, sourceKey, sourcePlaylist, userID string) (string, error)
	SetLink(ctx context.Context, l *domain.ImportLink) error
	CountLinks(ctx context.Context, sourceKey string) (int64, error)
	// SetJob stores the job of a run that still waits for it (a run whose
	// job already ended is left as it is).
	SetJob(ctx context.Context, id, jobID string) error
	// BusyRuns lists the runs being previewed or applied.
	BusyRuns(ctx context.Context) ([]*domain.ImportRun, error)
	// WriteUserData stores merged watch state if the person's row is still
	// as seen (seen nil: there was none); false when it changed meanwhile.
	WriteUserData(ctx context.Context, next, seen *domain.UserItemData) (bool, error)
	// AddRating gives a thumb where the person has none; false when they have one.
	AddRating(ctx context.Context, userID, itemID string, rating int, at time.Time) (bool, error)
	// Catalog reads every movie, show, episode and song with its ids on
	// other sites and its files.
	Catalog(ctx context.Context) (*domain.ImportCatalog, error)
}

// BookSyncRepo stores KOReader's document ids of book files and the places
// KOReader reports.
type BookSyncRepo interface {
	// LibraryDigests lists the document ids recorded for a library's files.
	LibraryDigests(ctx context.Context, libraryID string) ([]domain.BookDigest, error)
	SetDigest(ctx context.Context, d domain.BookDigest) error
	// FilesByDigest lists the present files with a document id, oldest first.
	FilesByDigest(ctx context.Context, digest string) ([]string, error)
	GetProgress(ctx context.Context, userID, document string) (*domain.KOSyncProgress, error)
	SetProgress(ctx context.Context, p *domain.KOSyncProgress) error
	CountProgress(ctx context.Context, userID string) (int64, error)
	// LockProgress holds back other changes to a person's places until the
	// transaction it is called in ends (InTx; outside one it does nothing).
	LockProgress(ctx context.Context, userID string) error
}

// RecommendRepo feeds personal recommendations: bulk reads of the catalogue
// and of watch state, and what people said they are not interested in.
type RecommendRepo interface {
	// Catalog lists every available movie and show with its genres,
	// keywords, studios, networks, countries, main credits and collections.
	Catalog(ctx context.Context) (*domain.RecCatalog, error)
	// Watching lists watch state of movies, shows and episodes that were
	// played, started or marked favourite: one user's, or everyone's when
	// userID is empty.
	Watching(ctx context.Context, userID string) ([]domain.WatchRow, error)
	// SetFeedback stores a person's feedback on a title, replacing any.
	SetFeedback(ctx context.Context, userID, itemID, feedback string, at time.Time) error
	DeleteFeedback(ctx context.Context, userID, itemID string) error
	// Feedback lists a person's feedback, newest first.
	Feedback(ctx context.Context, userID string) ([]domain.ItemFeedback, error)
	// SetRating stores a person's thumbs on a title (-1 or 1); 0 removes it.
	SetRating(ctx context.Context, userID, itemID string, rating int, at time.Time) error
	// Rating returns a person's rating of a title, 0 when none.
	Rating(ctx context.Context, userID, itemID string) (int, error)
	// Ratings lists one person's ratings (of every kind), or, when userID is
	// empty, everyone's ratings of movies and shows.
	Ratings(ctx context.Context, userID string) ([]domain.ItemRating, error)
}

// DownloadRepo stores copies made for watching offline.
type DownloadRepo interface {
	Insert(ctx context.Context, d *domain.Download) error
	Get(ctx context.Context, id string) (*domain.Download, error)
	ListByUser(ctx context.Context, userID string) ([]*domain.Download, error)
	InState(ctx context.Context, state string) ([]*domain.Download, error)
	// SetState stores state, progress, size, error and the finish and expiry times.
	SetState(ctx context.Context, d *domain.Download) error
	SetProgress(ctx context.Context, id string, progress float64) error
	Delete(ctx context.Context, id string) error
	// Expired lists ready copies whose time is up.
	Expired(ctx context.Context, now time.Time) ([]*domain.Download, error)
	// CountActive counts a user's copies that are waiting, being made or ready.
	CountActive(ctx context.Context, userID string) (int64, error)
}

// PhotoRepo stores what photos say about themselves.
type PhotoRepo interface {
	Upsert(ctx context.Context, p *domain.PhotoInfo) error
	Get(ctx context.Context, itemID string) (*domain.PhotoInfo, error)
	// Places lists where a library's photos the user may see were taken.
	Places(ctx context.Context, userID, libraryID string) ([]domain.PlaceCount, error)
	// Months counts a library's photos and videos the user may see by month.
	Months(ctx context.Context, userID, libraryID string) ([]domain.MonthCount, error)
}

// PlaylistRepo stores people's playlists.
type PlaylistRepo interface {
	Insert(ctx context.Context, p *domain.Playlist) error
	Get(ctx context.Context, id string) (*domain.Playlist, error)
	ListByUser(ctx context.Context, userID string) ([]*domain.Playlist, error)
	Rename(ctx context.Context, id, name string, now time.Time) error
	Delete(ctx context.Context, id string) error
	Entries(ctx context.Context, playlistID string) ([]*domain.PlaylistEntry, error)
	CountEntries(ctx context.Context, playlistID string) (int64, error)
	// AddEntries appends items in the order given and returns the new entries.
	AddEntries(ctx context.Context, playlistID string, itemIDs []string, now time.Time) ([]*domain.PlaylistEntry, error)
	RemoveEntry(ctx context.Context, playlistID, entryID string, now time.Time) error
	// SetOrder numbers the entries in the order given (every entry, once).
	SetOrder(ctx context.Context, playlistID string, entryIDs []string, now time.Time) error
	// SetRules replaces a smart playlist's rules (checked first).
	SetRules(ctx context.Context, id string, rules domain.SmartRules, now time.Time) error
	// Smart runs rules for a person: the songs they pick among those the
	// person may see, in the rules' order, at most domain.MaxSmartResults.
	// Played, favourite and play count are the person's own.
	Smart(ctx context.Context, userID string, rules domain.SmartRules, now time.Time) ([]domain.SmartHit, error)
}

// RequestRepo stores requests, the servers they are sent to, per-user rules
// and what each hand-over did.
type RequestRepo interface {
	InsertTarget(ctx context.Context, t *domain.FulfilTarget) error
	// UpdateTarget stores everything but the kind. A default target makes
	// the others of its kind and quality non-default.
	UpdateTarget(ctx context.Context, t *domain.FulfilTarget) error
	DeleteTarget(ctx context.Context, id string) error
	GetTarget(ctx context.Context, id string) (*domain.FulfilTarget, error)
	Targets(ctx context.Context) ([]*domain.FulfilTarget, error)

	// Insert stores a request with its seasons (call in a transaction).
	Insert(ctx context.Context, r *domain.Request) error
	// Get and List return requests with their seasons and requester's name.
	Get(ctx context.Context, id string) (*domain.Request, error)
	List(ctx context.Context, f domain.RequestFilter) ([]*domain.Request, error)
	Count(ctx context.Context, f domain.RequestFilter) (int64, error)
	// SetStatus changes the status and, when given, the linked item and the
	// time the title became available.
	SetStatus(ctx context.Context, id, status, itemID string, availableAt *time.Time) error
	// Decide stores status, who decided and when, the decline reason, the
	// target and its options, and the 4K flag.
	Decide(ctx context.Context, r *domain.Request) error
	SetExternalIDs(ctx context.Context, id string, tvdbID *int, imdbID string) error
	SetSeasonStatus(ctx context.Context, id string, season int, status string) error
	Delete(ctx context.Context, id string) error
	// CountMoviesSince counts a user's movie requests from since on, and
	// CountSeasonsSince the seasons they asked for; declined ones are left out.
	CountMoviesSince(ctx context.Context, userID string, since time.Time) (int64, error)
	CountSeasonsSince(ctx context.Context, userID string, since time.Time) (int64, error)

	AddFulfilment(ctx context.Context, f *domain.Fulfilment) error
	UpdateFulfilment(ctx context.Context, f *domain.Fulfilment) error
	Fulfilments(ctx context.Context, requestID string) ([]*domain.Fulfilment, error)

	// Rules returns a user's exceptions; ErrNotFound when there are none.
	Rules(ctx context.Context, userID string) (*domain.RequestRules, error)
	// SetRules stores them; rules with every field nil are removed.
	SetRules(ctx context.Context, r *domain.RequestRules) error

	// FindInLibrary lists catalogue items of kind with a provider id, in
	// every library, available ones first.
	FindInLibrary(ctx context.Context, kind domain.ItemKind, provider, id string) ([]domain.LibraryMatch, error)
}

// IssueRepo stores problems users report and the replies to them.
type IssueRepo interface {
	Insert(ctx context.Context, i *domain.Issue) error
	Get(ctx context.Context, id string) (*domain.Issue, error)
	List(ctx context.Context, f domain.IssueFilter) ([]*domain.Issue, error)
	SetStatus(ctx context.Context, id, status, by string, at *time.Time) error
	Touch(ctx context.Context, id string, at time.Time) error
	Delete(ctx context.Context, id string) error
	AddComment(ctx context.Context, c *domain.IssueComment) error
	Comments(ctx context.Context, issueID string) ([]*domain.IssueComment, error)
}

// ManagerRepo stores operation batches and their journal.
type ManagerRepo interface {
	// CreateBatch stores a planned batch with its steps (call in a transaction).
	CreateBatch(ctx context.Context, b *domain.Batch, ops []*domain.FileOp) error
	GetBatch(ctx context.Context, id string) (*domain.Batch, error)
	Batches(ctx context.Context, libraryID string, limit int) ([]*domain.Batch, error)
	BatchesInState(ctx context.Context, state string) ([]*domain.Batch, error)
	SetBatchState(ctx context.Context, id, state, errMsg string, finished *time.Time) error
	// DeleteBatch removes a batch that was planned but never applied.
	DeleteBatch(ctx context.Context, id string) error
	Ops(ctx context.Context, batchID string) ([]*domain.FileOp, error)
	SetOpState(ctx context.Context, op *domain.FileOp) error
	// Repoint makes the catalogue follow a moved file: media files,
	// external subtitles and local artwork recorded at src now point at dst.
	Repoint(ctx context.Context, src, dst string) error
	// TopItems lists every movie and show of a library, available or not.
	TopItems(ctx context.Context, libraryID string) ([]string, error)
	// MultiVersionItems lists the movies and episodes with more than one
	// version on disk.
	MultiVersionItems(ctx context.Context) ([]string, error)
	// SharedTitles lists movies and shows that share a provider id
	// ("tmdb:603") or, across libraries, a name ("movie:alien:1979") with
	// another of the same kind: key → item ids.
	SharedTitles(ctx context.Context) (map[string][]string, error)
}

// MetadataRepo stores descriptive metadata, people, tags, collections and
// images, and answers searches.
type MetadataRepo interface {
	// UpdateItem stores every descriptive field, the lock list, match state,
	// search text and refresh time.
	UpdateItem(ctx context.Context, it *domain.Item) error
	SetSearchText(ctx context.Context, itemID, text string) error
	// SetTranslations replaces an item's translations (call inside InTx).
	SetTranslations(ctx context.Context, itemID string, ts []domain.Translation) error
	// Translations returns the translations of the given items, by item id.
	Translations(ctx context.Context, itemIDs []string) (map[string][]domain.Translation, error)
	// SetTagTranslations replaces one language's names for tags of a kind:
	// names maps a tag's name (as stored) to its name in that language. Tags
	// that do not exist are skipped. Call inside InTx.
	SetTagTranslations(ctx context.Context, kind, language string, names map[string]string) error
	// TagTranslations returns the tags of a kind in other languages:
	// tag name → language → name.
	TagTranslations(ctx context.Context, kind string) (map[string]map[string]string, error)
	ItemsMissingSearchText(ctx context.Context, limit int) ([]*domain.Item, error)
	// ItemsNeedingRefresh lists movies and shows never refreshed or refreshed before.
	ItemsNeedingRefresh(ctx context.Context, libraryID string, before time.Time, limit int) ([]string, error)
	Children(ctx context.Context, parentID string) ([]*domain.Item, error)
	ShowEpisodes(ctx context.Context, showID string) ([]*domain.Item, error)

	// SetExternalIDs replaces an item's ids (provider → id).
	SetExternalIDs(ctx context.Context, itemID string, ids map[string]string) error
	ExternalIDs(ctx context.Context, itemID string) (map[string]string, error)
	// FindByExternalID finds another item of the same kind in the library with the id.
	FindByExternalID(ctx context.Context, libraryID string, kind domain.ItemKind, provider, id, excludeItemID string) (string, error)

	// UpsertPerson finds a person by TMDb id (or, without one, by name) and
	// creates or updates them. The returned person has its id set.
	UpsertPerson(ctx context.Context, p *domain.Person) (*domain.Person, error)
	GetPerson(ctx context.Context, id string) (*domain.Person, error)
	SetItemCredits(ctx context.Context, itemID string, credits []domain.Credit) error
	ItemCredits(ctx context.Context, itemID string) ([]domain.Credit, error)
	DeleteOrphanPeople(ctx context.Context) (int64, error)
	// SearchPeople finds people credited in something the user may see.
	SearchPeople(ctx context.Context, userID, query string, limit int) ([]domain.PersonHit, error)
	PersonCards(ctx context.Context, userID, personID string) ([]*domain.ItemCard, error)

	SetItemTags(ctx context.Context, itemID, kind string, names []string) error
	ItemTags(ctx context.Context, itemID string) ([]domain.Tag, error)
	LibraryGenres(ctx context.Context, userID, libraryID string) ([]domain.GenreCount, error)
	// LibraryPeople lists people credited in one role (author, narrator) in
	// titles of a library the user may see.
	LibraryPeople(ctx context.Context, userID, libraryID, role string) ([]domain.PersonHit, error)
	// LibraryCollections lists a library's collections with titles the user may see.
	LibraryCollections(ctx context.Context, userID, libraryID string) ([]domain.CollectionCount, error)
	// ItemsMissingContentAge lists rated items whose age is not worked out yet.
	ItemsMissingContentAge(ctx context.Context, after string, limit int) ([]*domain.Item, error)
	SetContentAge(ctx context.Context, itemID string, age *int) error

	// UpsertCollection finds a collection by library and TMDb id, creating or updating it.
	UpsertCollection(ctx context.Context, c *domain.Collection) (*domain.Collection, error)
	GetCollection(ctx context.Context, id string) (*domain.Collection, error)
	SetItemCollections(ctx context.Context, itemID string, collectionIDs []string) error
	ItemCollections(ctx context.Context, itemID string) ([]*domain.Collection, error)
	CollectionCards(ctx context.Context, userID, collectionID string) ([]*domain.ItemCard, error)
	DeleteEmptyCollections(ctx context.Context) (int64, error)

	// ReplaceItemImages swaps the images one provider supplied for an item.
	ReplaceItemImages(ctx context.Context, itemID, provider string, images []*domain.Image) error
	ReplacePersonImages(ctx context.Context, personID string, images []*domain.Image) error
	ReplaceCollectionImages(ctx context.Context, collectionID string, images []*domain.Image) error
	GetImage(ctx context.Context, id string) (*domain.Image, error)
	ItemImages(ctx context.Context, itemID string) ([]*domain.Image, error)
	PersonImages(ctx context.Context, personID string) ([]*domain.Image, error)
	CollectionImages(ctx context.Context, collectionID string) ([]*domain.Image, error)
	// SelectImage makes imageID the chosen image of its kind for the item.
	SelectImage(ctx context.Context, itemID, kind, imageID string) error
	SetImagePath(ctx context.Context, id, path string) error
	// MoveVersions gives every version of one item to another (merging duplicates).
	MoveVersions(ctx context.Context, fromItemID, toItemID string) error

	// SetRatings replaces an item's scores from other sites.
	SetRatings(ctx context.Context, itemID string, ratings []domain.Rating) error
	Ratings(ctx context.Context, itemID string) ([]domain.Rating, error)

	// Search finds available movies, shows and episodes whose title words
	// start with every word of query, best matches first.
	Search(ctx context.Context, userID, query string, limit int) ([]*domain.ItemCard, error)
	// SearchLibrary is Search within one library's own titles (movies,
	// shows, books …; no episodes or tracks), for its search box.
	SearchLibrary(ctx context.Context, userID, libraryID, query string, limit int) ([]*domain.ItemCard, error)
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
	SortTitle  = "title"
	SortAdded  = "added"
	SortYear   = "year"
	SortRating = "rating"
)

// ItemRepo stores the catalogue.
type ItemRepo interface {
	// SetExtra replaces an item's extra JSON (music: the track's artists).
	SetExtra(ctx context.Context, id, extra string, now time.Time) error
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

	TopCards(ctx context.Context, userID, libraryID, sort, genre string, limit, offset int) ([]*domain.ItemCard, error)
	CountTop(ctx context.Context, userID, libraryID, genre string) (int64, error)
	// TopCardsOfKind and CountTopOfKind narrow a mixed library (anime,
	// documentaries) to movies or shows; an empty kind lists both.
	TopCardsOfKind(ctx context.Context, userID, libraryID string, kind domain.ItemKind, sort, genre string, limit, offset int) ([]*domain.ItemCard, error)
	CountTopOfKind(ctx context.Context, userID, libraryID string, kind domain.ItemKind, genre string) (int64, error)
	ChildCards(ctx context.Context, userID, parentID string) ([]*domain.ItemCard, error)
	// ContinueWatching lists started movies and episodes, newest first,
	// leaving out titles the person hid.
	ContinueWatching(ctx context.Context, userID string, limit int) ([]*domain.ItemCard, error)
	// NextUp lists, for shows the person watched since the given time, the
	// first unwatched episode after the last one they watched, newest
	// activity first (the card's LastPlayedAt is the show's). Shows that
	// are hidden, or whose last episode is still in progress, are left out.
	NextUp(ctx context.Context, userID string, since time.Time, limit int) ([]*domain.ItemCard, error)
	RecentlyAdded(ctx context.Context, userID string, limit int) ([]*domain.ItemCard, error)
	// Visible reports whether the user may see the item (library access and
	// age limit; admins see everything).
	Visible(ctx context.Context, userID, itemID string) (bool, error)
	// ViewersOf lists enabled users who may see the item.
	ViewersOf(ctx context.Context, itemID string) ([]string, error)
	// AddedSince lists movies and episodes of a library added from since on.
	AddedSince(ctx context.Context, libraryID string, since time.Time) ([]*domain.NewItem, error)
	// Query lists the ids of available items the user may see that match q,
	// in q's order, with the number of matches without the limit.
	Query(ctx context.Context, q domain.ItemQuery) ([]string, int64, error)
	// Cards returns the cards of available items the user may see, in the
	// order of ids (others are left out).
	Cards(ctx context.Context, userID string, ids []string) ([]*domain.ItemCard, error)
	// Summaries returns the header details of the items among ids the user may
	// see, in the order of ids: three queries however many ids there are.
	Summaries(ctx context.Context, userID string, ids []string) ([]*domain.ItemSummary, error)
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
	// SetHidden hides a movie or show from the person's Continue Watching
	// and Next Up (their progress stays), or shows it again.
	SetHidden(ctx context.Context, userID, itemID string, hidden bool, at time.Time) error
	// Hidden reports whether the person hid the movie or show.
	Hidden(ctx context.Context, userID, itemID string) (bool, error)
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
	// UpdateIf is Update, but only while the stored role and disabled flag
	// still equal oldRole and oldDisabled (what the change was authorized
	// against); otherwise it returns ErrConflict.
	UpdateIf(ctx context.Context, u *domain.User, oldRole domain.Role, oldDisabled bool) error
	// SetLastLoginIfCredential stamps a sign-in only while the password hash
	// is unchanged and the account enabled; it reports whether it did.
	SetLastLoginIfCredential(ctx context.Context, id string, at time.Time, passwordHash string) (bool, error)
	// Two-factor sign-in.
	GetTOTP(ctx context.Context, userID string) (*domain.TOTP, error)
	SaveTOTP(ctx context.Context, t *domain.TOTP) error
	// UseTOTPStep records a code's time step, refusing one not newer than
	// the last used (false).
	UseTOTPStep(ctx context.Context, userID string, step int64) (bool, error)
	// UseTOTPRecovery replaces the recovery list if it still equals old.
	UseTOTPRecovery(ctx context.Context, userID, old, updated string) (bool, error)
	DeleteTOTP(ctx context.Context, userID string) error
	ListTOTPUsers(ctx context.Context) ([]string, error)
	// Rights returns what was decided for a person beyond their role;
	// ErrNotFound when nothing was.
	Rights(ctx context.Context, userID string) (*domain.UserRights, error)
	// SetRights stores them; rights that change nothing are removed.
	SetRights(ctx context.Context, r *domain.UserRights) error
	// Update stores display name, role, disabled flag and viewing limits.
	Update(ctx context.Context, u *domain.User) error
	SetPrefs(ctx context.Context, id, prefs string) error
	// SetDisplayName changes only the display name.
	SetDisplayName(ctx context.Context, id, name string) error
	// SetMaxQuality changes only the streaming quality ceilings (home network, outside).
	SetMaxQuality(ctx context.Context, id, home, away string) error
	// SetLanguage changes only the user's language.
	SetLanguage(ctx context.Context, id, language string) error
	// Languages lists the languages enabled users have chosen.
	Languages(ctx context.Context) ([]string, error)
	Delete(ctx context.Context, id string) error
	// SetLibraries replaces the libraries granted to a user.
	SetLibraries(ctx context.Context, userID string, libraryIDs []string) error
	Libraries(ctx context.Context, userID string) ([]string, error)
	// LibraryVisible reports whether the user may see a library.
	LibraryVisible(ctx context.Context, userID, libraryID string) (bool, error)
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
	RevokeForUser(ctx context.Context, userID string, at time.Time) error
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

// PlaybackRepo stores markers, trickplay records and play history.
type PlaybackRepo interface {
	// SetMarker stores a marker; a manual marker is only replaced by another manual one.
	SetMarker(ctx context.Context, m *domain.Marker) error
	DeleteMarkers(ctx context.Context, versionID, source string) error
	DeleteMarker(ctx context.Context, versionID, kind string) error
	Markers(ctx context.Context, versionID string) ([]*domain.Marker, error)
	// SetSegmentAnalysis records an analysis of a version, replacing any.
	SetSegmentAnalysis(ctx context.Context, a *domain.SegmentAnalysis) error
	// SegmentAnalysis returns ErrNotFound for a version not analysed yet.
	SegmentAnalysis(ctx context.Context, versionID string) (*domain.SegmentAnalysis, error)
	CountSegmentAnalyses(ctx context.Context) (int64, error)

	SetTrickplay(ctx context.Context, t *domain.Trickplay) error
	Trickplay(ctx context.Context, versionID string) ([]*domain.Trickplay, error)
	DeleteTrickplay(ctx context.Context, versionID string) error
	VersionsWithoutTrickplay(ctx context.Context, limit int) ([]string, error)

	StartPlay(ctx context.Context, p *domain.Play) error
	// StopPlay closes one of the user's open plays; others are left alone.
	StopPlay(ctx context.Context, id, userID string, at time.Time, endPositionMs *int64, backend string) error
	RecentPlays(ctx context.Context, limit int) ([]*domain.Play, error)
	PlaysByUser(ctx context.Context, userID string, limit int) ([]*domain.Play, error)
	PlaysSince(ctx context.Context, since time.Time) ([]*domain.Play, error)
}

// ChannelRepo stores the outgoing notification channels and each person's
// choices about them.
type ChannelRepo interface {
	List(ctx context.Context) ([]*domain.NotifyChannel, error)
	Get(ctx context.Context, id string) (*domain.NotifyChannel, error)
	Insert(ctx context.Context, c *domain.NotifyChannel) error
	Update(ctx context.Context, c *domain.NotifyChannel) error
	// SetStatus records how the last send went ("ok", or an error without secrets).
	SetStatus(ctx context.Context, id, status string, at time.Time) error
	Delete(ctx context.Context, id string) error
	// Prefs returns ErrNotFound for a person who has not chosen anything.
	Prefs(ctx context.Context, userID string) (*domain.NotifyPrefs, error)
	SavePrefs(ctx context.Context, p *domain.NotifyPrefs) error
	// PlayingSince lists people watching now: a progress report at or after
	// since, and a play that has not ended (started at or after playsSince).
	PlayingSince(ctx context.Context, since, playsSince time.Time) ([]string, error)
}

// NotificationRepo stores messages for users.
type NotificationRepo interface {
	Add(ctx context.Context, n *domain.Notification) error
	List(ctx context.Context, userID string, limit int) ([]*domain.Notification, error)
	Unread(ctx context.Context, userID string) (int64, error)
	MarkAllRead(ctx context.Context, userID string, at time.Time) error
	DeleteBefore(ctx context.Context, before time.Time) (int64, error)
}
