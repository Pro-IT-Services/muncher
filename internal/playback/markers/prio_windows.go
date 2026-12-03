//go:build windows

package markers

import (
	"os/exec"
	"syscall"
)

// belowNormal is BELOW_NORMAL_PRIORITY_CLASS.
const belowNormal = 0x00004000

// lowPriority starts FFmpeg below normal priority: analysis never slows
// anything else down.
func lowPriority(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= belowNormal
}

func lowerStarted(*exec.Cmd) {}
