package qac

import (
	"os/exec"
	"strconv"
)

// configureTreeKill makes the cancellation of cmd terminate the whole process
// tree rather than just the direct child.
func configureTreeKill(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if err := killTree(cmd); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}

func killTree(cmd *exec.Cmd) error {
	return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
}
