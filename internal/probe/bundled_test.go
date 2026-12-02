package probe

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Release downloads ship ffmpeg and ffprobe in an ffmpeg folder next to
// Muncher; they are found there, after MUNCHER_FFPROBE and before PATH.
func TestBundledTools(t *testing.T) {
	root := bundledRoot()
	if root == "" {
		t.Skip("cannot tell where the test binary is")
	}
	if _, err := os.Stat(root); err == nil {
		t.Skip("an ffmpeg folder already sits next to the test binary")
	}
	if Bundled("ffprobe") != "" {
		t.Fatal("found a bundled ffprobe that is not there")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Skip("cannot write next to the test binary:", err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	name := "ffprobe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	want := filepath.Join(root, name)
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Bundled("ffprobe"); got != want || !IsBundled(got) {
		t.Fatalf("Bundled = %q, want %q", got, want)
	}
	if IsBundled("/usr/bin/ffprobe") {
		t.Fatal("a system ffprobe counted as bundled")
	}
	t.Setenv("MUNCHER_FFPROBE", "")
	if got, err := Find(""); err != nil || got != want {
		t.Fatalf("Find = %q, %v; want the bundled one", got, err)
	}
	// MUNCHER_FFPROBE still wins.
	other := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUNCHER_FFPROBE", other)
	if got, _ := Find(""); got != other {
		t.Fatalf("Find with MUNCHER_FFPROBE = %q", got)
	}
}
