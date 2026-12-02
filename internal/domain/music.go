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

// MaxPlaylistEntries keeps a playlist to a size every client copes with.
const MaxPlaylistEntries = 10000
