package qac

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enr/go-files/files"
)

type planContext struct {
	basedir       string
	commandResult executionResult
	currentSpec   Spec
	// ctx is nil when the execution cannot be interrupted.
	ctx context.Context
}

// interrupted returns whether the execution has been cancelled.
func (c planContext) interrupted() bool {
	return c.ctx != nil && c.ctx.Err() != nil
}

// uninterruptible returns the context to use for teardowns.
func (c planContext) uninterruptible() planContext {
	c.ctx = nil
	return c
}

// useful for tests
func newLauncher(e executor) *Launcher {
	return &Launcher{
		executor: e,
	}
}

// NewLauncher creates a default implementation for Launcher.
func NewLauncher() *Launcher {
	return &Launcher{
		executor: &runcmdExecutor{},
	}
}

// Launcher checks the results respect expectations. The zero value is ready to use.
type Launcher struct {
	executor executor
}

func (l *Launcher) run(cmd Command, ctx planContext) executionResult {
	cmd.ctx = ctx.ctx
	if l.executor == nil {
		return (&runcmdExecutor{}).execute(cmd)
	}
	return l.executor.execute(cmd)
}

// LoadFile reads the YAML test plan at path, resolving variables and includes,
// without running it. The returned plan can be passed to Execute, DryRun and
// ListSpecs; relative paths are resolved from the directory containing the file.
func LoadFile(path string) (TestPlan, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return TestPlan{}, fmt.Errorf("resolving path %q: %w", path, err)
	}
	plan, err := loadPlanFile(absPath, make(map[string]bool))
	if err != nil {
		return TestPlan{}, fmt.Errorf("parsing test plan %q: %w", path, err)
	}
	plan.basedir = filepath.Dir(absPath)
	return plan, nil
}

// ExecuteFile loads a test plan from path and runs it.
// Returns a non-nil error when the file cannot be read or parsed; spec-level
// failures are recorded in the report and do not cause an error return.
func (l *Launcher) ExecuteFile(path string, opts ...RunOption) (*TestExecutionReport, error) {
	cfg := applyOptions(opts)
	plan, err := LoadFile(path)
	if err != nil {
		return nil, err
	}
	context := planContext{basedir: plan.basedir}
	return l.execute(plan, context, cfg), nil
}

// ExecuteFileT loads the YAML plan at path, runs all specs, and integrates
// with Go's testing.TB: load and parse errors call t.Fatalf (stopping the
// test immediately); each spec failure calls t.Errorf. The returned report
// is never nil.
// Pass RunOption values (WithTags, SkipTags, FailFast) to filter specs.
// It is the idiomatic single-line form for Go tests:
//
//	qac.NewLauncher().ExecuteFileT(t, "plan.yaml")
func (l *Launcher) ExecuteFileT(t testing.TB, path string, opts ...RunOption) *TestExecutionReport {
	t.Helper()
	report, err := l.ExecuteFile(path, opts...)
	if err != nil {
		t.Fatalf("qac: cannot load plan: %v", err)
		return nil
	}
	for _, e := range report.AllErrors() {
		t.Errorf("qac: %v", e)
	}
	return report
}

// ExecuteT runs plan and integrates with Go's testing.TB: each spec failure
// calls t.Errorf. The returned report is never nil.
// Pass RunOption values (WithTags, SkipTags, FailFast) to filter specs.
// It is the idiomatic single-line form when constructing plans in Go:
//
//	qac.NewLauncher().ExecuteT(t, plan)
func (l *Launcher) ExecuteT(t testing.TB, plan TestPlan, opts ...RunOption) *TestExecutionReport {
	t.Helper()
	report := l.Execute(plan, opts...)
	for _, e := range report.AllErrors() {
		t.Errorf("qac: %v", e)
	}
	return report
}

// Execute runs all specs in plan and returns a report of the results.
// The report is never nil; spec-level failures are recorded inside it and do
// not cause an error return. Pass RunOption values (WithTags, SkipTags,
// FailFast) to control which specs run.
// For use in Go tests prefer ExecuteT, which forwards spec failures to t.Errorf.
func (l *Launcher) Execute(plan TestPlan, opts ...RunOption) *TestExecutionReport {
	cfg := applyOptions(opts)
	report := &TestExecutionReport{}
	basedir, err := os.Getwd()
	if err != nil {
		report.addEntryAsError("load", asInfraError(fmt.Errorf("getting working directory: %w", err)))
		return report
	}
	if plan.basedir != "" {
		basedir = plan.basedir
	}
	context := planContext{basedir: basedir}
	return l.execute(expandPlan(plan), context, cfg)
}

func (l *Launcher) execute(plan TestPlan, context planContext, cfg runConfig) *TestExecutionReport {
	report := &TestExecutionReport{}
	if cfg.ctx.Done() != nil {
		context.ctx = cfg.ctx
	}
	notified := 0
	notify := func() {
		for ; notified < len(report.blocks); notified++ {
			if cfg.progress.BlockDone != nil {
				cfg.progress.BlockDone(report.blocks[notified])
			}
		}
	}
	defer notify() // after the teardown

	// Plan teardown always runs at the end, even if preconditions, setup or specs fail.
	if len(plan.Teardown) > 0 {
		defer l.runCommands(plan.Teardown, "teardown", context.uninterruptible(), report, false)
	}

	preconditions := plan.Preconditions
	proceed, _, _ := l.verifyPreconditions(preconditions, context, report)
	if !proceed {
		report.addEntryInfo("preconditions", "plan execution stopped")
		return report
	}

	// Plan setup: stop specs (but not teardown) on first failure.
	if len(plan.Setup) > 0 {
		if !l.runCommands(plan.Setup, "setup", context, report, true) {
			return report
		}
	}

	notify()
	order := plan.executionOrder()
	numSpecs := len(order)
	for i, key := range order {
		if context.interrupted() {
			break
		}
		spec := plan.Specs[key]
		spec.id = key
		phase := specPhase(spec)
		start := time.Now()
		block := report.openBlock(phase, i+1, numSpecs, start)
		skipped := false
		if reason := tagSkipReason(spec, cfg); reason != "" {
			report.addEntrySkipped(phase, reason)
			skipped = true
		} else {
			context.currentSpec = spec
			block.name = key
			if cfg.progress.SpecStarted != nil {
				cfg.progress.SpecStarted(block)
			}
			l.executeSpecWithRetries(context, report)
		}
		report.closeBlock(phase, time.Since(start))
		for _, b := range report.blocks[notified:] {
			b.name = key
		}
		notify()
		if cfg.failFast && !skipped && block.Failed() {
			break
		}
	}
	if context.interrupted() {
		report.addEntryAsError("interrupted", asInfraError(fmt.Errorf("execution interrupted: %w", context.ctx.Err())))
	}
	return report
}

// runCommands runs each command in order, reporting failures into the given phase.
// If stopOnFailure is true it returns false on the first failed command; otherwise
// it runs all commands and returns whether all succeeded.
func (l *Launcher) runCommands(commands []Command, phase string, ctx planContext, report *TestExecutionReport, stopOnFailure bool) bool {
	allOk := true
	for _, cmd := range commands {
		if err := validateCommand(cmd); err != nil {
			report.addEntryAsError(phase, asConfigError(err))
			allOk = false
			if stopOnFailure {
				return false
			}
			continue
		}
		if cmd.StdinFile != "" {
			resolved, err := resolvePath(cmd.StdinFile, ctx)
			if err != nil {
				report.addEntryAsError(phase, asConfigError(fmt.Errorf("resolving stdin_file %q: %w", cmd.StdinFile, err)))
				allOk = false
				if stopOnFailure {
					return false
				}
				continue
			}
			cmd.StdinFile = resolved
		}
		wd, err := resolvePath(cmd.WorkingDir, ctx)
		if err != nil {
			report.addEntryAsError(phase, asInfraError(err))
			allOk = false
			if stopOnFailure {
				return false
			}
			continue
		}
		if !files.IsDir(wd) {
			report.addEntryAsError(phase, asInfraError(fmt.Errorf("invalid working dir %s (not found or not dir)", wd)))
			allOk = false
			if stopOnFailure {
				return false
			}
			continue
		}
		cmd.WorkingDir = wd
		result := l.run(cmd, ctx)
		if result.timedOut {
			report.addEntryTimedOut(phase, cmd.Timeout)
			allOk = false
			if stopOnFailure {
				return false
			}
		} else if !result.success {
			msg := fmt.Sprintf("command failed (exit %d): %s", result.exitCode, result.execution)
			if result.notStarted {
				msg = fmt.Sprintf("command not started: %v", result.err)
			}
			if s := strings.TrimSpace(result.stderr); s != "" {
				msg += "\nstderr: " + s
			}
			report.addEntryAsError(phase, fmt.Errorf("%s", msg))
			allOk = false
			if stopOnFailure {
				return false
			}
		}
	}
	return allOk
}

// phaseMark distinguishes the phases of the specs, whose names are chosen by the
// user, from the ones of the plan such as "setup". It is not part of the label.
const phaseMark = "\x00"

func phaseLabel(phase string) string {
	return strings.ReplaceAll(phase, phaseMark, "")
}

func specPhase(spec Spec) string {
	if spec.Description != "" {
		return phaseMark + spec.ID() + " : " + spec.Description
	}
	return phaseMark + spec.ID()
}

// executeSpecWithRetries runs executeSpec up to spec.Retries+1 times.
// Each attempt is isolated in a temporary report; only the decisive attempt's
// entries (success, or last failure) are merged into the main report.
// Between attempts an info entry is added and retry_delay is observed.
// Spec teardown runs on every attempt (clean state for next retry) but only
// the final attempt's teardown entries appear in the main report.
func (l *Launcher) executeSpecWithRetries(ctx planContext, report *TestExecutionReport) {
	spec := ctx.currentSpec
	phase := specPhase(spec)
	maxAttempts := 1
	if spec.Retries > 0 {
		maxAttempts = spec.Retries + 1
	}

	var retryDelay time.Duration
	if spec.RetryDelay != "" {
		d, err := time.ParseDuration(spec.RetryDelay)
		if err != nil {
			report.addEntryAsError(phase, asConfigError(fmt.Errorf("invalid retry_delay %q: %w", spec.RetryDelay, err)))
		} else {
			retryDelay = d
		}
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		tmp := &TestExecutionReport{}
		l.executeSpec(ctx, tmp)

		var failed bool
		if b, ok := tmp.blockIndex[phase]; ok {
			failed = b.Failed()
		}
		isLast := attempt == maxAttempts || ctx.interrupted()

		if !failed || isLast {
			for _, b := range tmp.Blocks() {
				for _, e := range b.entries {
					report.addEntry(b.key, e)
				}
				report.setOutput(b.key, b.stdout, b.stderr)
			}
			if attempt > 1 && !failed {
				report.addEntryInfo(phase, fmt.Sprintf("passed on attempt %d of %d", attempt, maxAttempts))
			}
			return
		}

		report.addEntryInfo(phase, fmt.Sprintf("attempt %d of %d failed, retrying...", attempt, maxAttempts))
		if retryDelay > 0 {
			sleep(ctx, retryDelay)
		}
	}
}

// sleep waits for d or until the execution is interrupted.
func sleep(ctx planContext, d time.Duration) {
	var done <-chan struct{}
	if ctx.ctx != nil {
		done = ctx.ctx.Done()
	}
	select {
	case <-time.After(d):
	case <-done:
	}
}

func (l *Launcher) verifyPreconditions(preconditions Preconditions, context planContext, report *TestExecutionReport) (bool, int, int) {
	fa := preconditions.FileSystemAssertions
	phase := `preconditions`
	if context.currentSpec.ID() != "" {
		phase = phaseMark + context.currentSpec.ID() + phaseMark + " preconditions"
	}
	failed := 0
	total := len(fa)
	for _, f := range fa {
		a, err := f.actualAssertion(context)
		if err != nil {
			report.addEntryAsError(phase, fmt.Errorf("precondition failed: %w", err))
			failed++
			continue
		}
		result := a.verify(context)
		if result.Success() {
			report.addEntryAsAssertionResult(phase, result)
		} else {
			for _, e := range result.Errors() {
				report.addEntryAsError(phase, fmt.Errorf("precondition failed: %w", e))
			}
			failed++
		}
	}
	return failed == 0, failed, total
}

func (l *Launcher) executeSpec(context planContext, report *TestExecutionReport) {
	spec := context.currentSpec
	phase := specPhase(spec)
	if reason := specSkipReason(spec); reason != "" {
		report.addEntrySkipped(phase, reason)
		return
	}
	preconditions := spec.Preconditions
	proceed, _, _ := l.verifyPreconditions(preconditions, context, report)
	if !proceed {
		// The details are in the preconditions block.
		report.addEntryAsError(phase, asInfraError(fmt.Errorf("preconditions not met, command not executed")))
		return
	}
	// Spec teardown always runs from this point on, even if setup or the command fail.
	if len(spec.Teardown) > 0 {
		defer l.runCommands(spec.Teardown, phase+phaseMark+" teardown", context.uninterruptible(), report, false)
	}
	// Spec setup: run before the command; stop (but not teardown) on first failure.
	if len(spec.Setup) > 0 {
		if !l.runCommands(spec.Setup, phase+phaseMark+" setup", context, report, true) {
			// The details are in the setup block: mark the spec itself as failed so
			// that retries, FailFast and FailedSpecs take it into account.
			report.addEntryAsError(phase, asInfraError(fmt.Errorf("setup failed, command not executed")))
			return
		}
	}
	command := spec.Command
	if err := validateCommand(command); err != nil {
		report.addEntryAsError(phase, asConfigError(err))
		return
	}
	if command.StdinFile != "" {
		resolved, err := resolvePath(command.StdinFile, context)
		if err != nil {
			report.addEntryAsError(phase, asConfigError(fmt.Errorf("resolving stdin_file %q: %w", command.StdinFile, err)))
			return
		}
		command.StdinFile = resolved
	}
	wd, err := resolvePath(command.WorkingDir, context)
	if err != nil {
		report.addEntryAsError(phase, asInfraError(err))
		return
	}
	if !files.IsDir(wd) {
		report.addEntryAsError(phase, asInfraError(fmt.Errorf("invalid working dir %s (not found or not dir)", wd)))
		return
	}
	command.WorkingDir = wd
	cmdStart := time.Now()
	context.commandResult = l.run(command, context)
	context.commandResult.duration = time.Since(cmdStart)
	defer report.setOutput(phase, context.commandResult.stdout, context.commandResult.stderr)
	if context.commandResult.timedOut {
		report.addEntryTimedOut(phase, command.Timeout)
		return
	}
	expectations := spec.Expectations
	report.addEntryAsAssertionResult(phase, expectations.StatusAssertion.verify(context))
	oa := expectations.OutputAssertions.Stdout
	oa.id = `stdout`
	report.addEntryAsAssertionResult(phase, oa.verify(context))
	ea := expectations.OutputAssertions.Stderr
	ea.id = `stderr`
	report.addEntryAsAssertionResult(phase, ea.verify(context))
	fa := expectations.FileSystemAssertions

	for _, f := range fa {
		a, err := f.actualAssertion(context)
		if err != nil {
			report.addEntryAsError(phase, err)
			continue
		}
		report.addEntryAsAssertionResult(phase, a.verify(context))
	}
	da := expectations.DurationAssertion
	if da.Max != "" || da.Min != "" {
		report.addEntryAsAssertionResult(phase, da.verify(context))
	}
}
