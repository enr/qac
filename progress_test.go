package qac

import (
	"reflect"
	"strings"
	"testing"
)

func TestWithProgress(t *testing.T) {
	plan := mustLoad(t, "plan.yaml", `
teardown: [{cli: exit 1}]
specs:
  first: {command: {cli: echo one}}
  second: {skip: true, command: {cli: echo two}}
  third: {preconditions: {fs: [{file: nope}]}, command: {cli: echo three}}
`)
	var events []string
	report := NewLauncher().Execute(plan, WithProgress(Progress{
		SpecStarted: func(b *ReportBlock) {
			events = append(events, "start "+b.SpecName())
		},
		BlockDone: func(b *ReportBlock) {
			events = append(events, "done "+b.Phase()+"|"+b.SpecName()+"|"+strings.TrimSpace(b.Stdout()))
		},
	}))
	want := []string{
		"start first", "done first|first|one",
		"start second", "done second|second|",
		"start third", "done third|third|", "done third preconditions|third|",
		"done teardown||",
	}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("events:\n got %q\nwant %q", events, want)
	}
	if len(report.Blocks()) != 5 {
		t.Errorf("blocks: got %d", len(report.Blocks()))
	}
}

func TestUnmetPreconditions_FailTheSpec(t *testing.T) {
	plan := mustLoad(t, "plan.yaml", `
specs:
  first: {preconditions: {fs: [{file: nope}]}, command: {cli: echo one}}
  second: {command: {cli: echo two}}
`)
	report := NewLauncher().Execute(plan, FailFast())
	if got := report.FailedSpecs(); !reflect.DeepEqual(got, []string{"first"}) {
		t.Errorf("failed specs: got %q", got)
	}
	for _, b := range report.Blocks() {
		if b.SpecName() == "second" {
			t.Error("second should not run after a failure")
		}
	}
}

// The names of the specs are free: they must not be confused with the phases of
// the plan or of other specs.
func TestSpecNames_DoNotCollideWithPhases(t *testing.T) {
	plan := mustLoad(t, "plan.yaml", `
teardown: [{cli: exit 1}]
specs:
  teardown: {command: {cli: echo one}}
  a: {command: {cli: echo two}, teardown: [{cli: exit 1}]}
  a teardown: {command: {cli: echo three}}
`)
	report := NewLauncher().Execute(plan)
	if got := report.FailedSpecs(); len(got) != 0 {
		t.Errorf("failed specs: got %q", got)
	}
	if got := len(report.Blocks()); got != 5 {
		t.Errorf("blocks: got %d, want 5", got)
	}
}

func TestDifferenceHint(t *testing.T) {
	for _, tc := range []struct{ actual, expected, want string }{
		{"a ", "a", "not equal to the expected text\n  expected: \"a\"\n  actual:   \"a \""},
		{"a\nb", "a\nc", "not equal to the expected text, first difference at line 2\n  expected: \"c\"\n  actual:   \"b\""},
		{"a", "a\nb", "not equal to the expected text, first difference at line 2\n  expected: \"b\"\n  actual:   (end of text)"},
	} {
		if got := differenceHint(tc.actual, tc.expected); got != tc.want {
			t.Errorf("%q, %q: got\n%s\nwant\n%s", tc.actual, tc.expected, got, tc.want)
		}
	}
}
