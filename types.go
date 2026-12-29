package qac

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"go.yaml.in/yaml/v3"
)

// TestPlan represents the full set of tests on a program.
type TestPlan struct {
	Include       []string          `yaml:"include"`
	Vars          map[string]string `yaml:"vars"`
	Setup         []Command         `yaml:"setup"`
	Teardown      []Command         `yaml:"teardown"`
	Preconditions Preconditions     `yaml:"preconditions"`
	Specs         map[string]Spec   `yaml:"specs"`
	specOrder     []string
	// basedir is the directory relative paths are resolved from; set by LoadFile.
	basedir string
	// expanded is true when placeholders have already been replaced.
	expanded bool
}

// UnmarshalYAML preserves the declaration order of specs from the YAML source
// and rejects unknown fields and duplicate specs.
func (tp *TestPlan) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected mapping for plan", value.Line)
	}
	fields := map[string]interface{}{
		"include":       &tp.Include,
		"vars":          &tp.Vars,
		"setup":         &tp.Setup,
		"teardown":      &tp.Teardown,
		"preconditions": &tp.Preconditions,
	}
	seen := map[string]bool{}
	for i := 0; i < len(value.Content)-1; i += 2 {
		keyNode, valNode := value.Content[i], value.Content[i+1]
		key := keyNode.Value
		if seen[key] {
			return fmt.Errorf("line %d: field %q already defined in plan", keyNode.Line, key)
		}
		seen[key] = true
		if key == "specs" {
			if err := tp.decodeSpecs(valNode); err != nil {
				return err
			}
			continue
		}
		field, ok := fields[key]
		if !ok {
			return fmt.Errorf("line %d: unknown field %q in plan", keyNode.Line, key)
		}
		if err := strictDecodeNode(valNode, field); err != nil {
			return err
		}
	}
	return nil
}

func (tp *TestPlan) decodeSpecs(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: specs must be a mapping", node.Line)
	}
	tp.Specs = make(map[string]Spec, len(node.Content)/2)
	for i := 0; i < len(node.Content)-1; i += 2 {
		keyNode := node.Content[i]
		key := keyNode.Value
		if _, exists := tp.Specs[key]; exists {
			return fmt.Errorf("line %d: spec %q already defined", keyNode.Line, key)
		}
		var spec Spec
		if err := strictDecodeNode(node.Content[i+1], &spec); err != nil {
			return fmt.Errorf("spec %q: %w", key, err)
		}
		tp.Specs[key] = spec
		tp.specOrder = append(tp.specOrder, key)
	}
	return nil
}

// SkipCondition holds the conditions under which a spec is skipped.
type SkipCondition struct {
	// EnvSet skips the spec when the named environment variable is defined (regardless of its value).
	EnvSet string `yaml:"env_set"`
	// EnvValue skips the spec when any named variable equals its specified value.
	EnvValue map[string]string `yaml:"env_value"`
}

// Spec is the single test.
type Spec struct {
	id          string
	Description string        `yaml:"description"`
	Tags        []string      `yaml:"tags"`
	Skip        bool          `yaml:"skip"`
	SkipIf      SkipCondition `yaml:"skip_if"`
	// Retries is the number of additional attempts after the first failure.
	// Zero (default) means no retry.
	Retries       int           `yaml:"retries"`
	RetryDelay    string        `yaml:"retry_delay"`
	Setup         []Command     `yaml:"setup"`
	Teardown      []Command     `yaml:"teardown"`
	Preconditions Preconditions `yaml:"preconditions"`
	Command       Command       `yaml:"command"`
	Expectations  Expectations  `yaml:"expectations"`
}

// ID returns the dynamically created identifier for a spec.
func (s Spec) ID() string {
	return s.id
}

// FileSystemAssertion is an assertion on files and directories.
type FileSystemAssertion struct {
	File      string        `yaml:"file"`
	Extension FileExtension `yaml:"ext"`
	Directory string        `yaml:"directory"`
	// Exists defaults to true when omitted (nil): the assertion checks the path exists.
	// Set explicitly to false to assert the path must not exist.
	Exists   *bool  `yaml:"exists"`
	EqualsTo string `yaml:"equals_to"`
	// Only for files
	TextEqualsTo     string   `yaml:"text_equals_to"`
	ContainsAny      []string `yaml:"contains_any"`
	ContainsAll      []string `yaml:"contains_all"`
	ContainsExactly  []string `yaml:"contains_exactly"`
	ContainsMatching string   `yaml:"contains_matching"`
}

// FileExtension is added as suffix to file assertions' path and command's exe values
// based on runtime.GOOS
type FileExtension struct {
	Windows string `yaml:"windows"`
	Unix    string `yaml:"unix"`
}

func (e FileExtension) isSet() bool {
	return len(e.Windows) > 0 || len(e.Unix) > 0
}
func (e FileExtension) get() string {
	if runtime.GOOS == "windows" {
		return e.Windows
	}
	return e.Unix
}

// FileAssertion is an assertion on a given file.
type FileAssertion struct {
	Path      string        `yaml:"path"`
	Extension FileExtension `yaml:"ext"`
	// Exists defaults to true (nil): check that the file exists.
	// Set to false to assert the file must not exist.
	Exists           *bool    `yaml:"exists"`
	EqualsTo         string   `yaml:"equals_to"`
	TextEqualsTo     string   `yaml:"text_equals_to"`
	ContainsAny      []string `yaml:"contains_any"`
	ContainsAll      []string `yaml:"contains_all"`
	ContainsMatching string   `yaml:"contains_matching"`
}

// DirectoryAssertion is an assertion on a given directory.
type DirectoryAssertion struct {
	Path string `yaml:"path"`
	// Exists defaults to true (nil): check that the directory exists.
	// Set to false to assert the directory must not exist.
	Exists          *bool    `yaml:"exists"`
	EqualsTo        string   `yaml:"equals_to"`
	ContainsAny     []string `yaml:"contains_any"`
	ContainsAll     []string `yaml:"contains_all"`
	ContainsExactly []string `yaml:"contains_exactly"`
}

// Preconditions represents the minimal requirements for a plan or a single spec to start.
type Preconditions struct {
	FileSystemAssertions []FileSystemAssertion `yaml:"fs"`
}

// Command represents the command under test.
//
// Use either cli or exe+args — setting both is a configuration error.
//
//   - cli runs the value through the system shell ($SHELL -c on Unix, cmd /C on
//     Windows). Shell features such as pipes (|), redirects (>), globs (*), and
//     variable expansion are available. Convenient for simple one-liners.
//     Avoid when any part of the command line comes from untrusted input:
//     shell injection is possible.
//
//   - exe + args starts the process directly without a shell. Arguments are
//     passed verbatim to the OS; no quoting, globbing, or expansion occurs.
//     Prefer this form when shell features are not needed, especially with
//     values that originate from user input or external data.
type Command struct {
	WorkingDir string `yaml:"working_dir"`
	// Cli is a shell command line. The system shell interprets it, so pipes,
	// redirects, and globs work. Mutually exclusive with exe.
	Cli string `yaml:"cli"`
	// Exe is the path or name of the executable. The process is started
	// directly without a shell. Mutually exclusive with cli.
	Exe string            `yaml:"exe"`
	Env map[string]string `yaml:"env"`
	// Extension is appended to Exe based on the runtime OS (e.g. ".exe" on Windows).
	Extension FileExtension `yaml:"ext"`
	// Args holds arguments passed directly to Exe. Only meaningful when Exe is set.
	Args []string `yaml:"args"`
	// Timeout is the maximum wall-clock time to wait; parsed by time.ParseDuration
	// (e.g. "30s", "1m"). Zero or empty means no timeout.
	Timeout string `yaml:"timeout"`
	// Stdin is an inline string piped to the command's standard input.
	Stdin string `yaml:"stdin"`
	// StdinFile is a path to a file whose contents are piped to standard input.
	StdinFile string `yaml:"stdin_file"`
	// ctx interrupts the command when cancelled; set by the launcher.
	ctx context.Context
}

func (c Command) String() string {
	fullCommand := c.Cli
	if fullCommand == "" {
		fullCommand = strings.TrimSpace(c.Exe + " " + strings.Join(c.Args, " "))
	}
	return fmt.Sprintf("%s# %s", c.WorkingDir, fullCommand)
}

// StatusAssertion represents an assertion on the status code returned from a command.
type StatusAssertion struct {
	EqualsTo    *int `yaml:"equals_to"`
	GreaterThan *int `yaml:"greater_than"`
	LessThan    *int `yaml:"less_than"`
}

// OutputAssertion is an assertion on the output of a command: namely standard output and standard error.
type OutputAssertion struct {
	// to identify as "stdout" or "stderr"
	id string
	// EqualsTo requires the trimmed output to equal the given string. In Go the
	// empty string means no check: use IsEmpty to require an empty output. In
	// YAML an explicit empty string is the same as is_empty: true.
	EqualsTo     string `yaml:"equals_to"`
	EqualsToFile string `yaml:"equals_to_file"`
	// output is trimmed
	StartsWith string `yaml:"starts_with"`
	// output is trimmed
	EndsWith string `yaml:"ends_with"`
	// IsEmpty requires the trimmed output to be empty (true) or not empty (false).
	IsEmpty      *bool    `yaml:"is_empty"`
	ContainsAny  []string `yaml:"contains_any"`
	ContainsAll  []string `yaml:"contains_all"`
	ContainsNone []string `yaml:"contains_none"`
	// ContainsLine requires at least one line to equal the given string exactly (after trimming).
	ContainsLine string `yaml:"contains_line"`
	// LineCount requires the trimmed output to have exactly N lines, counting blank lines in between.
	LineCount *int `yaml:"line_count"`
	// LineCountGte requires the trimmed output to have at least N lines, counting blank lines in between.
	LineCountGte *int `yaml:"line_count_gte"`
	// Matches requires the trimmed output to contain a match of the regular
	// expression; use ^ and $ to match the entire output.
	Matches string `yaml:"matches"`
	// NotMatches requires the trimmed output to contain no match of the regular expression.
	NotMatches string `yaml:"not_matches"`
}

// UnmarshalYAML makes an explicit empty equals_to require an empty output.
func (a *OutputAssertion) UnmarshalYAML(value *yaml.Node) error {
	type plain OutputAssertion
	if err := value.Decode((*plain)(a)); err != nil {
		return err
	}
	for i := 0; i < len(value.Content)-1; i += 2 {
		v := resolveAlias(value.Content[i+1])
		if value.Content[i].Value != "equals_to" || v.ShortTag() == "!!null" || strings.TrimSpace(v.Value) != "" {
			continue
		}
		if a.IsEmpty != nil && !*a.IsEmpty {
			return fmt.Errorf("line %d: empty equals_to conflicts with is_empty: false", v.Line)
		}
		a.IsEmpty = Bool(true)
	}
	return nil
}

// OutputAssertions is the aggregate of stdout and stderr assertions.
type OutputAssertions struct {
	Stdout OutputAssertion `yaml:"stdout"`
	Stderr OutputAssertion `yaml:"stderr"`
}

// DurationAssertion asserts that the command's wall-clock execution time is
// within the specified bounds.  Both fields accept any string accepted by
// time.ParseDuration (e.g. "2s", "500ms", "1m30s").
type DurationAssertion struct {
	Max string `yaml:"max"`
	Min string `yaml:"min"`
}

// Expectations is the aggregate of the final assertions on the command executed.
type Expectations struct {
	StatusAssertion      StatusAssertion       `yaml:"status"`
	OutputAssertions     OutputAssertions      `yaml:"output"`
	FileSystemAssertions []FileSystemAssertion `yaml:"fs"`
	DurationAssertion    DurationAssertion     `yaml:"duration"`
}
