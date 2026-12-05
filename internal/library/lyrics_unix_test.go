//go:build !windows

package library

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A named pipe named like a lyrics file must not block the request.
func TestSidecarFifoIsSkipped(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "song.lrc"), 0o644); err != nil {
		t.Skip("no named pipes here:", err)
	}
	done := make(chan bool)
	go func() {
		_, ok := readSidecar([]string{dir}, filepath.Join(dir, "song.flac"), ".lrc")
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("a named pipe was read as lyrics")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a named pipe blocked")
	}
}
