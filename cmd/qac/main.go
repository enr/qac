// Command qac runs YAML test plans against command line tools.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/enr/qac"
)

const (
	exitOK = iota
	// exitError means wrong usage or a plan that cannot be loaded.
	exitError
	// exitPlanFailed means at least one plan was executed and failed.
	exitPlanFailed
	// exitInterrupted is the conventional status after Ctrl-C.
	exitInterrupted = 130
)

const usage = `qac runs end to end tests for command line tools.

Usage:
  qac [check] [options] plan.yaml [plan.yaml...]

Options:
  --tags a,b        run only the specs with at least one of the tags
  --skip-tags a,b   skip the specs with at least one of the tags
  --fail-fast       stop a plan after its first failed spec
  --dry-run         validate the plans without executing any command
  --list            print the names of the specs that would run
  --color when      use colors: auto (default), always, never
  -q, --quiet       print only the errors
  -D, --debug       print the full output in error messages
  -v, --version     print the version
  -h, --help        print this help

Exit status: 0 success, 1 wrong usage or invalid plan, 2 failed tests,
130 interrupted.
`

// version is set at build time with -ldflags; otherwise the module version is used.
var version = ""

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		// Teardowns are running: a second signal terminates immediately.
		stop()
	}()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// tagList is a flag accepting comma separated values, also repeated.
type tagList []string

func (l *tagList) String() string { return strings.Join(*l, ",") }

func (l *tagList) Set(value string) error {
	for _, tag := range strings.Split(value, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			*l = append(*l, tag)
		}
	}
	if len(*l) == 0 {
		return errors.New("no tag specified")
	}
	return nil
}

type config struct {
	tags, skipTags         tagList
	failFast, dryRun, list bool
	quiet, debug           bool
	version                bool
	color                  string
	plans                  []string
}

// parseArgs accepts options both before and after the plan files.
func parseArgs(args []string) (config, error) {
	var c config
	fs := flag.NewFlagSet("qac", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Var(&c.tags, "tags", "")
	fs.Var(&c.skipTags, "skip-tags", "")
	fs.BoolVar(&c.failFast, "fail-fast", false, "")
	fs.BoolVar(&c.dryRun, "dry-run", false, "")
	fs.BoolVar(&c.list, "list", false, "")
	fs.StringVar(&c.color, "color", "auto", "")
	for _, name := range []string{"q", "quiet"} {
		fs.BoolVar(&c.quiet, name, false, "")
	}
	for _, name := range []string{"D", "debug"} {
		fs.BoolVar(&c.debug, name, false, "")
	}
	for _, name := range []string{"v", "version"} {
		fs.BoolVar(&c.version, name, false, "")
	}
	for {
		if err := fs.Parse(args); err != nil {
			return c, err
		}
		if fs.NArg() == 0 {
			break
		}
		c.plans = append(c.plans, fs.Arg(0))
		args = fs.Args()[1:]
	}
	// "check" (alias "p") is the only command and can be omitted.
	if len(c.plans) > 0 && (c.plans[0] == "check" || c.plans[0] == "p") {
		c.plans = c.plans[1:]
	}
	if c.version {
		return c, nil
	}
	if !slices.Contains([]string{"auto", "always", "never"}, c.color) {
		return c, fmt.Errorf("invalid value %q for --color: use auto, always or never", c.color)
	}
	if len(c.plans) == 0 {
		return c, errors.New("missing file")
	}
	if c.list && c.dryRun {
		return c, errors.New("--list and --dry-run are mutually exclusive")
	}
	return c, nil
}

func (c config) runOptions() []qac.RunOption {
	var opts []qac.RunOption
	if len(c.tags) > 0 {
		opts = append(opts, qac.WithTags(c.tags...))
	}
	if len(c.skipTags) > 0 {
		opts = append(opts, qac.SkipTags(c.skipTags...))
	}
	if c.failFast {
		opts = append(opts, qac.FailFast())
	}
	return opts
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	c, err := parseArgs(args)
	if errors.Is(err, flag.ErrHelp) || (len(args) == 1 && args[0] == "help") {
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "qac: %v\nRun 'qac --help' for usage.\n", err)
		return exitError
	}
	if c.version {
		fmt.Fprintf(stdout, "qac version %s\n", appVersion())
		return exitOK
	}
	if c.debug {
		os.Setenv("QAC_VERBOSE", "1")
	}
	plans, invalid := c.loadPlans(stderr)
	if len(c.tags) > 0 && len(plans) > 0 && !anyTagged(plans, c.tags) {
		fmt.Fprintf(stderr, "qac: no spec with tags: %s\n", c.tags.String())
		return exitError
	}
	out := newPrinter(stdout, c.color, c.debug)
	out.dryRun = c.dryRun
	failed := false
	for _, p := range plans {
		if c.list {
			for _, name := range qac.NewLauncher().ListSpecs(p.plan, c.runOptions()...) {
				fmt.Fprintln(stdout, name)
			}
			continue
		}
		if !c.runPlan(ctx, p, out, stderr) {
			failed = true
		}
		if ctx.Err() != nil {
			break
		}
	}
	if !c.quiet && !c.list && !c.dryRun {
		out.summary()
	}
	switch {
	case ctx.Err() != nil:
		return exitInterrupted
	case invalid:
		return exitError
	case failed:
		return exitPlanFailed
	}
	return exitOK
}

type loadedPlan struct {
	path string
	plan qac.TestPlan
}

// loadPlans returns the valid plans and whether there are invalid ones.
func (c config) loadPlans(stderr io.Writer) (plans []loadedPlan, invalid bool) {
	for _, path := range c.plans {
		plan, err := qac.LoadFile(path)
		if err == nil && len(plan.Specs) == 0 {
			err = fmt.Errorf("plan %s has no specs", path)
		}
		if err != nil {
			fmt.Fprintf(stderr, "qac: %v\n", err)
			invalid = true
			continue
		}
		plans = append(plans, loadedPlan{path, plan})
	}
	return plans, invalid
}

// anyTagged returns whether at least one spec has one of the tags: a mistyped
// tag must not look like a success.
func anyTagged(plans []loadedPlan, tags []string) bool {
	for _, p := range plans {
		for _, spec := range p.plan.Specs {
			for _, tag := range tags {
				if slices.Contains(spec.Tags, tag) {
					return true
				}
			}
		}
	}
	return false
}

// runPlan executes or validates a single plan and returns whether it succeeded.
func (c config) runPlan(ctx context.Context, p loadedPlan, out *printer, stderr io.Writer) bool {
	launcher := qac.NewLauncher()
	opts := append(c.runOptions(), qac.WithContext(ctx))
	if !c.quiet {
		out.planStarted(p)
		opts = append(opts, qac.WithProgress(qac.Progress{SpecStarted: out.specStarted, BlockDone: out.blockDone}))
	}
	var report *qac.TestExecutionReport
	if c.dryRun {
		report = launcher.DryRun(p.plan, opts...)
		if !c.quiet {
			for _, block := range report.Blocks() {
				out.blockDone(block)
			}
		}
	} else {
		report = launcher.Execute(p.plan, opts...)
	}
	if c.quiet {
		printErrors(stderr, report)
	}
	return report.Success()
}

func printErrors(w io.Writer, report *qac.TestExecutionReport) {
	for _, block := range report.Blocks() {
		for _, entry := range block.Entries() {
			for _, err := range entry.Errors() {
				fmt.Fprintf(w, "[%s] %v\n", block.Phase(), err)
			}
		}
	}
}

func appVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
