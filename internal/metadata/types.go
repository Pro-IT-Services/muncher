// Package metadata fills the catalogue with titles, descriptions, people,
// genres, collections and artwork. Sources, in order of precedence:
//
//  1. Fields an admin edited (locked fields are never overwritten).
//  2. Kodi-style .nfo files and artwork next to the media.
//  3. TMDb, when an API key is configured.
//
// Matching uses ids from .nfo files when present, the id of an earlier match,
// or a scored title and year search.
package metadata

import "muncher/internal/domain"

// Candidate is a search result offered for matching.
type Candidate struct {
	Provider      string   `json:"provider"`
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	OriginalTitle string   `json:"originalTitle,omitempty"`
	Year          int      `json:"year,omitempty"`
	Overview      string   `json:"overview,omitempty"`
	PosterURL     string   `json:"posterUrl,omitempty"`
	Countries     []string `json:"-"` // shows: origin countries
	Popularity    float64  `json:"-"`
	Score         float64  `json:"score"`
}

// PersonCredit is a cast or crew entry from a provider.
type PersonCredit struct {
	TmdbID     string
	Name       string
	Role       string // actor, director, writer, producer, creator, composer, guest
	Character  string
	Order      int
	ProfileURL string
	// ImageProvider is where ProfileURL comes from: tmdb (the default) or anilist.
	ImageProvider string
}

// ImageMeta is artwork offered by a provider, or found next to the media.
type ImageMeta struct {
	Kind     string // poster, backdrop, logo, thumb, still, profile
	URL      string // remote images
	Path     string // local files
	Language string
	Width    int
	Height   int
	Votes    float64
	Provider string // remote images: tmdb (the default) or fanart
}

// CollectionMeta is the film series a movie belongs to.
type CollectionMeta struct {
	TmdbID      string
	Name        string
	Overview    string
	PosterURL   string
	BackdropURL string
}

// ItemMeta is descriptive metadata for a movie or show. Empty fields mean
// "unknown" and never overwrite known values.
type ItemMeta struct {
	IDs              map[string]string // provider → id (tmdb, imdb, tvdb)
	Title            string
	OriginalTitle    string
	SortTitle        string
	Overview         string
	Tagline          string
	ReleaseDate      string // YYYY-MM-DD (first air date for shows)
	Year             int
	RuntimeMin       int
	Genres           []string
	Studios          []string // studios, or networks for shows
	Countries        []string
	Rating           float64 // 0-10, 0 when unknown
	ContentRating    string
	OriginalLanguage string
	Status           string
	Collection       *CollectionMeta
	Credits          []PersonCredit
	Images           []ImageMeta
	Seasons          []SeasonMeta // shows
	// Translations are the title, description and tagline in other
	// languages, by two-letter code.
	Translations map[string]domain.Translation
}

// SeasonMeta describes one season of a show.
type SeasonMeta struct {
	Number    int
	Name      string
	Overview  string
	AirDate   string
	PosterURL string
	// PosterProvider is where PosterURL comes from: tmdb (the default) or anilist.
	PosterProvider string
	// EpisodeCount is TMDb's count (shows only; aired or not).
	EpisodeCount int
	Episodes     []EpisodeMeta // filled when the season is fetched
}

// EpisodeMeta describes one episode.
type EpisodeMeta struct {
	Season     int
	Episode    int
	Title      string
	Overview   string
	AirDate    string
	RuntimeMin int
	Rating     float64
	StillURL   string
	Credits    []PersonCredit // directors, writers, guest stars
}
