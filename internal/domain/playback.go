package domain

import "time"

// Marker kinds and sources.
const (
	MarkerIntro   = "intro"
	MarkerCredits = "credits"
	MarkerRecap   = "recap"
	MarkerPreview = "preview"

	MarkerFromChapter = "chapter"  // chapter titles in the file
	MarkerDetected    = "detected" // audio fingerprints, black frames, credits frames
	MarkerManual      = "manual"   // set by an admin; never replaced
)

// Marker is a part of a version viewers may want to skip (a media segment).
type Marker struct {
	ID        string
	VersionID string
	Kind      string
	StartMs   int64
	EndMs     int64
	Source    string
	// Confidence is how sure detection is, 0 to 1: manual and chapter
	// markers are 1. Players skip by themselves only when it is high.
	Confidence float64
	// Detail says how a detected marker was found ("season", "show",
	// "credits frames" …), for admins.
	Detail    string
	CreatedAt time.Time
}

// SegmentAnalysis records that a version was analysed for intros and
// credits, so unchanged files are not analysed again.
type SegmentAnalysis struct {
	VersionID string
	// Signature is the file as it was analysed (id, size, modification
	// time); a different one means the file changed.
	Signature string
	// Partners is how many other episodes it was compared with; when a
	// season grows, episodes that found nothing are analysed again.
	Partners   int
	Result     string
	AnalysedAt time.Time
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
