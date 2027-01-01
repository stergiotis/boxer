//go:build !unix

package streamegress

import "os/exec"

func withoutTerminal(cmd *exec.Cmd) {}
