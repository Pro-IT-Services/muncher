package domain

import "time"

// AppPasswordScopeBooks is the only scope an app password has: the OPDS
// catalogue and KOReader sync.
const AppPasswordScopeBooks = "books"

// AppPassword is a password a person made for an e-reader or app that signs
// in with HTTP Basic (OPDS) or KOReader's sync protocol. It opens only
// those; the password itself is shown once and never stored.
type AppPassword struct {
	ID     string
	UserID string
	Name   string
	Scope  string
	// Hash is the SHA-256 of the password; KOSyncHash the SHA-256 of the
	// hex MD5 of the password (what KOReader sends as its key).
	Hash       string
	KOSyncHash string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	LastIP     string
}

// BookDigest is KOReader's document id of a book file: its partial MD5,
// with the size and modification time it was worked out from.
type BookDigest struct {
	FileID string
	Digest string
	Size   int64
	Mtime  time.Time
}

// KOSyncProgress is where KOReader last said a person is in a document.
type KOSyncProgress struct {
	UserID     string
	Document   string
	Progress   string // KOReader's place: an XPointer (EPUB) or a page number
	Percentage float64
	Device     string
	DeviceID   string
	// Locator is the web reader's place written from this one ("" when the
	// document is not a book in the catalogue).
	Locator   string
	UpdatedAt time.Time
}
