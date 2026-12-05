package domain

import "time"

// Invite is an admin's offer of an account with access chosen in advance.
// Only the hash of its code is stored; the code itself is shown once.
type Invite struct {
	ID        string
	CodeHash  string
	CreatedBy string // "" when the maker's account was deleted
	CreatedAt time.Time
	ExpiresAt time.Time
	MaxUses   int
	Uses      int
	RevokedAt *time.Time
	Note      string

	// What the account gets.
	Role         Role
	AllLibraries bool
	LibraryIDs   []string
	MaxAge       *int
	BlockUnrated bool
	CanDownload  *bool // nil: the server's rule for the role
	CanRequest   *bool // nil: the server's rule for the role
	// RequireTwoFactor: the account must turn on two-factor sign-in before
	// it can do anything else.
	RequireTwoFactor bool
}

// Usable reports whether the invite can still make an account at now.
func (i *Invite) Usable(now time.Time) bool {
	return i.RevokedAt == nil && now.Before(i.ExpiresAt) && i.Uses < i.MaxUses
}

// InviteUse is an account made with an invite.
type InviteUse struct {
	InviteID string
	UserID   string
	Username string
	At       time.Time
}

// UserRights are what an admin, or the invite an account came from, decided
// for one person beyond their role.
type UserRights struct {
	UserID string
	// CanDownload replaces the server's download rule for the person's role
	// (downloads must still be switched on); nil keeps the rule.
	CanDownload *bool
	// RequireTwoFactor: the person must turn on two-factor sign-in before
	// using anything else.
	RequireTwoFactor bool
	UpdatedAt        time.Time
}
