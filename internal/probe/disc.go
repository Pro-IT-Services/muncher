package probe

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Blu-ray discs come as a folder holding BDMV/index.bdmv (a copied disc) or
// as an .iso image. Each is one title; FFmpeg reads its main feature through
// the bluray protocol, and it is always converted for playing (browsers and
// apps cannot play the disc structure itself).

// DiscContainer is the container recorded for a disc: no device profile
// lists it, so a disc is never played directly.
const DiscContainer = "bluray"

// IsDiscFolder reports whether dir is a copied Blu-ray disc.
func IsDiscFolder(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "BDMV", "index.bdmv"))
	return err == nil && st.Mode().IsRegular()
}

// IsDiscImage reports whether name is a disc image (.iso).
func IsDiscImage(name string) bool { return strings.EqualFold(filepath.Ext(name), ".iso") }

// IsDisc reports whether path is a Blu-ray folder or disc image.
func IsDisc(path string) bool { return IsDiscImage(path) || IsDiscFolder(path) }

// Input is how FFmpeg and ffprobe open a media file: discs through the
// bluray protocol (their main title), everything else as it is.
func Input(path string) string {
	if IsDisc(path) {
		return "bluray:" + path
	}
	return path
}

// DiscFolder sums up a Blu-ray folder: the size of its video streams, their
// newest change, and the largest stream (the main feature, usually), whose
// content identifies the disc when it is moved.
func DiscFolder(dir string) (size int64, mtime time.Time, largest string) {
	streams := filepath.Join(dir, "BDMV", "STREAM")
	entries, _ := os.ReadDir(streams)
	var big int64 = -1
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		size += info.Size()
		if info.ModTime().After(mtime) {
			mtime = info.ModTime()
		}
		if info.Size() > big {
			big, largest = info.Size(), filepath.Join(streams, e.Name())
		}
	}
	if st, err := os.Stat(filepath.Join(dir, "BDMV", "index.bdmv")); err == nil && st.ModTime().After(mtime) {
		mtime = st.ModTime()
	}
	return size, mtime, largest
}
