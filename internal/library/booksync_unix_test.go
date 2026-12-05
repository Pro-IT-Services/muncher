//go:build unix

package library

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"muncher/internal/books"
	"muncher/internal/domain"
)

// Scans record KOReader's ids; the start-up pass fills in missing or stale
// ones, and a book file swapped for a named pipe is skipped, not waited on.
func TestBookDigests(t *testing.T) {
	e := newEnv(t, domain.LibraryBooks)
	one := filepath.Join(e.root, "One.epub")
	two := filepath.Join(e.root, "Two.epub")
	testEPUB(t, one, "One", "Ann Author")
	testEPUB(t, two, "Two", "Ann Author")
	e.scan()
	files, err := e.store.Media().ListFilesByLibrary(bg, e.lib.ID)
	if err != nil || len(files) != 2 {
		t.Fatalf("files: %v %v", files, err)
	}
	want := map[string]string{}
	for _, f := range files {
		fh, _ := os.Open(f.Path)
		want[f.ID], _ = books.PartialMD5(fh)
		fh.Close()
	}
	digests := func() map[string]string {
		ds, err := e.store.BookSync().LibraryDigests(bg, e.lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, d := range ds {
			out[d.FileID] = d.Digest
		}
		return out
	}
	if got := digests(); len(got) != 2 || got[files[0].ID] != want[files[0].ID] || got[files[1].ID] != want[files[1].ID] {
		t.Fatalf("after the scan: %v, want %v", got, want)
	}

	// Stale ids (as if recorded for another size) are made again.
	for _, f := range files {
		if err := e.store.BookSync().SetDigest(bg, domain.BookDigest{FileID: f.ID, Digest: "stale", Size: 1, Mtime: f.Mtime}); err != nil {
			t.Fatal(err)
		}
	}
	// One of them is now a named pipe: it must be skipped at once.
	pipeFile := files[1]
	os.Remove(pipeFile.Path)
	if err := syscall.Mkfifo(pipeFile.Path, 0o644); err != nil {
		t.Skip("no named pipes here:", err)
	}
	done := make(chan error, 1)
	go func() { done <- e.sc.DigestAllBooks(bg) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass waited on a named pipe")
	}
	got := digests()
	if got[files[0].ID] != want[files[0].ID] || got[pipeFile.ID] != "stale" {
		t.Fatalf("after the pass: %v", got)
	}
}
