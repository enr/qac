package main

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
		{"success", []string{ok}, 0, "2/2 specs passed", ""},
		{"check command", []string{"check", ok}, 0, "2/2 specs passed", ""},
		{"failure", []string{ko}, 2, "1/2 specs passed", "plan testdata/ko.yaml failed: 1 errors"},
		{"failure in second file", []string{ok, ko}, 2, "=== testdata/ko.yaml", "ko.yaml failed"},
		{"failure in first file", []string{ko, ok}, 2, "=== testdata/ok.yaml", "ko.yaml failed"},
		{"invalid plan wins over failure", []string{ko, invalid}, 1, "KO", "comand"},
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
		{"tags", []string{"--tags", "fast", ok}, 0, "1/2 specs passed (1 skipped)", ""},
		{"skip tags after file", []string{ko, "--skip-tags", "other,wrong"}, 0, "(1 skipped)", ""},
		{"fail fast", []string{"--fail-fast", ko}, 2, "0/1 specs passed", "failed"},
		{"dry run", []string{"--dry-run", ko}, 0, "would execute: echo hello", ""},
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
