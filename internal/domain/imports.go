package domain

import "time"

// Sources an import reads from.
const (
	ImportJellyfin = "jellyfin"
	ImportEmby     = "emby"
	ImportPlex     = "plex"
)

// States of an import run.
const (
	ImportPreviewing = "previewing"
	ImportPreviewed  = "previewed"
	ImportApplying   = "applying"
	ImportApplied    = "applied"
	ImportFailed     = "failed"
)

// ImportRun is one import of watch state from another media server: its
// settings (never the source's API key), state and report.
type ImportRun struct {
	ID         string
	SourceKind string
	// SourceKey names the source server (its own id where it has one), so
	// later runs against it find the playlists earlier runs made.
	SourceKey string
	Label     string // the host or the database file's name, for display
	Settings  string // JSON, without secrets
	State     string
	Report    string // JSON; "" until the first preview has run
	Error     string
	JobID     string
	CreatedBy string // "" once that account is gone
	CreatedAt time.Time
	UpdatedAt time.Time
	// FinishedAt is when the last preview or apply ended.
	FinishedAt *time.Time
}

// ImportLink is the playlist an import made for a person from a source
// playlist.
type ImportLink struct {
	SourceKey      string
	SourcePlaylist string
	UserID         string
	PlaylistID     string
	UpdatedAt      time.Time
}

// ImportCatalog is what imported titles are matched against: every movie,
// show, episode and song, their ids on other sites and their files.
type ImportCatalog struct {
	Items       []ImportCatalogItem
	ExternalIDs []ImportExternalID
	Paths       []ImportPath
}

// ImportCatalogItem is one title of the catalogue as matching sees it.
type ImportCatalogItem struct {
	ID            string
	Kind          ItemKind
	Title         string
	OriginalTitle string
	Year          *int
	ShowID        string // episodes
	Season        *int   // episodes: parent index number
	Episode       *int   // episodes: index number
	EpisodeEnd    *int   // episodes: last number of a file with several
	RuntimeMs     *int64 // nil when not known
}

// ImportExternalID is a title's id on another site (tmdb, imdb, tvdb, musicbrainz).
type ImportExternalID struct {
	ItemID   string
	Provider string
	Value    string
}

// ImportPath is a file of a title.
type ImportPath struct {
	ItemID string
	Path   string
}
