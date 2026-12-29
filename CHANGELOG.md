# Changelog

## 0.6.0 (unreleased)

Plans that passed with 0.5.0 may fail, because some checks were silently ignored.

### Changed

- `is_empty: false` and `equals_to: ""` are verified.
- A command that cannot be started always fails the spec, whatever the expected
  status. A command terminated by a signal does not satisfy `less_than`.
- An invalid `timeout`, two specs with the same name, an `fs` entry without
  `file` or `directory`, a `file` that is a directory and a file with more than
  one YAML document are errors.
- A spec whose preconditions are not met is reported as failed instead of skipped,
  and is subject to `retries` and `FailFast`.
- A spec whose setup fails is reported as failed instead of skipped, and is
  subject to `retries` and `FailFast`.
- Variables are replaced after parsing the YAML, so their values cannot alter the
  structure of the plan, and are shared with the included files.
- Included files are merged in list order, each one only once.
- `contains_line` ignores leading and trailing spaces, as documented.
- `~` is expanded only alone or before a path separator.
- `PlanBuilder.Spec` panics when the spec has an unsupported type.
- Plans built from a map run in name order.

### Added

- The `qac` command, previously in [qac-cli](https://github.com/enr/qac-cli).
- `LoadFile`, `NewWriterReporter`, `NotEmpty` and `WithContext`.
- `WithProgress`, to follow the execution of a plan, and `SpecName`, `Stdout` and
  `Stderr` in `ReportBlock`.
- Variables in plans built in Go.
- YAML anchors shared by different specs.
- `DryRun` validates timeouts, durations, regular expressions, `fs` entries and
  missing commands.

### Fixed

- Results of a spec mixed with those of a phase with the same name, such as
  `setup`.
- Failures of `equals_to` show the first difference.
- A timeout kills the whole process tree.
- Absolute paths and CRLF output on Windows.
- Comparison of files with very long lines.
- Assertions on a directory reached through a symbolic link.
- Line numbers in the errors about unknown fields.
