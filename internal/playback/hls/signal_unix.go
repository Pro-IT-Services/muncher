//go:build unix

package hls

import (
	"os"
	"syscall"
)

// pause stops FFmpeg without killing it (it keeps its place).
func pause(p *os.Process) bool { return p.Signal(syscall.SIGSTOP) == nil }

func resume(p *os.Process) { _ = p.Signal(syscall.SIGCONT) }
