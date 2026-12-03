//go:build !(linux || darwin || freebsd || netbsd || openbsd || windows)

package markers

import "os/exec"

func lowPriority(*exec.Cmd)  {}
func lowerStarted(*exec.Cmd) {}
