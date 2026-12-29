package qac

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func isWindows() bool { return runtime.GOOS == "windows" }

func TestOutput_LineEndings(t *testing.T) {
	expected := filepath.Join(t.TempDir(), "expected")
	writeTestFile(t, expected, "a\r\n  b  \r\nc\r\n")
	for _, a := range []OutputAssertion{
		{EqualsTo: "a\n  b  \nc\n"},
		{EqualsToFile: expected},
		{ContainsLine: "a"},
		{ContainsLine: "b"},
		{ContainsAll: []string{"b  \nc"}},
	} {
		for _, output := range []string{"a\r\n  b  \r\nc\r\n", "a\n  b  \nc\n"} {
			plan := TestPlan{Specs: map[string]Spec{"s": {
				Command:      Command{Exe: "x"},
				Expectations: Expectations{OutputAssertions: OutputAssertions{Stdout: a}},
			}}}
			newLauncher(&fixedValueExecutor{success: true, stdout: output}).ExecuteT(t, plan)
		}
	}
}

func TestStatus_TerminatedBySignalIsNotLessThan(t *testing.T) {
	a := StatusAssertion{LessThan: Int(1)}
	r := a.verify(planContext{commandResult: executionResult{exitCode: -1, err: errors.New("signal: killed")}})
	if r.Success() {
		t.Error("a command terminated by a signal must not satisfy less_than")
	}
}

func TestLauncher_ZeroValue(t *testing.T) {
	(&Launcher{}).ExecuteT(t, NewPlan().Spec("a", NewSpec().Command(ShellCmd("echo a"))).Build())
}

func TestExecutionOrder_FollowsChangesToSpecs(t *testing.T) {
	plan := mustLoad(t, "p.yaml", "specs: {z: {}, b: {}, removed: {}}")
	delete(plan.Specs, "removed")
	plan.Specs["d"] = Spec{}
	plan.Specs["c"] = Spec{}
	if got, want := plan.executionOrder(), []string{"z", "b", "c", "d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestLoad_MultipleDocumentsRejected(t *testing.T) {
	if _, err := loadTestPlan(t, "p.yaml", "specs: {}\n---\nspecs: {}\n"); err == nil {
		t.Error("expected an error: the second document would be ignored")
	}
	mustLoad(t, "p.yaml", "---\nspecs: {}\n...\n")
}

func TestPrecondition_KeepsErrorKind(t *testing.T) {
	plan := TestPlan{Preconditions: Preconditions{FileSystemAssertions: []FileSystemAssertion{{File: "missing-file"}}}}
	var qe *Error
	if errs := NewLauncher().Execute(plan).AllErrors(); len(errs) != 1 || !errors.As(errs[0], &qe) {
		t.Errorf("expected a *qac.Error, got %v", errs)
	}
}

func TestDirectory_ThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "f"), "x")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("symbolic links not available:", err)
	}
	a := DirectoryAssertion{Path: link, ContainsExactly: []string{"f"}, EqualsTo: dir}
	if r := a.verify(planContext{}); !r.Success() {
		t.Errorf("unexpected errors: %v", r.Errors())
	}
}

func TestResolvePath_TildeInName(t *testing.T) {
	base := t.TempDir()
	got, err := resolvePath("~backup", planContext{basedir: base})
	if err != nil || got != filepath.Join(base, "~backup") {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestMessages_DoNotSplitCharacters(t *testing.T) {
	text := "a" + strings.Repeat("è", 400)
	for _, s := range []string{snippet(text), snippetTail("è" + text + "b"), contextHint(text, "zz"), contextHint("aa"+text, "zz")} {
		if !utf8.ValidString(s) {
			t.Errorf("invalid UTF-8: %q", s)
		}
	}
}

func TestDryRun_MissingCommand(t *testing.T) {
	if NewLauncher().DryRun(NewPlan().Spec("a", NewSpec()).Build()).Success() {
		t.Error("expected an error for a spec without command")
	}
}
