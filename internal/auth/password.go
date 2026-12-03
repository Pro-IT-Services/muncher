// Package auth handles passwords, tokens, sign-in and request authentication.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters (RFC 9106 second recommended option, scaled for small
// devices: 64 MiB, 3 passes).
const (
	argonTime    = 3
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16
)

// MinPasswordLength and MaxPasswordBytes bound accepted passwords.
const (
	MinPasswordLength = 8
	MaxPasswordBytes  = 1024
)

// hashSlots limits concurrent hashing so login floods cannot exhaust memory.
var hashSlots = make(chan struct{}, 4)

// ErrWeakPassword is returned by ValidatePassword.
var ErrWeakPassword = fmt.Errorf("password must be at least %d characters and differ from the username", MinPasswordLength)

// ValidatePassword applies the password policy.
func ValidatePassword(password, username string) error {
	if utf8.RuneCountInString(password) < MinPasswordLength || len(password) > MaxPasswordBytes {
		return ErrWeakPassword
	}
	if strings.EqualFold(strings.TrimSpace(password), strings.TrimSpace(username)) {
		return ErrWeakPassword
	}
	return nil
}

// HashPassword returns an encoded Argon2id hash in PHC string format.
func HashPassword(password string) (string, error) {
	if len(password) > MaxPasswordBytes {
		return "", ErrWeakPassword
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hashSlots <- struct{}{}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	<-hashSlots
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

var errBadHash = errors.New("auth: malformed password hash")

// VerifyPassword reports whether password matches the encoded hash.
func VerifyPassword(password, encoded string) (bool, error) {
	return VerifyPasswordCtx(context.Background(), password, encoded)
}

// ErrBusy means every password-checking slot stayed taken for a while.
var ErrBusy = errors.New("the server is busy checking sign-ins; try again in a moment")

// slotWait is how long a password check waits for a hashing slot.
const slotWait = 10 * time.Second

// takeSlot takes a hashing slot, giving up when ctx ends or after slotWait,
// so a flood of sign-ins cannot queue work without bound.
func takeSlot(ctx context.Context) error {
	t := time.NewTimer(slotWait)
	defer t.Stop()
	select {
	case hashSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return ErrBusy
	}
}

// VerifyPasswordCtx is VerifyPassword for a request: it stops waiting for a
// hashing slot when the request ends.
func VerifyPasswordCtx(ctx context.Context, password, encoded string) (bool, error) {
	if len(password) > MaxPasswordBytes {
		return false, nil
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errBadHash
	}
	var mem, iter uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &iter, &threads); err != nil {
		return false, errBadHash
	}
	// Refuse absurd parameters so a tampered hash cannot exhaust memory.
	if mem == 0 || mem > 1024*1024 || iter == 0 || iter > 20 || threads == 0 {
		return false, errBadHash
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil {
		return false, errBadHash
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil || len(want) == 0 || len(want) > 128 {
		return false, errBadHash
	}
	if err := takeSlot(ctx); err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, iter, mem, threads, uint32(len(want)))
	<-hashSlots
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash is verified against when a username does not exist, so a failed
// login takes the same time whether or not the account exists.
var dummyHash = func() string {
	h, err := HashPassword("muncher-timing-equaliser")
	if err != nil {
		panic(err)
	}
	return h
}()
