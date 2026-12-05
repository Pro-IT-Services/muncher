package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"time"
)

// Invite codes go in links (/invite/<code>): 144 random bits, URL-safe. Like
// tokens they carry enough randomness that a fast hash is the right way to
// store them, and the hash is all the database keeps.

const inviteBytes = 18

// inviteCodeLen is the length of an encoded code.
var inviteCodeLen = base64.RawURLEncoding.EncodedLen(inviteBytes)

// NewInviteCode returns a new invite code and the hash to store.
func NewInviteCode() (code, hash string) {
	b := make([]byte, inviteBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	code = base64.RawURLEncoding.EncodeToString(b)
	return code, HashInviteCode(code)
}

// HashInviteCode returns the stored form of an invite code.
func HashInviteCode(code string) string {
	s := sha256.Sum256([]byte("muncher-invite:" + code))
	return hex.EncodeToString(s[:])
}

// LooksLikeInviteCode rejects input that cannot be a code before a database
// lookup.
func LooksLikeInviteCode(code string) bool {
	if len(code) != inviteCodeLen {
		return false
	}
	for _, c := range code {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// NewInviteLimiter returns the limiter for the public invite pages: 10
// failures (a code that does not work, a user name that is taken) from one
// address within 15 minutes lock that address out of them for 15 minutes.
func NewInviteLimiter() *Limiter {
	l := NewLimiter()
	l.PerIP, l.PerAccountIP = 10, 10
	l.Window, l.Lockout = 15*time.Minute, 15*time.Minute
	return l
}
