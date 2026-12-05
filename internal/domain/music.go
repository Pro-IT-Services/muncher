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
	// Rules is set for a smart playlist: its songs come from the rules, not
	// from entries. Count and DurationMs are then worked out by the caller.
	Rules *SmartRules
	// Picked is what a smart playlist's rules picked, set by the API layer
	// when it ran them, so one request sees one answer (random orders differ
	// from run to run).
	Picked []SmartHit
	// InvalidRules is set when stored rules no longer pass the checks (a newer
	// field after a downgrade, a damaged backup): the playlist has no songs
	// until its rules are fixed.
	InvalidRules bool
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

// PhotoInfo is what a photo's EXIF data says, and where it was taken.
type PhotoInfo struct {
	ItemID      string
	TakenAt     string // local time as the camera kept it: YYYY-MM-DDTHH:MM:SS
	Width       *int
	Height      *int
	Orientation int // EXIF orientation, 1 to 8
	Format      string
	CameraMake  string
	CameraModel string
	Lens        string
	Exposure    string
	Aperture    *float64
	ISO         *int
	FocalMm     *float64
	Latitude    *float64
	Longitude   *float64
	Altitude    *float64
	City        string
	Region      string
	Country     string
	CountryCode string
	UpdatedAt   time.Time
}

// PlaceCount is a place photos were taken, with how many.
type PlaceCount struct {
	Country     string
	CountryCode string
	Region      string
	City        string
	Count       int64
	CoverID     string // the newest photo there
}

// MonthCount is how many photos and videos a month holds.
type MonthCount struct {
	Month string // YYYY-MM
	Count int64
}

// MaxPlaylistEntries keeps a playlist to a size every client copes with.
const MaxPlaylistEntries = 10000

// FileAudio is what an audio file's tags say about its sound: ReplayGain
// (dB to add, peaks as a fraction of full scale) and the encoder's delay and
// padding in samples. A nil field was not in the tags.
type FileAudio struct {
	FileID         string
	TrackGain      *float64
	TrackPeak      *float64
	AlbumGain      *float64
	AlbumPeak      *float64
	DelaySamples   *int
	PaddingSamples *int
	Samples        *int64
	HasLyrics      bool // the tags hold lyrics
	SidecarLyrics  bool // a .lrc or .txt lay beside the song at the last scan
	UpdatedAt      time.Time
}
