package fsroot

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenInRefusesLinksOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	base := t.TempDir()
	lib := filepath.Join(base, "lib")
	secret := filepath.Join(base, "secret")
	for _, d := range []string{filepath.Join(lib, "show"), secret} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(lib, "show", "a.mkv"), []byte("ok"), 0o644)
	os.WriteFile(filepath.Join(secret, "a.mkv"), []byte("private"), 0o644)

	fh, _, err := OpenIn([]string{lib}, filepath.Join(lib, "show", "a.mkv"))
	if err != nil {
		t.Fatalf("inside: %v", err)
	}
	fh.Close()

	// A link that leads outside is refused, by the check and by os.Root.
	os.Symlink(filepath.Join(secret, "a.mkv"), filepath.Join(lib, "out.mkv"))
	if _, _, err := OpenIn([]string{lib}, filepath.Join(lib, "out.mkv")); err == nil {
		t.Fatal("a link out of the library was opened")
	}
	// The folder swapped for a link after the path was resolved: os.Root
	// refuses it at open time.
	rel, rr, ok := Rel(lib, filepath.Join(lib, "show", "a.mkv"))
	if !ok {
		t.Fatal("Rel")
	}
	os.RemoveAll(filepath.Join(lib, "show"))
	os.Symlink(secret, filepath.Join(lib, "show"))
	rt, err := os.OpenRoot(rr)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if f, err := rt.Open(rel); err == nil {
		f.Close()
		t.Fatal("os.Root followed a swapped folder out of the library")
	}
}
