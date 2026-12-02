package domain

import "time"

// Download states and qualities.
const (
	DownloadQueued     = "queued"
	DownloadConverting = "converting"
	DownloadReady      = "ready"
	DownloadFailed     = "failed"
	DownloadExpired    = "expired"
)

// DownloadQualities are the sizes a copy for offline viewing can be made in.
var DownloadQualities = []string{"1080p", "720p", "480p"}

// Download is a smaller copy of a title made for one user to take offline.
type Download struct {
	ID         string
	UserID     string
	ItemID     string
	VersionID  string
	Quality    string
	State      string
	Progress   float64 // 0..1 while converting
	Size       *int64
	Error      string
	FileName   string // offered to the browser
	CreatedAt  time.Time
	FinishedAt *time.Time
	ExpiresAt  *time.Time
}
