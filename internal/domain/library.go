package domain

import "time"

// LibraryKind is what a library contains.
type LibraryKind string

const (
	LibraryMovies LibraryKind = "movie"
	LibraryShows  LibraryKind = "show"
	LibraryMusic  LibraryKind = "music"
	LibraryBooks  LibraryKind = "book"
	LibraryPhotos LibraryKind = "photo"
	// Anime and documentary libraries hold movies and shows together
	// ("mixed"): a file is an episode when its name says so, else a movie.
	LibraryAnime         LibraryKind = "anime"
	LibraryDocumentaries LibraryKind = "documentary"
)

// Valid reports whether k is a supported library kind.
func (k LibraryKind) Valid() bool {
	switch k {
	case LibraryMovies, LibraryShows, LibraryMusic, LibraryBooks, LibraryPhotos, LibraryAnime, LibraryDocumentaries:
		return true
	}
	return false
}

// Mixed reports whether a library holds movies and shows together.
func (k LibraryKind) Mixed() bool { return k == LibraryAnime || k == LibraryDocumentaries }

// HasShows reports whether a library can hold shows.
func (k LibraryKind) HasShows() bool { return k == LibraryShows || k.Mixed() }

// Library is a set of folders scanned as one collection.
type Library struct {
	ID         string
	Name       string
	Kind       LibraryKind
	WriteMode  string // readonly or managed
	Settings   string // JSON object
	SortOrder  int
	CreatedAt  time.Time
	UpdatedAt  time.Time
	LastScanAt *time.Time
	Paths      []string
}

// LibraryPath is one root folder of a library.
type LibraryPath struct {
	ID        string
	LibraryID string
	Path      string
}

// LibraryCounts summarises a library's contents.
type LibraryCounts struct {
	Movies       int64
	Shows        int64
	Photos       int64
	HomeVideos   int64
	Episodes     int64
	Artists      int64
	Albums       int64
	Tracks       int64
	Files        int64
	MissingFiles int64
}

// ItemKind is the type of a catalogue item.
type ItemKind string

const (
	ItemMovie   ItemKind = "movie"
	ItemShow    ItemKind = "show"
	ItemSeason  ItemKind = "season"
	ItemEpisode ItemKind = "episode"
	// Music: an artist's children are albums, an album's are tracks.
	ItemArtist ItemKind = "artist"
	ItemAlbum  ItemKind = "album"
	ItemTrack  ItemKind = "track"
	// Books: a book has one version per format (EPUB, PDF, comic archive);
	// an audiobook one version whose files are its parts, in order.
	ItemAudiobook ItemKind = "audiobook"
	ItemBook      ItemKind = "book"
	// Photos: folders are photo albums (which may hold albums), and hold
	// photos and home videos.
	ItemPhotoAlbum ItemKind = "photoalbum"
	ItemPhoto      ItemKind = "photo"
	ItemHomeVideo  ItemKind = "homevideo"
)

// Playable reports whether items of this kind are videos with media files.
func (k ItemKind) Playable() bool { return k == ItemMovie || k == ItemEpisode || k == ItemHomeVideo }

// Music reports whether the kind belongs to a music library.
func (k ItemKind) Music() bool { return k == ItemArtist || k == ItemAlbum || k == ItemTrack }

// HasFiles reports whether items of this kind have media files.
func (k ItemKind) HasFiles() bool {
	return k.Playable() || k == ItemTrack || k.Book() || k == ItemPhoto
}

// Photo reports whether the kind belongs to a photo library.
func (k ItemKind) Photo() bool { return k == ItemPhotoAlbum || k == ItemPhoto || k == ItemHomeVideo }

// Book reports whether the kind belongs to a book library.
func (k ItemKind) Book() bool { return k == ItemAudiobook || k == ItemBook }

// Item is a movie, show, season or episode.
type Item struct {
	ID                string
	LibraryID         string
	Kind              ItemKind
	ParentID          string // season → show, episode → season
	ShowID            string // seasons and episodes
	GroupKey          string // identity across scans
	Title             string
	SortTitle         string
	OriginalTitle     string
	IndexNumber       *int // episode or season number
	IndexNumberEnd    *int // last episode of a multi-episode file
	ParentIndexNumber *int // season number of an episode
	Year              *int
	PremiereDate      string // YYYY-MM-DD or empty
	RuntimeMs         *int64
	Overview          string
	Extra             string // JSON object
	LockedFields      string // JSON array of field names a user edited
	MatchState        string
	Available         bool // at least one file present
	AddedAt           time.Time
	UpdatedAt         time.Time

	Tagline             string
	ContentRating       string
	CommunityRating     *float64 // 0-10
	Status              string   // shows: Returning Series, Ended …
	OriginalLanguage    string
	MetadataRefreshedAt *time.Time
	SearchText          string // maintained by the server
	ContentAge          *int   // minimum age from ContentRating; nil when unrated
}

// ItemSummary is what a title's header shows besides the item itself: its logo
// (a season's or episode's falls back to its show's), genres and outside scores.
type ItemSummary struct {
	Item    *Item
	LogoID  string
	Genres  []string
	Ratings []Rating
}

// ItemCard is an item as shown in lists, with the viewer's watch state.
type ItemCard struct {
	ID                string
	Kind              ItemKind
	Title             string
	SortTitle         string
	Year              *int
	IndexNumber       *int
	ParentIndexNumber *int
	RuntimeMs         *int64
	AddedAt           time.Time
	ShowID            string
	ShowTitle         string
	Played            bool
	PositionMs        int64
	EpisodeCount      int64 // shows and seasons
	UnplayedCount     int64 // shows and seasons
	LastPlayedAt      *time.Time
	PosterID          string // image id; falls back to the season's or show's poster
	BackdropID        string // image id; backdrop or episode still, else the show's
}

// Version is one edition or quality of an item (theatrical cut, 4K remux).
type Version struct {
	ID         string
	ItemID     string
	VersionKey string
	Edition    string
	Label      string
	Container  string
	DurationMs *int64
	Bitrate    *int64
	Width      *int
	Height     *int
	VideoCodec string
	AudioCodec string
	HDRFormat  string
	CreatedAt  time.Time
}

// MediaFile is one file on disk. A version has several when split into parts.
type MediaFile struct {
	ID           string
	VersionID    string
	LibraryID    string
	PartIndex    int
	Path         string
	Size         int64
	Mtime        time.Time
	ContentHash  string
	Container    string
	DurationMs   *int64
	Bitrate      *int64
	Probe        string // ffprobe JSON
	ProbeError   string
	ProbedAt     *time.Time
	MissingSince *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Stream is one video, audio or subtitle track of a file, or an external
// subtitle file next to it.
type Stream struct {
	ID             string
	FileID         string
	Index          int
	Kind           string // video, audio, subtitle, attachment, data
	Codec          string
	Profile        string
	Level          *int
	Language       string
	Title          string
	Default        bool
	Forced         bool
	External       bool
	ExternalPath   string
	Width          *int
	Height         *int
	FrameRate      *float64
	PixFmt         string
	BitDepth       *int
	ColorTransfer  string
	ColorPrimaries string
	HDRFormat      string
	DVProfile      *int
	Channels       *int
	ChannelLayout  string
	SampleRate     *int
	Bitrate        *int64
}

// Chapter is a chapter marker in a file.
type Chapter struct {
	ID      string
	FileID  string
	Index   int
	StartMs int64
	EndMs   int64
	Title   string
}

// UserItemData is one user's watch state for one item.
type UserItemData struct {
	UserID       string
	ItemID       string
	Played       bool
	PlayCount    int
	PositionMs   int64
	LastPlayedAt *time.Time
	Favorite     bool
	UpdatedAt    time.Time
	// Locator is where a reader is in a book (JSON), "" for other items.
	Locator string
}

// Item query sort orders (besides the browse sorts in db).
const (
	QuerySortTitle    = "title"
	QuerySortAdded    = "added"
	QuerySortYear     = "year"
	QuerySortPremiere = "premiere"
	QuerySortRating   = "rating"
	QuerySortPlayed   = "played"
	QuerySortRandom   = "random"
	QuerySortIndex    = "index" // season, then episode number
)

// ItemQuery finds available items a user may see, for clients that browse
// with many filters (the Jellyfin-compatible API).
type ItemQuery struct {
	UserID     string
	LibraryIDs []string // within these libraries; empty: every library
	// ParentID lists a show's seasons or a season's episodes; with
	// Recursive, a show's episodes too.
	ParentID  string
	Recursive bool
	TopLevel  bool // only movies and shows (a library's own items)
	Kinds     []ItemKind
	IDs       []string
	Genre     string // folded name
	PersonID  string
	Favorite  *bool
	Played    *bool
	Resumable bool // started, not finished, and not hidden from Continue Watching
	Years     []int
	// NameStartsWith matches the start of the sort title (folded, lower case).
	NameStartsWith string
	// Photos: where they were taken, and in which month (YYYY-MM).
	Country string
	Region  string
	City    string
	Month   string
	Sort    string
	Desc    bool
	Limit   int // 0: no limit
	Offset  int
}
