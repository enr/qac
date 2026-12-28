//go:build !windows

package qac

import (
	"os/exec"
	"syscall"
)

// configureTreeKill makes the cancellation of cmd terminate the whole process
// tree: the command is started in its own process group, which is then killed.
func configureTreeKill(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killTree(cmd) }
}

func killTree(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
