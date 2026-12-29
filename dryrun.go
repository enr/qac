package qac

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

// DryRun validates the plan structure and reports which specs would run or be
// skipped, without executing any commands or touching the filesystem.
// The returned report uses InfoType entries for specs that would run and
// SkippedType entries for those that would not. Config errors produce ErrorType
// entries just as they do in Execute.
func (l *Launcher) DryRun(plan TestPlan, opts ...RunOption) *TestExecutionReport {
	cfg := applyOptions(opts)
	plan = expandPlan(plan)
	report := &TestExecutionReport{}
	basedir, err := os.Getwd()
	if err != nil {
		report.addEntryAsError("load", asInfraError(fmt.Errorf("getting working directory: %w", err)))
		return report
	}
	return l.dryRunPlan(plan, basedir, cfg)
}

func (l *Launcher) dryRunPlan(plan TestPlan, basedir string, cfg runConfig) *TestExecutionReport {
	report := &TestExecutionReport{}

	// Validate plan-level setup and teardown commands.
	for _, cmd := range plan.Setup {
		if err := validateCommand(cmd); err != nil {
			report.addEntryAsError("setup", asConfigError(err))
		}
	}
	for _, cmd := range plan.Teardown {
		if err := validateCommand(cmd); err != nil {
			report.addEntryAsError("teardown", asConfigError(err))
		}
	}

	order := plan.executionOrder()
	numSpecs := len(order)
	for i, key := range order {
		spec, ok := plan.Specs[key]
		if !ok {
			continue
		}
		spec.id = key
		phase := specPhase(spec)
		report.openBlock(phase, i+1, numSpecs, time.Now())

		if reason := tagSkipReason(spec, cfg); reason != "" {
			report.addEntrySkipped(phase, reason)
			report.closeBlock(phase, 0)
			continue
		}
		if reason := specSkipReason(spec); reason != "" {
			report.addEntrySkipped(phase, reason)
			report.closeBlock(phase, 0)
			continue
		}

		// Validate spec-level setup and teardown.
		for _, cmd := range spec.Setup {
			if err := validateCommand(cmd); err != nil {
				report.addEntryAsError(phase, asConfigError(fmt.Errorf("setup: %w", err)))
			}
		}
		for _, cmd := range spec.Teardown {
			if err := validateCommand(cmd); err != nil {
				report.addEntryAsError(phase, asConfigError(fmt.Errorf("teardown: %w", err)))
			}
		}

		// Validate the spec command itself.
		err := validateCommand(spec.Command)
		if err == nil && spec.Command.Cli == "" && spec.Command.Exe == "" {
			err = errors.New("no command specified")
		}
		if err != nil {
			report.addEntryAsError(phase, asConfigError(err))
			report.closeBlock(phase, 0)
			continue
		}

		// Validate retry_delay if set.
		if spec.RetryDelay != "" {
			if _, err := time.ParseDuration(spec.RetryDelay); err != nil {
				report.addEntryAsError(phase, asConfigError(fmt.Errorf("invalid retry_delay %q: %w", spec.RetryDelay, err)))
				report.closeBlock(phase, 0)
				continue
			}
		}

		if errs := validateExpectations(spec.Expectations); len(errs) > 0 {
			for _, err := range errs {
				report.addEntryAsError(phase, asConfigError(err))
			}
			report.closeBlock(phase, 0)
			continue
		}

		// Spec is structurally valid: report what would be executed.
		report.addEntryInfo(phase, fmt.Sprintf("would execute: %s", commandSummary(spec.Command)))
		report.closeBlock(phase, 0)
	}
	return report
}

// ListSpecs returns the names of specs in execution order after applying the
// given RunOptions (tag filters, static skip conditions). Only specs that
// would actually run are included; already-skipped specs are omitted.
func (l *Launcher) ListSpecs(plan TestPlan, opts ...RunOption) []string {
	cfg := applyOptions(opts)
	plan = expandPlan(plan)
	order := plan.executionOrder()
	result := make([]string, 0, len(order))
	for _, key := range order {
		spec, ok := plan.Specs[key]
		if !ok {
			continue
		}
		spec.id = key
		if tagSkipReason(spec, cfg) != "" || specSkipReason(spec) != "" {
			continue
		}
		result = append(result, key)
	}
	return result
}

// validateCommand returns an error if the command has an invalid configuration.
func validateCommand(cmd Command) error {
	if cmd.Cli != "" && cmd.Exe != "" {
		return fmt.Errorf("cli and exe are mutually exclusive")
	}
	if cmd.Stdin != "" && cmd.StdinFile != "" {
		return fmt.Errorf("stdin and stdin_file are mutually exclusive")
	}
	if cmd.Timeout != "" {
		d, err := time.ParseDuration(cmd.Timeout)
		if err != nil {
			return fmt.Errorf("invalid timeout %q: %w", cmd.Timeout, err)
		}
		if d < 0 {
			return fmt.Errorf("invalid timeout %q: negative duration", cmd.Timeout)
		}
	}
	return nil
}

// validateExpectations returns the errors that do not depend on the command execution.
func validateExpectations(e Expectations) []error {
	var errs []error
	for _, d := range []struct{ name, value string }{
		{"max", e.DurationAssertion.Max},
		{"min", e.DurationAssertion.Min},
	} {
		if d.value == "" {
			continue
		}
		if _, err := time.ParseDuration(d.value); err != nil {
			errs = append(errs, fmt.Errorf("invalid duration in %s %q: %w", d.name, d.value, err))
		}
	}
	regexps := []struct{ name, value string }{
		{"stdout: invalid regex in matches", e.OutputAssertions.Stdout.Matches},
		{"stdout: invalid regex in not_matches", e.OutputAssertions.Stdout.NotMatches},
		{"stderr: invalid regex in matches", e.OutputAssertions.Stderr.Matches},
		{"stderr: invalid regex in not_matches", e.OutputAssertions.Stderr.NotMatches},
	}
	for _, f := range e.FileSystemAssertions {
		if _, err := f.actualAssertion(planContext{}); err != nil {
			errs = append(errs, err)
		}
		regexps = append(regexps, struct{ name, value string }{"invalid regex in contains_matching", f.ContainsMatching})
	}
	for _, r := range regexps {
		if _, err := regexp.Compile(r.value); err != nil {
			errs = append(errs, fmt.Errorf("%s %q: %w", r.name, r.value, err))
		}
	}
	return errs
}

// executionOrder returns the names of the specs in declaration order, followed
// by the ones directly added to the Specs map, sorted by name.
func (tp TestPlan) executionOrder() []string {
	order := make([]string, 0, len(tp.Specs))
	declared := make(map[string]bool, len(tp.specOrder))
	for _, key := range tp.specOrder {
		if _, exists := tp.Specs[key]; exists && !declared[key] {
			declared[key] = true
			order = append(order, key)
		}
	}
	added := len(order)
	for key := range tp.Specs {
		if !declared[key] {
			order = append(order, key)
		}
	}
	sort.Strings(order[added:])
	return order
}

// commandSummary returns a short human-readable description of the command.
func commandSummary(cmd Command) string {
	if cmd.Cli != "" {
		return cmd.Cli
	}
	if cmd.Exe != "" {
		parts := append([]string{cmd.Exe}, cmd.Args...)
		return strings.TrimSpace(strings.Join(parts, " "))
	}
	return "(no command)"
}
