package qac

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// loadTestPlan writes the given files (path, content, ...) and loads the first one.
func loadTestPlan(t *testing.T, files ...string) (TestPlan, error) {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(files); i += 2 {
		writeTestFile(t, filepath.Join(dir, files[i]), files[i+1])
	}
	return LoadFile(filepath.Join(dir, files[0]))
}

func mustLoad(t *testing.T, files ...string) TestPlan {
	t.Helper()
	plan, err := loadTestPlan(t, files...)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestOutput_EmptyChecks(t *testing.T) {
	for _, tt := range []struct {
		assertion, output string
		success           bool
	}{
		{`is_empty: false`, "", false},
		{`is_empty: false`, "x", true},
		{`is_empty: true`, "x", false},
		{`equals_to: ""`, "x", false},
		{`equals_to: ""`, "", true},
		{`equals_to: ${nothing}`, "x", false},
		{`equals_to:`, "x", true}, // null: not specified
	} {
		plan := mustLoad(t, "p.yaml", "vars: {nothing: ''}\nspecs:\n  a:\n    command: {exe: x}\n    expectations:\n      output:\n        stdout:\n          "+tt.assertion+"\n")
		report := newLauncher(&fixedValueExecutor{success: true, stdout: tt.output}).Execute(plan)
		if report.Success() != tt.success {
			t.Errorf("%s with output %q: success %t, errors %v", tt.assertion, tt.output, report.Success(), report.AllErrors())
		}
	}
	if _, err := loadTestPlan(t, "p.yaml", "specs: {a: {expectations: {output: {stdout: {equals_to: '', is_empty: false}}}}}"); err == nil {
		t.Error("expected an error for conflicting assertions")
	}
}

func TestCommandNotStarted_AlwaysFails(t *testing.T) {
	for _, timeout := range []string{"", "5s"} {
		for _, status := range []StatusAssertion{
			{}, {EqualsTo: Int(1)}, {EqualsTo: Int(-1)}, {GreaterThan: Int(0)}, {LessThan: Int(1)},
		} {
			spec := Spec{
				Command:      Command{Exe: "qac-no-such-executable", Timeout: timeout},
				Expectations: Expectations{StatusAssertion: status},
			}
			report := NewLauncher().Execute(TestPlan{Specs: map[string]Spec{"a": spec}})
			if report.Success() {
				t.Errorf("timeout %q, status %+v: a command that cannot start must fail", timeout, status)
			}
		}
	}
	// A command that starts and exits with an error is still acceptable.
	for _, timeout := range []string{"", "5s"} {
		NewLauncher().ExecuteT(t, NewPlan().
			Spec("a", NewSpec().Command(Command{Cli: "exit 1", Timeout: timeout}).ExpectStatus(1)).Build())
	}
}

func TestInvalidTimeout_IsConfigError(t *testing.T) {
	for _, timeout := range []string{"5 seconds", "-1s"} {
		tracking := &trackingExecutor{}
		plan := NewPlan().Spec("a", NewSpec().Command(Command{Exe: "x", Timeout: timeout})).Build()
		if newLauncher(tracking).Execute(plan).Success() || tracking.wasExecuted("x") {
			t.Errorf("%q: expected an error without executing the command", timeout)
		}
		if NewLauncher().DryRun(plan).Success() {
			t.Errorf("%q: expected an error from DryRun", timeout)
		}
	}
}

func TestDryRun_ValidatesExpectations(t *testing.T) {
	for name, e := range map[string]Expectations{
		"regex":    {OutputAssertions: OutputAssertions{Stderr: OutputAssertion{NotMatches: "("}}},
		"fs regex": {FileSystemAssertions: []FileSystemAssertion{{File: "f", ContainsMatching: "("}}},
		"fs":       {FileSystemAssertions: []FileSystemAssertion{{}}},
		"duration": {DurationAssertion: DurationAssertion{Max: "soon"}},
	} {
		plan := TestPlan{Specs: map[string]Spec{"a": {Command: Command{Exe: "x"}, Expectations: e}}}
		if NewLauncher().DryRun(plan).Success() {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestFileSystemAssertions_Strict(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "f"), "x")
	for name, a := range map[string]FileSystemAssertion{
		"directory as file":     {File: dir},
		"nothing":               {Exists: Bool(true)},
		"ext on directory":      {Directory: dir, Extension: FileExtension{Unix: ".x", Windows: ".x"}},
		"contains_exactly none": {Directory: dir, ContainsExactly: []string{}},
	} {
		plan := TestPlan{Preconditions: Preconditions{FileSystemAssertions: []FileSystemAssertion{a}}}
		if NewLauncher().Execute(plan).Success() {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestLoad_DuplicatesRejected(t *testing.T) {
	for want, content := range map[string]string{
		`line 3: spec "a" already defined`:      "specs:\n  a: {command: {cli: x}}\n  a: {command: {cli: y}}\n",
		`line 2: field "specs" already defined`: "specs: {}\nspecs: {}\n",
		"line 5: field wrong not found in type": "specs:\n  a:\n    command:\n      cli: x\n      wrong: 1\n",
		"line 4: field wrong not found in type": "specs:\n  a:\n    setup:\n      - {cli: x, wrong: 1}\n",
		"the plan is empty":                     "# nothing\n",
	} {
		if _, err := loadTestPlan(t, "p.yaml", content); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q, got %v", want, err)
		}
	}
}

func TestLoad_AnchorsAcrossSpecs(t *testing.T) {
	plan := mustLoad(t, "p.yaml", `
specs:
  a:
    command: &cmd {exe: tool, args: [x]}
    expectations: &exp {status: {equals_to: 0}}
  b:
    command: *cmd
    expectations: *exp
  c:
    command:
      <<: *cmd
      args: [y]
`)
	if !reflect.DeepEqual(plan.Specs["a"].Command, plan.Specs["b"].Command) || plan.Specs["b"].Expectations.StatusAssertion.EqualsTo == nil {
		t.Errorf("alias not resolved: %+v", plan.Specs["b"])
	}
	if c := plan.Specs["c"].Command; c.Exe != "tool" || !reflect.DeepEqual(c.Args, []string{"y"}) {
		t.Errorf("merge key not applied: %+v", c)
	}
	if _, err := loadTestPlan(t, "p.yaml", "specs:\n  a:\n    command: &c {cli: x}\n  b:\n    command:\n      <<: {nope: 1}\n"); err == nil {
		t.Error("expected an error for an unknown merged field")
	}
}

func TestVars_ValuesDoNotAlterStructure(t *testing.T) {
	t.Setenv("QAC_TEST_WEIRD", `C:\dir # "x": y`)
	plan := mustLoad(t, "p.yaml", `
vars:
  msg: "a: b # c"
  code: 3
  nested: <${msg}>
  loop: ${loop}
specs:
  a:
    command: {exe: echo, args: [${msg}, "${nested}", ${env.QAC_TEST_WEIRD}, ${loop}, "${undefined}"]}
    expectations: {status: {equals_to: ${code}}}
`)
	want := []string{"a: b # c", "<a: b # c>", `C:\dir # "x": y`, "${loop}", "${undefined}"}
	if got := plan.Specs["a"].Command.Args; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := plan.Specs["a"].Expectations.StatusAssertion.EqualsTo; got == nil || *got != 3 {
		t.Errorf("numeric variable: got %v", got)
	}
}

func TestVars_SharedWithIncludes(t *testing.T) {
	plan := mustLoad(t,
		"main.yaml", "include: [\"${file}.yaml\"]\nvars: {name: main, file: inc}\nspecs: {a: {command: {cli: \"${only_inc} ${name}\"}}}\n",
		"inc.yaml", "vars: {name: inc, only_inc: default}\nspecs: {b: {command: {cli: \"${name}\"}}}\n")
	if got := plan.Specs["a"].Command.Cli; got != "default main" {
		t.Errorf("included variable not available: %q", got)
	}
	if got := plan.Specs["b"].Command.Cli; got != "main" {
		t.Errorf("main plan must override the included variable: %q", got)
	}
}

func TestInclude_OrderAndDuplicates(t *testing.T) {
	step := func(name string) string {
		return "setup: [{cli: " + name + "}]\nteardown: [{cli: " + name + "}]\npreconditions: {fs: [{file: " + name + "}]}\n"
	}
	plan := mustLoad(t,
		"main.yaml", "include: [s1.yaml, s2.yaml]\n"+step("main"),
		"s1.yaml", "include: [common.yaml]\n"+step("s1"),
		"s2.yaml", "include: [common.yaml]\n"+step("s2"),
		"common.yaml", step("common"))
	names := func(cmds []Command) (out []string) {
		for _, c := range cmds {
			out = append(out, c.Cli)
		}
		return out
	}
	if got, want := names(plan.Setup), []string{"common", "s1", "s2", "main"}; !reflect.DeepEqual(got, want) {
		t.Errorf("setup: got %v, want %v", got, want)
	}
	if got, want := names(plan.Teardown), []string{"main", "s1", "common", "s2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("teardown: got %v, want %v", got, want)
	}
	if got := plan.Preconditions.FileSystemAssertions; len(got) != 4 || got[0].File != "common" || got[3].File != "main" {
		t.Errorf("preconditions: %v", got)
	}
}

func TestBuilder_VarsAreReplaced(t *testing.T) {
	tracking := &trackingExecutor{}
	plan := NewPlan().Var("bin", "tool").
		Setup(Cmd("${bin}-setup")).
		Spec("a", NewSpec().Command(Cmd("${bin}"))).
		Build()
	newLauncher(tracking).ExecuteT(t, plan)
	if !tracking.wasExecuted("tool") || !tracking.wasExecuted("tool-setup") {
		t.Errorf("executed: %v", tracking.executed)
	}
	if plan.Specs["a"].Command.Exe != "${bin}" {
		t.Error("the plan passed by the caller must not be modified")
	}
}

func TestBuilder_Spec(t *testing.T) {
	plan := NewPlan().Spec("a", NewSpec()).Spec("a", NewSpec().Description("second")).Build()
	if got := NewLauncher().ListSpecs(plan); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("replaced spec listed more than once: %v", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("expected a panic for an unsupported type")
		}
	}()
	NewPlan().Spec("a", Cmd("echo"))
}

func TestPlainMap_RunsInNameOrder(t *testing.T) {
	plan := TestPlan{Specs: map[string]Spec{"c": {}, "a": {}, "b": {}}}
	for i := 0; i < 10; i++ {
		if got := NewLauncher().ListSpecs(plan); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
			t.Fatalf("got %v", got)
		}
	}
}
