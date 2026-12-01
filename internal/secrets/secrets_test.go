package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRoundTripAndKeyFile(t *testing.T) {
	dir := t.TempDir()
	b, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := b.Encrypt("tmdb-key-123")
	if err != nil || !strings.HasPrefix(enc, "enc:v1:") || strings.Contains(enc, "tmdb-key") {
		t.Fatalf("encrypt: %q %v", enc, err)
	}
	enc2, _ := b.Encrypt("tmdb-key-123")
	if enc == enc2 {
		t.Fatal("same plaintext must not give the same ciphertext")
	}
	// Reloading the same directory reads the same key.
	b2, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b2.Decrypt(enc); err != nil || got != "tmdb-key-123" {
		t.Fatalf("decrypt: %q %v", got, err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(filepath.Join(dir, FileName))
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("key file mode %v", st.Mode().Perm())
		}
	}
	// Another server's key cannot read it; tampering is detected.
	other, _ := Load(t.TempDir())
	if _, err := other.Decrypt(enc); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("foreign key: %v", err)
	}
	tampered := enc[:len(enc)-2] + "AA"
	if _, err := b.Decrypt(tampered); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("tampered: %v", err)
	}
	if v, _ := b.Encrypt(""); v != "" {
		t.Fatal("empty stays empty")
	}
	if _, err := b.Decrypt("plain"); err == nil {
		t.Fatal("plaintext accepted as secret")
	}
}
