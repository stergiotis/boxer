//go:build unix

package streamegress

import (
	"os/exec"
	"syscall"
)

// withoutTerminal starts cmd in a session of its own, which has no terminal
// even if this process was started from one.
func withoutTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
