// Package domain holds the core types shared by all modules. It does no I/O.
package domain

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Role is a user's permission level.
type Role string

const (
	RoleOwner Role = "owner"
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
	RoleChild Role = "child"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool {
	switch r {
	case RoleOwner, RoleAdmin, RoleUser, RoleChild:
		return true
	}
	return false
}

// IsAdmin reports whether the role may administer the server.
func (r Role) IsAdmin() bool { return r == RoleOwner || r == RoleAdmin }

// User is a local account.
type User struct {
	ID               string
	Username         string
	DisplayName      string
	PasswordHash     string
	Role             Role
	Disabled         bool
	MaxContentRating string // label of the age limit, for display
	Prefs            string // JSON object
	// AllLibraries: sees every library, including ones added later;
	// otherwise only those granted. Admins always see everything.
	AllLibraries bool
	MaxAge       *int // oldest minimum age the user may watch; nil is no limit
	BlockUnrated bool // with an age limit, also hide titles without a rating
	// Language is the user's language ("sk", "en" …); "" until they choose
	// one at their first sign-in (the server's default applies meanwhile).
	Language string
	// MaxQualityHome and MaxQualityAway are the ceilings an admin set on
	// streaming quality (a level of the player's quality list) for
	// connections from the home network and from outside; "" is none.
	MaxQualityHome string
	MaxQualityAway string
	CreatedAt      time.Time
	LastLoginAt    *time.Time
}

// ErrInvalidUsername is returned by ValidateUsername.
var ErrInvalidUsername = errors.New("username must be 1 to 64 characters: letters, digits, '.', '_', '-' or '@'")

// NormalizeUsername returns the form used for unique, case-insensitive lookup.
func NormalizeUsername(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// ValidateUsername checks the allowed character set and length.
func ValidateUsername(s string) error {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > 64 {
		return ErrInvalidUsername
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-@", r) {
			return ErrInvalidUsername
		}
	}
	return nil
}

// Device is one client installation signed in as a user.
type Device struct {
	ID             string
	UserID         string
	ClientDeviceID string // identifier chosen by the client
	Name           string
	Client         string
	ClientVersion  string
	Platform       string
	CreatedAt      time.Time
	LastSeenAt     time.Time
	LastIP         string
}

// TokenKind distinguishes sign-in sessions from API keys.
type TokenKind string

const (
	TokenSession    TokenKind = "session"
	TokenAPIKey     TokenKind = "api_key"
	TokenDeviceCode TokenKind = "device_code"
)

// Token is a stored credential. Only the hash of the secret is kept.
type Token struct {
	ID         string
	UserID     string
	DeviceID   string // empty when not tied to a device
	Kind       TokenKind
	Name       string
	Hash       string
	Scopes     string // JSON array
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
}

// Usable reports whether the token can authenticate at time now.
func (t *Token) Usable(now time.Time) bool {
	if t.RevokedAt != nil {
		return false
	}
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return false
	}
	return true
}

// Activity is one entry in the server's activity log.
type Activity struct {
	ID       string
	At       time.Time
	UserID   string // empty for system events
	Severity string // debug, info, warn, error
	Kind     string
	Message  string
	Data     string // JSON object
}

// TOTP is a user's two-factor sign-in setup. Secret and Pending are
// encrypted with the server's key; Recovery is a JSON array of the SHA-256
// hashes of unused recovery codes.
type TOTP struct {
	UserID    string
	Secret    string
	Pending   string
	Enabled   bool
	LastStep  int64
	Recovery  string
	UpdatedAt time.Time
}
