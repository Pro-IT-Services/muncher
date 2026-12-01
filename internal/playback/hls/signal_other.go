//go:build !unix

package hls

import "os"

// Pausing a process is not available here; FFmpeg simply runs to the end.
func pause(*os.Process) bool { return false }

func resume(*os.Process) {}
