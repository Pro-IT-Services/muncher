package domain

import "time"

// RecCatalog is what the recommender reads about the library: every
// available movie and show with what describes it.
type RecCatalog struct {
	Items       []RecItem
	Tags        []RecTag
	Credits     []RecCredit
	Collections []RecCollection
}

// RecItem is one movie or show.
type RecItem struct {
	ID          string
	LibraryID   string
	LibraryKind LibraryKind
	Kind        ItemKind // movie or show
	Title       string
	Year        int     // 0 when unknown
	Rating      float64 // community rating, 0–10; 0 when unknown
	Language    string  // original language
	AddedAt     time.Time
	// Episodes counts a show's available episodes.
	Episodes int
}

// RecTag is a genre, keyword, studio, network or country of an item.
type RecTag struct {
	ItemID string
	Kind   string
	Name   string
}

// RecCredit is a person credited on an item: actors by billing order,
// directors, creators and writers.
type RecCredit struct {
	ItemID   string
	PersonID string
	Name     string
	Role     string
	Order    int
}

// RecCollection puts an item in a collection (a film series).
type RecCollection struct {
	ItemID       string
	CollectionID string
	Title        string
}

// WatchRow is one user's watch state of a movie, show or episode, with the
// movie or show it belongs to.
type WatchRow struct {
	UserID       string
	ItemID       string
	TopID        string // the movie itself, or the episode's show
	Kind         ItemKind
	RuntimeMs    int64
	Played       bool
	PlayCount    int
	PositionMs   int64
	LastPlayedAt *time.Time
	Favorite     bool
	UpdatedAt    time.Time
}

// Feedback a person gives on a recommended title.
const FeedbackNotInterested = "not_interested"

// ItemFeedback is a person's feedback on one title.
type ItemFeedback struct {
	ItemID   string
	Feedback string
	At       time.Time
}
