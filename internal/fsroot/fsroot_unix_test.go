//go:build unix

package fsroot

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// OpenRegularIn opens regular files, and refuses a named pipe at once (with no
// writer it would otherwise wait for ever) and folders.
func TestOpenRegularIn(t *testing.T) {
	root := t.TempDir()
	book := filepath.Join(root, "book.epub")
	os.WriteFile(book, []byte("PK"), 0o644)
	pipe := filepath.Join(root, "pipe.epub")
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Skip("no named pipes here:", err)
	}
	os.Mkdir(filepath.Join(root, "dir.epub"), 0o755)

	fh, _, err := OpenRegularIn([]string{root}, book)
	if err != nil {
		t.Fatal(err)
	}
	fh.Close()
	done := make(chan error, 1)
	go func() {
		_, _, err := OpenRegularIn([]string{root}, pipe)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotRegular) {
			t.Fatalf("pipe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("opening a named pipe waited")
	}
	if _, _, err := OpenRegularIn([]string{root}, filepath.Join(root, "dir.epub")); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("folder: %v", err)
	}
	if _, _, err := OpenRegularIn([]string{t.TempDir()}, book); !errors.Is(err, ErrOutside) {
		t.Fatalf("outside: %v", err)
	}
}
