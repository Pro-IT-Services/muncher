package domain

import "time"

// Marker kinds and sources.
const (
	MarkerIntro   = "intro"
	MarkerCredits = "credits"
	MarkerRecap   = "recap"
	MarkerPreview = "preview"

	MarkerFromChapter = "chapter"  // chapter titles in the file
	MarkerDetected    = "detected" // audio fingerprints across a season
	MarkerManual      = "manual"   // set by an admin; never replaced
)

// Marker is a part of a version viewers may want to skip.
type Marker struct {
	ID        string
	VersionID string
	Kind      string
	StartMs   int64
	EndMs     int64
	Source    string
	CreatedAt time.Time
}

// Trickplay describes seek preview thumbnails: sheets of TileCols×TileRows
// thumbnails, one every IntervalMs, stored in the cache.
type Trickplay struct {
	VersionID  string
	Width      int
	Height     int
	IntervalMs int64
	TileCols   int
	TileRows   int
	ThumbCount int
	FileID     string
	CreatedAt  time.Time
}

// Play is one entry of play history.
type Play struct {
	ID               string
	UserID           string
	ItemID           string
	VersionID        string
	DeviceID         string
	StartedAt        time.Time
	StoppedAt        *time.Time
	StartPositionMs  int64
	EndPositionMs    *int64
	Method           string
	TranscodeReasons string // JSON array
	Backend          string
	Client           string
	IP               string
}

// Notification is a message for one user.
type Notification struct {
	ID        string
	UserID    string
	Kind      string
	Title     string
	Body      string
	Link      string
	CreatedAt time.Time
	ReadAt    *time.Time
}

// NewItem is a title found by a scan, for notifications.
type NewItem struct {
	ID                string
	Kind              ItemKind
	Title             string
	ShowID            string
	IndexNumber       *int
	ParentIndexNumber *int
}
