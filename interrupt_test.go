package qac

import (
	"context"
	"errors"
	"testing"
	"time"
)

// cancelingExecutor cancels the execution while running the given command.
type cancelingExecutor struct {
	trackingExecutor
	on     string
	cancel context.CancelFunc
}

func (e *cancelingExecutor) execute(c Command) executionResult {
	if c.Exe == e.on {
		e.cancel()
	}
	return e.trackingExecutor.execute(c)
}

func TestWithContext_StopsAndRunsTeardown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := &cancelingExecutor{on: "first", cancel: cancel}
	plan := NewPlan().
		Teardown(Cmd("plan-teardown")).
		Spec("a", NewSpec().Command(Cmd("first")).Teardown(Cmd("spec-teardown"))).
		Spec("b", NewSpec().Command(Cmd("second"))).
		Build()
	report := newLauncher(e).Execute(plan, WithContext(ctx))
	if !e.wasExecuted("spec-teardown") || !e.wasExecuted("plan-teardown") {
		t.Errorf("teardowns must run, executed: %v", e.executed)
	}
	if e.wasExecuted("second") {
		t.Error("no other spec must run after the interruption")
	}
	if errs := report.AllErrors(); len(errs) != 1 || !errors.Is(errs[0], context.Canceled) {
		t.Errorf("expected the interruption to be reported, got %v", errs)
	}
}

func TestWithContext_KillsRunningCommand(t *testing.T) {
	sleep := Command{Cli: "sleep 30; echo done"}
	if isWindows() {
		sleep.Cli = "ping -n 30 127.0.0.1"
	}
	for _, timeout := range []string{"", "20s"} {
		sleep.Timeout = timeout
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		start := time.Now()
		report := NewLauncher().Execute(NewPlan().Spec("a", NewSpec().Command(sleep).Retries(3)).Build(), WithContext(ctx))
		cancel()
		if elapsed := time.Since(start); elapsed > 10*time.Second {
			t.Errorf("timeout %q: command not interrupted, took %s", timeout, elapsed)
		}
		if report.Success() || report.Blocks()[0].TimedOut() {
			t.Errorf("timeout %q: expected an interruption, got %v", timeout, report.AllErrors())
		}
	}
}
