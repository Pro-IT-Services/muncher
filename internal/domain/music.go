package domain

import "time"

// Playlist is a person's own list of tracks, in their order.
type Playlist struct {
	ID         string
	UserID     string
	Name       string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Count      int64 // available entries
	DurationMs int64 // of the available entries
}

// PlaylistEntry is one place in a playlist; a track may be in it twice.
type PlaylistEntry struct {
	ID         string
	PlaylistID string
	ItemID     string
	Position   int
	AddedAt    time.Time
}

// CollectionCount is a collection (a book series) with its available titles.
type CollectionCount struct {
	ID       string
	Title    string
	Items    int64
	PosterID string // the first title's cover
}

// MaxPlaylistEntries keeps a playlist to a size every client copes with.
const MaxPlaylistEntries = 10000
