//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestInterrupt_RunsTeardown(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "qac")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	plan := filepath.Join(dir, "plan.yaml")
	content := "teardown: [{cli: touch done}]\nspecs: {a: {command: {cli: 'touch started; sleep 30; true', timeout: 1m}}}\n"
	if err := os.WriteFile(plan, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, plan)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; !exists(filepath.Join(dir, "started")); i++ {
		if i > 500 {
			_ = cmd.Process.Kill()
			t.Fatal("command not started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Signal(os.Interrupt)
	var exitErr *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exitErr) || exitErr.ExitCode() != exitInterrupted {
		t.Errorf("expected exit status %d, got %v", exitInterrupted, err)
	}
	if !exists(filepath.Join(dir, "done")) {
		t.Error("teardown not executed")
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
