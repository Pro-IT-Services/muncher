package probe

import (
	"os"
	"path/filepath"
	"runtime"
)

// BundledDir is the folder, next to Muncher's own executable, that release
// downloads ship FFmpeg in (Muncher's own build: ffmpeg and ffprobe).
const BundledDir = "ffmpeg"

// bundledRoot returns the folder the bundled tools would be in.
func bundledRoot() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Join(filepath.Dir(exe), BundledDir)
}

// Bundled returns the path of a tool ("ffmpeg", "ffprobe") shipped with
// Muncher, or "" when this copy of Muncher has none.
func Bundled(name string) string {
	root := bundledRoot()
	if root == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(root, name)
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
		return p
	}
	return ""
}

// IsBundled reports whether path is one of the tools shipped with Muncher.
func IsBundled(path string) bool {
	root := bundledRoot()
	return path != "" && root != "" && filepath.Dir(filepath.Clean(path)) == root
}
