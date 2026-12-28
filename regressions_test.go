package qac

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func failingSetupPlan() TestPlan {
	return NewPlan().
		Spec("broken", NewSpec().Setup(ShellCmd("exit 1")).Command(ShellCmd("echo a"))).
		Spec("next", NewSpec().Command(ShellCmd("echo b"))).
		Build()
}

func TestSetupFailure_SpecIsFailedNotSkipped(t *testing.T) {
	report := NewLauncher().Execute(failingSetupPlan())
	if got := report.FailedSpecs(); !reflect.DeepEqual(got, []string{"broken"}) {
		t.Errorf("FailedSpecs: got %v", got)
	}
	if got := report.Summary(); got != "1/2 specs passed" {
		t.Errorf("Summary: got %q", got)
	}
}

func TestSetupFailure_StopsWithFailFast(t *testing.T) {
	report := NewLauncher().Execute(failingSetupPlan(), FailFast())
	for _, b := range report.Blocks() {
		if b.Phase() == "next" {
			t.Error("spec after a failed setup must not run with FailFast")
		}
	}
}

func TestSetupFailure_IsRetried(t *testing.T) {
	dir := t.TempDir()
	// The setup fails while its working dir is missing; the teardown of the first
	// attempt creates it.
	parent := filepath.Join(dir, "parent")
	spec := NewSpec().
		Setup(Command{Exe: "go", Args: []string{"env", "GOOS"}, WorkingDir: parent}).
		Teardown(Command{Cli: "mkdir parent", WorkingDir: dir}).
		Command(ShellCmd("echo ok")).
		Retries(1).
		Build()
	// The teardown of the last attempt fails (the directory exists), so only the
	// outcome of the spec is checked.
	report := NewLauncher().Execute(NewPlan().Spec("s", spec).Build())
	if got := report.FailedSpecs(); len(got) != 0 {
		t.Errorf("expected the second attempt to pass, failed: %v", report.AllErrors())
	}
}

func TestFileEquals_VeryLongLines(t *testing.T) {
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")
	long := strings.Repeat("x", 200_000)
	writeTestFile(t, a, long+"\nend\n")
	writeTestFile(t, b, long+"\r\nend")
	writeTestFile(t, c, long+"y\nend\n")
	if errs := verifyFilesEqualText(a, b); len(errs) != 0 {
		t.Errorf("expected equal files, got %d errors", len(errs))
	}
	if errs := verifyFilesEqualText(a, c); len(errs) != 1 {
		t.Errorf("expected 1 error, got %d", len(errs))
	}
}

func TestReadLines(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	for content, want := range map[string][]string{
		"":         nil,
		"\n":       {""},
		"a":        {"a"},
		"a\n":      {"a"},
		"a\n\n":    {"a", ""},
		"a\r\nb\r": {"a", "b"},
	} {
		writeTestFile(t, f, content)
		got, err := readLines(f)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q, want %q", content, got, want)
		}
	}
}

func TestLoadFile_ResolvesPathsFromPlanDirectory(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "near.txt"), "x")
	path := filepath.Join(dir, "plan.yaml")
	writeTestFile(t, path, "specs:\n  a:\n    command: {cli: echo a}\n    expectations: {fs: [{file: near.txt}]}\n")
	plan, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	NewLauncher().ExecuteT(t, plan)
	if _, err := LoadFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("expected an error for a missing file")
	}
}
