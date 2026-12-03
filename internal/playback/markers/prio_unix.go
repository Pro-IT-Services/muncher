//go:build linux || darwin || freebsd || netbsd || openbsd

package markers

import (
	"os/exec"
	"syscall"
)

func lowPriority(*exec.Cmd) {}

// lowerStarted gives a started FFmpeg the lowest CPU priority but one:
// analysis never slows anything else down, and has the machine to itself
// when nothing else runs.
func lowerStarted(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, 15)
	}
}
