package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enr/qac"
)

func TestRun(t *testing.T) {
	ok, ko, invalid := "testdata/ok.yaml", "testdata/ko.yaml", "testdata/invalid.yaml"
	tests := []struct {
		name   string
		args   []string
		exit   int
		stdout string // expected substring; "" means no output at all
		stderr string
	}{
		{"success", []string{ok}, 0, "2 passed (", ""},
		{"check command", []string{"check", ok}, 0, "2 passed (", ""},
		{"failure", []string{ko}, 2, "1 passed, 1 failed (", ""},
		{"failure in second file", []string{ok, ko}, 2, "\ntestdata/ko.yaml\n", ""},
		{"failure in first file", []string{ko, ok}, 2, "\ntestdata/ok.yaml\n", ""},
		{"invalid plan wins over failure", []string{ko, invalid}, 1, "✗ wrong", "comand"},
		{"missing file", []string{"nope.yaml"}, 1, "", "nope.yaml"},
		{"no args", nil, 1, "", "missing file"},
		{"check without args", []string{"check"}, 1, "", "missing file"},
		{"unknown option", []string{"--nope", ok}, 1, "", "-nope"},
		{"unknown option after file", []string{ok, "--nope"}, 1, "", "-nope"},
		{"empty tags", []string{"--tags", "", ok}, 1, "", "no tag"},
		{"unknown tag", []string{"--tags", "nope", ok}, 1, "", "no spec with tags: nope"},
		{"plan without specs", []string{"testdata/empty.yaml"}, 1, "", "has no specs"},
		{"help command", []string{"help"}, 0, "Usage:", ""},
		{"quiet success", []string{"-q", ok}, 0, "", ""},
		{"quiet failure", []string{"--quiet", ko}, 2, "", "[wrong] stdout"},
		{"tags", []string{"--tags", "fast", ok}, 0, "1 passed, 1 skipped (", ""},
		{"skip tags after file", []string{ko, "--skip-tags", "other,wrong"}, 0, "1 passed, 1 skipped (", ""},
		{"fail fast", []string{"--fail-fast", ko}, 2, "1 failed, 1 not run (", ""},
		{"dry run", []string{"--dry-run", ko}, 0, "  • wrong would execute: echo hello", ""},
		{"color", []string{"--color", "always", ok}, 0, "\x1b[32m✓\x1b[0m hello", ""},
		{"no color by default", []string{ok}, 0, "  ✓ hello", ""},
		{"wrong color", []string{"--color", "red", ok}, 1, "", "invalid value"},
		{"list", []string{"--list", "--tags", "slow", ok}, 0, "bye", ""},
		{"list and dry run", []string{"--list", "--dry-run", ok}, 1, "", "mutually exclusive"},
		{"help", []string{"--help"}, 0, "Usage:", ""},
		{"version", []string{"--version"}, 0, "qac version ", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if exit := run(context.Background(), tt.args, &stdout, &stderr); exit != tt.exit {
				t.Errorf("exit: got %d, want %d", exit, tt.exit)
			}
			checkOutput(t, "stdout", stdout.String(), tt.stdout)
			checkOutput(t, "stderr", stderr.String(), tt.stderr)
		})
	}
}

func checkOutput(t *testing.T, name, got, want string) {
	t.Helper()
	if want == "" && got != "" {
		t.Errorf("%s: expected empty, got %q", name, got)
	}
	if !strings.Contains(got, want) {
		t.Errorf("%s: %q not found in %q", name, want, got)
	}
}

func TestEndToEnd(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "qac.exe") // the extension is harmless on Unix
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	t.Setenv("QAC_BIN", bin)
	qac.NewLauncher().ExecuteFileT(t, "testdata/self.yaml")
}

func TestPrinter_Failures(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.yaml")
	content := `
teardown: [{cli: exit 3}]
specs:
  status:
    command: {cli: "echo reason>&2&& exit 4"}
  cleanup:
    command: {cli: echo ok}
    teardown: [{cli: exit 5}]
  missing:
    preconditions: {fs: [{file: nope}]}
    command: {cli: echo ok}
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if exit := run(context.Background(), []string{path}, &stdout, &stderr); exit != exitPlanFailed {
		t.Errorf("exit: got %d", exit)
	}
	for _, want := range []string{
		"      stderr:\n      │ reason\n",
		"nope should exist but does not",
		"Failures:\n  ✗ " + path + " › status\n  ✗ " + path + " › cleanup teardown\n  ✗ " + path + " › missing\n  ✗ " + path + " › teardown\n",
		"1 passed, 2 failed (",
	} {
		checkOutput(t, "stdout", stdout.String(), want)
	}
}

func TestPrinter_ShowsRunningSpec(t *testing.T) {
	var out bytes.Buffer
	p := newPrinter(&out, "never", false)
	p.animated = true
	p.specStarted(&qac.ReportBlock{})
	time.Sleep(250 * time.Millisecond)
	p.blockDone(&qac.ReportBlock{})
	checkOutput(t, "stdout", out.String(), "\r\x1b[K  ⠋ [0/0]")
	if !strings.HasSuffix(out.String(), "\r\x1b[K") {
		t.Errorf("the line of the running spec is not cleared: %q", out.String())
	}
}
