package auth

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestInviteCodes(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		code, hash := NewInviteCode()
		raw, err := base64.RawURLEncoding.DecodeString(code)
		if err != nil || len(raw)*8 < 128 {
			t.Fatalf("code %q: %d bits, %v", code, len(raw)*8, err)
		}
		if !LooksLikeInviteCode(code) || seen[code] {
			t.Fatalf("code %q rejected or repeated", code)
		}
		seen[code] = true
		if hash != HashInviteCode(code) || strings.Contains(hash, code) || len(hash) != 64 {
			t.Fatalf("hash %q of %q", hash, code)
		}
	}
	code, _ := NewInviteCode()
	for _, bad := range []string{"", code[1:], code + "A", strings.Replace(code, code[:1], "/", 1), "../" + code[3:],
		strings.Repeat("é", len(code)/2)} {
		if LooksLikeInviteCode(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	// An invite code is not a session token, nor the other way round.
	tok, _ := NewToken()
	if LooksLikeInviteCode(tok) || HashInviteCode(code) == HashToken(code) {
		t.Fatal("invite codes and tokens are confusable")
	}
}
