package notify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Verifying an e-mail address: nothing is sent to an address until its owner
// has typed back a code that was sent there. The code is six digits, valid
// for a day, kept only as a hash tied to the person and the address, with a
// few tries per code and a few codes a day.
const (
	codeLife       = 24 * time.Hour
	maxCodeTries   = 5
	maxCodesPerDay = 3
	eventVerify    = "verify"
)

// codeHash binds a code to the person and the address it was sent to.
func codeHash(userID, email, code string) string {
	h := sha256.Sum256([]byte("muncher-email-code\x00" + userID + "\x00" + email + "\x00" + code))
	return hex.EncodeToString(h[:])
}

// sentTimes lists when codes were sent in the last day.
func sentTimes(p *domain.NotifyPrefs, now time.Time) []int64 {
	var all []int64
	_ = json.Unmarshal([]byte(p.VerifySent), &all)
	keep := all[:0]
	for _, ms := range all {
		if now.Sub(time.UnixMilli(ms)) < 24*time.Hour {
			keep = append(keep, ms)
		}
	}
	return keep
}

// SendVerification e-mails a new code to the person's address. It is the
// only mail an unverified address ever gets, at most three times a day.
func (s *Service) SendVerification(ctx context.Context, u *domain.User) error {
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()
	p, err := s.Store.Channels().Prefs(ctx, u.ID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && p.Email == "") {
		return bad("save your e-mail address first")
	}
	if err != nil {
		return err
	}
	if p.EmailVerified {
		return bad("this address is already verified")
	}
	ch, err := s.mailChannel(ctx)
	if err != nil {
		return err
	}
	now := s.clock()
	sent := sentTimes(p, now)
	if len(sent) >= maxCodesPerDay {
		return bad("three codes have been sent in the last day; use one of them or try again tomorrow")
	}
	if slot := s.reserve(ch.ID, false); slot.After(s.clock()) {
		return bad("the mail channel is busy; try again in a few minutes")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	sent = append(sent, now.UnixMilli())
	sj, _ := json.Marshal(sent)
	p.VerifyHash, p.VerifyExpires, p.VerifyAttempts, p.VerifySent = codeHash(u.ID, p.Email, code), now.Add(codeLife), 0, string(sj)
	// Saved before sending: a failed send still counts toward the daily limit.
	if err := s.Store.Channels().SavePrefs(ctx, p); err != nil {
		return err
	}
	s.reserve(ch.ID, true)
	err = s.attempt(ctx, ch, Message{Event: eventVerify, Email: p.Email, Title: "Your Muncher code: " + code,
		Body: "Enter this code under Account, Notifications to confirm this address: " + code +
			"\n\nIt works for 24 hours. If you did not ask for it, ignore this message."})
	if err != nil {
		return bad("the code could not be sent: %v", err)
	}
	return nil
}

// ConfirmVerification checks a typed code.
func (s *Service) ConfirmVerification(ctx context.Context, u *domain.User, code string) error {
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()
	p, err := s.Store.Channels().Prefs(ctx, u.ID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && p.Email == "") {
		return bad("save your e-mail address first")
	}
	if err != nil {
		return err
	}
	if p.EmailVerified {
		return nil
	}
	if p.VerifyHash == "" || !s.clock().Before(p.VerifyExpires) {
		return bad("ask for a new code")
	}
	p.VerifyAttempts++
	if subtle.ConstantTimeCompare([]byte(codeHash(u.ID, p.Email, code)), []byte(p.VerifyHash)) == 1 {
		p.EmailVerified, p.VerifyHash, p.VerifyExpires, p.VerifyAttempts = true, "", time.Time{}, 0
		return s.Store.Channels().SavePrefs(ctx, p)
	}
	msg := "that code is not right"
	if p.VerifyAttempts >= maxCodeTries {
		p.VerifyHash, p.VerifyExpires, p.VerifyAttempts = "", time.Time{}, 0
		msg = "that code is not right, and it is used up; ask for a new one"
	}
	if err := s.Store.Channels().SavePrefs(ctx, p); err != nil {
		return err
	}
	return bad("%s", msg)
}

// mailChannel is the enabled mail channel codes go through.
func (s *Service) mailChannel(ctx context.Context) (*domain.NotifyChannel, error) {
	list, err := s.Store.Channels().List(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.Enabled && c.Kind == domain.ChannelSMTP {
			return c, nil
		}
	}
	return nil, bad("this server has no e-mail set up")
}
