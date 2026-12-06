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
	// MaxText is the most text (names, titles, paths, ids) one run keeps.
	MaxText = 256 << 20
	// maxPath is the longest file path kept.
	maxPath = 4096
)

// The limits as the code uses them (tests lower them).
var (
	maxItems          = MaxItems
	maxPage     int64 = MaxPage
	maxPlexFile int64 = MaxPlexFile
	maxSnapText       = MaxText
)

// ErrTooMany means the source holds more than one run reads.
var ErrTooMany = errors.New("the source has more than 500,000 titles and watch records; this is more than one import reads")

// ErrTooMuchText means the source's names, titles and paths are more than
// one run keeps.
var ErrTooMuchText = errors.New("the source's names, titles and file paths take more than 256 MiB; this is more than one import reads")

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
	// Ownerless counts playlists left out because their owner is not a
	// known account (Plex).
	Ownerless int
	rows      int
	bytes     int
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

// text adds n bytes of kept text and fails once a run keeps too much.
func (s *Snapshot) text(n int) error {
	s.bytes += n
	if s.bytes > maxSnapText {
		return ErrTooMuchText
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
	if err := s.text(itemText(it)); err != nil {
		return err
	}
	s.Items[it.ID] = it
	return nil
}

// itemText is how much text a title keeps.
func itemText(it *Item) int {
	n := len(it.ID) + len(it.Title) + len(it.SeriesID) + len(it.SeriesName)
	for _, p := range it.Paths {
		n += len(p)
	}
	for k, v := range it.IDs {
		n += len(k) + len(v)
	}
	for k, v := range it.ShowIDs {
		n += len(k) + len(v)
	}
	return n
}

// clean makes imported text safe to keep and show: control characters
// replaced, bidi controls (U+202E and the like) dropped, invalid UTF-8
// replaced, at most maxText characters.
func clean(s string) string {
	s = strings.ToValidUTF8(s, "�")
	var b strings.Builder
	n := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			continue // would reorder how the text around it is shown
		case unicode.IsControl(r) || r == ' ' || r == ' ':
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

// Bounds on imported watch state.
const (
	// maxPlayCount is the highest play count kept (a larger one is taken as
	// this, on both databases alike).
	maxPlayCount = 100_000
	// maxPositionMs is the longest resume position kept: a week.
	maxPositionMs = 7 * 24 * 60 * 60 * 1000
	// clockSkew is how far in the future a last-played time may be (the
	// source's clock may run ahead a little); later ones are dropped.
	clockSkew = 24 * time.Hour
)

// tidy bounds what the source says: play counts within reason, resume
// positions only of sensible lengths, no last-played times in the future
// (which would win every later merge).
func (s *Snapshot) tidy(now time.Time) {
	latest := now.Add(clockSkew)
	for _, list := range s.States {
		for i := range list {
			st := &list[i]
			st.PlayCount = min(max(st.PlayCount, 0), maxPlayCount)
			if st.PositionMs < 0 || st.PositionMs > maxPositionMs {
				st.PositionMs = 0
			}
			if st.LastPlayed != nil && st.LastPlayed.After(latest) {
				st.LastPlayed = nil
			}
		}
	}
}
