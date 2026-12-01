package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// TokenPrefix marks Muncher tokens so they are easy to spot in logs and
// secret scanners.
const TokenPrefix = "mch_"

const tokenBytes = 32

// NewToken returns a new random token and the hash to store.
func NewToken() (raw, hash string) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	raw = TokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	return raw, HashToken(raw)
}

// HashToken returns the stored form of a raw token. Tokens carry 256 bits of
// randomness, so a fast hash is sufficient.
func HashToken(raw string) string {
	s := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(s[:])
}

// looksLikeToken rejects obviously malformed input before a database lookup.
func looksLikeToken(raw string) bool {
	return strings.HasPrefix(raw, TokenPrefix) && len(raw) == len(TokenPrefix)+43
}

// NewSetupToken returns a short random token for the first-run wizard.
func NewSetupToken() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:16] + "-" + h[16:24]
}

// EqualSecret compares two secrets in constant time.
func EqualSecret(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
