package domain

import "time"

// Ratings a person gives a title: thumbs for now, stored as a small number
// so stars can come later.
const (
	RatingDown = -1
	RatingUp   = 1
)

// ItemRating is a person's rating of one title (0 is "none" and is never stored).
type ItemRating struct {
	UserID string
	ItemID string
	Rating int
	At     time.Time
}

// WatchlistEntry is a title a person wants to watch: a library title, or a
// TMDb title (from Discover) that is not in a library they can see yet.
// When such a title arrives the entry is linked to the item.
type WatchlistEntry struct {
	ID     string
	UserID string
	Kind   ItemKind // movie or show
	// ItemID is the library title; empty while waiting for it to arrive.
	ItemID string
	// TmdbID is set for titles added from Discover.
	TmdbID    int
	Title     string // of a TMDb title, as TMDb named it; the library title's own is read from the item
	Year      int
	PosterURL string
	AddedAt   time.Time
	LinkedAt  *time.Time // when a waiting entry found its title
}

// WatchlistArrival is a waiting entry whose TMDb title is now in the library.
type WatchlistArrival struct {
	EntryID string
	UserID  string
	Title   string
	ItemID  string
}
