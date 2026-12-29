package qac

import "context"

// RunOption configures a single Execute or ExecuteFile call.
type RunOption func(*runConfig)

type runConfig struct {
	withTags []string
	skipTags []string
	failFast bool
	ctx      context.Context
	progress Progress
}

func applyOptions(opts []RunOption) runConfig {
	cfg := runConfig{ctx: context.Background()}
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// WithTags restricts execution to specs that have at least one of the given tags.
// Specs with no matching tag are reported as skipped.
func WithTags(tags ...string) RunOption {
	return func(c *runConfig) {
		c.withTags = append(c.withTags, tags...)
	}
}

// SkipTags excludes specs that have at least one of the given tags.
// Excluded specs are reported as skipped.
func SkipTags(tags ...string) RunOption {
	return func(c *runConfig) {
		c.skipTags = append(c.skipTags, tags...)
	}
}

// FailFast stops execution after the first spec failure.
// Subsequent specs are not run; plan-level teardown still executes.
func FailFast() RunOption {
	return func(c *runConfig) {
		c.failFast = true
	}
}

// WithContext makes the execution stop when ctx is cancelled: the running
// command is killed and no other spec is started, while teardowns still run.
// The interruption is reported as an error.
func WithContext(ctx context.Context) RunOption {
	return func(c *runConfig) {
		c.ctx = ctx
	}
}

// Progress contains the functions called during the execution of a plan, to show
// the results as soon as they are available. Each one can be nil. They are
// called synchronously, from the goroutine executing the plan.
type Progress struct {
	// SpecStarted is called before a spec runs, with its still empty block.
	SpecStarted func(*ReportBlock)
	// BlockDone is called for each block of the report once it is complete. The
	// failures of setups, teardowns and preconditions have their own blocks.
	BlockDone func(*ReportBlock)
}

// WithProgress sets the functions called during the execution.
func WithProgress(p Progress) RunOption {
	return func(c *runConfig) {
		c.progress = p
	}
}
