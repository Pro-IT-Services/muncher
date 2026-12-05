// Package importer brings what a household watched on another media server
// (Plex, Jellyfin or Emby) into existing Muncher accounts: watched state,
// play counts, resume positions, favourites, thumbs and playlists.
//
// A run reads the source (Jellyfin and Emby over their API with an admin
// key, Plex from a copy of its database file), matches its titles to the
// catalogue and either reports what it found (preview) or writes it
// (apply). Muncher's own data is never lowered or overwritten by older data,
// and nothing in a library folder is read or written.
package importer

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"muncher/internal/domain"
)

// Limits of one run.
const (
	// MaxItems is the most titles and watch-state rows one run reads.
	MaxItems = 500_000
	// MaxPage is the largest answer read from a source server.
	MaxPage = 16 << 20
	// PageSize is how many titles are asked for at once.
	PageSize = 500
	// RequestTimeout limits each request to a source server.
	RequestTimeout = 30 * time.Second
	// MaxPlexFile is the largest Plex database file opened.
	MaxPlexFile = 8 << 30
	// MaxRewrites is how many path rewrites a run may have.
	MaxRewrites = 20
	// MaxUsers is the most people read from a source.
	MaxUsers = 1000
	// maxUnmatchedListed is how many unmatched titles a report names.
	maxUnmatchedListed = 500
	// maxText caps imported names and titles.
	maxText = 200
	// maxPlaylistsPerUser caps the playlists read per person.
	maxPlaylistsPerUser = domain.MaxPlaylists
)

// The limits as the code uses them (tests lower them).
var (
	maxItems          = MaxItems
	maxPage     int64 = MaxPage
	maxPlexFile int64 = MaxPlexFile
)

// ErrTooMany means the source holds more than one run reads.
var ErrTooMany = errors.New("the source has more than 500,000 titles and watch records; this is more than one import reads")

// Rewrite turns the start of a path on the source server into the start of
// the same path on this server ("/data/movies" → "/mnt/media/movies").
type Rewrite struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Item is a title on the source server.
type Item struct {
	ID    string
	Kind  domain.ItemKind // movie, show, episode or track; "" for kinds not imported
	Title string
	Year  int
	// Season and Episode number an episode (HasNumbers says they are known).
	Season, Episode int
	HasNumbers      bool
	// SeriesID is an episode's show on the source.
	SeriesID string
	// ShowIDs are an episode's show ids on other sites, when the source
	// names them in the episode itself (Plex's older agents).
	ShowIDs map[string]string
	// SeriesName is the show's title, for reports.
	SeriesName string
	// IDs are the title's ids on other sites: tmdb, imdb, tvdb, musicbrainz.
	IDs   map[string]string
	Paths []string
}

// State is what one person did with one title on the source.
type State struct {
	ItemID     string
	Played     bool
	PlayCount  int
	PositionMs int64
	LastPlayed *time.Time
	Favorite   bool
	Rating     int // domain.RatingUp, domain.RatingDown or 0
}

// Playlist is a person's playlist on the source, its entries in order.
type Playlist struct {
	ID    string
	Name  string
	Items []string
}

// User is a person on the source server.
type User struct {
	ID       string
	Name     string
	Disabled bool
}

// Snapshot is everything read from a source in one run.
type Snapshot struct {
	// SourceKey names the source server; Label is shown to people.
	SourceKey string
	Label     string
	Users     []User
	Items     map[string]*Item
	// States and Playlists are by source user id.
	States    map[string][]State
	Playlists map[string][]Playlist
	rows      int
}

func newSnapshot() *Snapshot {
	return &Snapshot{Items: map[string]*Item{}, States: map[string][]State{}, Playlists: map[string][]Playlist{}}
}

// count adds n rows read and fails once a run has read too many.
func (s *Snapshot) count(n int) error {
	s.rows += n
	if s.rows > maxItems {
		return ErrTooMany
	}
	return nil
}

// addItem keeps a title (the first version of it read).
func (s *Snapshot) addItem(it *Item) error {
	if _, ok := s.Items[it.ID]; ok {
		return nil
	}
	if err := s.count(1); err != nil {
		return err
	}
	s.Items[it.ID] = it
	return nil
}

// clean makes imported text safe to keep and show: control characters
// stripped, invalid UTF-8 replaced, at most maxText characters.
func clean(s string) string {
	s = strings.ToValidUTF8(s, "�")
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			r = ' '
		}
		b.WriteRune(r)
		if n++; n >= maxText {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// cleanID keeps an id from another site short and printable.
func cleanID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 64 || !utf8.ValidString(s) {
		return ""
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			return ""
		}
	}
	return s
}

// providerValue normalises an id on another site for comparing.
func providerValue(provider, v string) string {
	v = cleanID(v)
	if provider == domain.ProviderIMDb || provider == domain.ProviderMusicBrainz {
		v = strings.ToLower(v)
	}
	return v
}

// ratable reports whether people can give the kind thumbs.
func ratable(k domain.ItemKind) bool {
	return k == domain.ItemMovie || k == domain.ItemShow || k == domain.ItemEpisode || k == domain.ItemTrack
}
