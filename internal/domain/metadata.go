package domain

import "time"

// Metadata providers and external id namespaces.
const (
	ProviderTMDb    = "tmdb"
	ProviderIMDb    = "imdb"
	ProviderTVDB    = "tvdb"
	ProviderNFO     = "nfo"     // Kodi-style .nfo files next to the media
	ProviderLocal   = "local"   // artwork files next to the media
	ProviderOMDb    = "omdb"    // ratings from IMDb, Rotten Tomatoes and Metacritic
	ProviderFanart  = "fanart"  // fanart.tv artwork: logos, banners, landscapes
	ProviderAniList = "anilist" // anime details and artwork from AniList
	// Music. MusicBrainz ids come from file tags or a lookup; album art from
	// the Cover Art Archive; embedded art from the audio files themselves.
	ProviderMusicBrainz         = "musicbrainz"          // recording (track) or artist id
	ProviderMusicBrainzAlbum    = "musicbrainz_album"    // release id
	ProviderMusicBrainzGroup    = "musicbrainz_group"    // release group id
	ProviderMusicBrainzAlbumArt = "musicbrainz_albumart" // album artist id
	ProviderCoverArt            = "coverart"             // Cover Art Archive images
	ProviderEmbedded            = "embedded"             // cover art inside an audio file or book
	ProviderISBN                = "isbn"                 // books
)

// Match states.
const (
	MatchUnmatched = "unmatched"
	MatchMatched   = "matched" // found automatically
	MatchManual    = "manual"  // chosen by an admin; never changed automatically
)

// Fields a user can edit and lock against provider refreshes.
const (
	FieldTitle         = "title"
	FieldSortTitle     = "sortTitle"
	FieldOriginalTitle = "originalTitle"
	FieldYear          = "year"
	FieldOverview      = "overview"
	FieldTagline       = "tagline"
	FieldContentRating = "contentRating"
	FieldPremiereDate  = "premiereDate"
	FieldGenres        = "genres"
)

// EditableFields lists every lockable field.
var EditableFields = []string{
	FieldTitle, FieldSortTitle, FieldOriginalTitle, FieldYear, FieldOverview, FieldTagline,
	FieldContentRating, FieldPremiereDate, FieldGenres,
}

// Person is a cast or crew member.
type Person struct {
	ID        string
	Name      string
	TmdbID    string // empty when unknown
	ImdbID    string
	Birthday  string
	Biography string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Credit is one person's part in an item.
type Credit struct {
	PersonID  string
	Name      string
	Role      string // actor, director, writer, producer, creator, composer, guest
	Character string
	Order     int
	ImageID   string // profile picture, if any
}

// Tag is a genre, studio, network, country or keyword.
type Tag struct {
	Kind string
	Name string
}

// GenreCount is a genre and how many titles in a library have it.
type GenreCount struct {
	Name  string
	Items int64
}

// Collection groups movies (a film series).
type Collection struct {
	ID        string
	LibraryID string
	Title     string
	SortTitle string
	Overview  string
	TmdbID    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Image kinds.
const (
	ImagePoster   = "poster"
	ImageBackdrop = "backdrop"
	ImageLogo     = "logo"
	ImageThumb    = "thumb"
	ImageStill    = "still"
	ImageProfile  = "profile"
)

// Image is artwork for an item, person or collection. Remote images are
// downloaded into the cache on first use (Path then holds the cached file).
type Image struct {
	ID           string
	ItemID       string
	PersonID     string
	CollectionID string
	Kind         string
	Source       string // remote or local
	URL          string
	Path         string
	Provider     string
	Language     string
	Width        *int
	Height       *int
	Selected     bool
	SortOrder    int
	CreatedAt    time.Time
}

// PersonHit is a person found by search.
type PersonHit struct {
	ID      string
	Name    string
	ImageID string
	Credits int64
}

// Translation is an item's title, description and tagline in another
// language than the server's default (which the item itself holds).
type Translation struct {
	Language string // two-letter code: "sk", "cs", "en" …
	Title    string
	Overview string
	Tagline  string
}
