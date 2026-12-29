package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/enr/qac"
)

const (
	bold   = "1"
	dim    = "2"
	red    = "31"
	green  = "32"
	yellow = "33"
	cyan   = "36"
)

// maxOutputLines is the number of lines of the command output shown for a failure.
const maxOutputLines = 10

// printer shows the results of the plans while they are executed.
type printer struct {
	w        io.Writer
	color    bool
	animated bool
	verbose  bool
	dryRun   bool

	plan     loadedPlan
	started  time.Time
	failures []string
	// lastFailed is the last failed spec, already in failures.
	lastFailed string

	passed, failed, skipped, total int

	stopSpinner func()
}

func newPrinter(w io.Writer, color string, verbose bool) *printer {
	tty := isTerminal(w) && os.Getenv("TERM") != "dumb"
	p := &printer{w: w, animated: tty, verbose: verbose, started: time.Now()}
	switch color {
	case "always":
		p.color = true
	case "auto":
		// https://no-color.org
		p.color = tty && os.Getenv("NO_COLOR") == ""
	}
	return p
}

func (p *printer) style(code, s string) string {
	if !p.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p *printer) planStarted(plan loadedPlan) {
	if p.plan.path != "" {
		fmt.Fprintln(p.w)
	}
	p.plan = plan
	p.lastFailed = ""
	p.total += len(plan.plan.Specs)
	fmt.Fprintln(p.w, p.style(bold, plan.path))
}

// specStarted shows the running spec, on terminals only.
func (p *printer) specStarted(block *qac.ReportBlock) {
	if !p.animated {
		return
	}
	label := []rune(fmt.Sprintf("[%d/%d] %s", block.Index(), block.Total(), block.SpecName()))
	if len(label) > 60 {
		// The line is rewritten in place: it must not wrap.
		label = append(label[:59], '…')
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for i, start := 0, time.Now(); ; i++ {
			select {
			case <-done:
				if i > 0 {
					fmt.Fprint(p.w, "\r\x1b[K")
				}
				return
			case <-ticker.C:
				fmt.Fprintf(p.w, "\r\x1b[K  %s %s %s", p.style(cyan, string(frames[i%len(frames)])),
					string(label), p.style(dim, time.Since(start).Round(time.Second).String()))
			}
		}
	}()
	p.stopSpinner = func() {
		close(done)
		wg.Wait()
	}
}

func (p *printer) blockDone(block *qac.ReportBlock) {
	if p.stopSpinner != nil {
		p.stopSpinner()
		p.stopSpinner = nil
	}
	isSpec := block.Index() > 0
	switch {
	case block.Failed():
		p.failure(block)
		if isSpec {
			p.failed++
		}
	case !isSpec:
		// Successful preconditions are not interesting.
	case block.Skipped():
		p.skipped++
		fmt.Fprintf(p.w, "  %s %s %s\n", p.style(yellow, "-"), block.Phase(), p.style(dim, "skipped"+reason(block)))
	case p.dryRun:
		fmt.Fprintf(p.w, "  %s %s %s\n", p.style(cyan, "•"), block.Phase(), p.style(dim, details(block)))
	default:
		p.passed++
		fmt.Fprintf(p.w, "  %s %s %s\n", p.style(green, "✓"), block.Phase(), p.style(dim, details(block)))
	}
}

func reason(block *qac.ReportBlock) string {
	for _, entry := range block.Entries() {
		if entry.Kind() == qac.SkippedType {
			if entry.Description() != "skip: true" {
				return ": " + entry.Description()
			}
		}
	}
	return ""
}

// details returns the duration and the notes about a spec, such as its retries.
func details(block *qac.ReportBlock) string {
	var notes []string
	if d := block.Duration().Round(time.Millisecond); d > 0 {
		notes = append(notes, d.String())
	}
	for _, entry := range block.Entries() {
		if entry.Kind() == qac.InfoType {
			notes = append(notes, strings.ReplaceAll(strings.TrimSpace(entry.Description()), "\n", `\n`))
		}
	}
	return strings.Join(notes, ", ")
}

func (p *printer) failure(block *qac.ReportBlock) {
	isSpec := block.Index() > 0
	if isSpec || block.SpecName() == "" || block.SpecName() != p.lastFailed {
		p.failures = append(p.failures, p.plan.path+" › "+block.Phase())
	}
	if isSpec {
		p.lastFailed = block.SpecName()
	}
	fmt.Fprintf(p.w, "  %s %s %s\n", p.style(red, "✗"), p.style(bold, block.Phase()), p.style(dim, details(block)))
	if command := p.commandLine(block.SpecName()); isSpec && command != "" {
		p.indent(p.style(dim, "$ "+command))
	}
	reported := map[string]bool{}
	for _, entry := range block.Entries() {
		for _, err := range entry.Errors() {
			p.indent(err.Error())
			stream, _, _ := strings.Cut(err.Error(), ":")
			reported[stream] = true
		}
	}
	// The errors about a stream already show its relevant part.
	if !reported["stdout"] || p.verbose {
		p.output("stdout", block.Stdout())
	}
	if !reported["stderr"] || p.verbose {
		p.output("stderr", block.Stderr())
	}
}

func (p *printer) commandLine(spec string) string {
	command := p.plan.plan.Specs[spec].Command
	if command.Cli != "" {
		return command.Cli
	}
	return strings.TrimSpace(command.Exe + " " + strings.Join(command.Args, " "))
}

// output shows the last lines written by a failed command.
func (p *printer) output(name, content string) {
	content = strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if content == "" {
		return
	}
	lines := strings.Split(content, "\n")
	title := name + ":"
	if len(lines) > maxOutputLines && !p.verbose {
		title = fmt.Sprintf("%s, last %d of %d lines (--debug to see all):", name, maxOutputLines, len(lines))
		lines = lines[len(lines)-maxOutputLines:]
	}
	p.indent(p.style(dim, title))
	for _, line := range lines {
		p.indent(p.style(dim, "│ ") + line)
	}
}

func (p *printer) indent(s string) {
	fmt.Fprintln(p.w, "      "+strings.ReplaceAll(s, "\n", "\n      "))
}

func (p *printer) summary() {
	if len(p.failures) > 0 {
		fmt.Fprintf(p.w, "\n%s\n", p.style(bold, "Failures:"))
		for _, failure := range p.failures {
			fmt.Fprintf(p.w, "  %s %s\n", p.style(red, "✗"), failure)
		}
	}
	var counts []string
	add := func(n int, label, color string) {
		if n > 0 {
			counts = append(counts, p.style(color, fmt.Sprintf("%d %s", n, label)))
		}
	}
	add(p.passed, "passed", green)
	add(p.failed, "failed", red)
	add(p.skipped, "skipped", yellow)
	add(p.total-p.passed-p.failed-p.skipped, "not run", yellow)
	if len(counts) > 0 {
		elapsed := time.Since(p.started).Round(time.Millisecond)
		fmt.Fprintf(p.w, "\n%s %s\n", strings.Join(counts, ", "), p.style(dim, "("+elapsed.String()+")"))
	}
}
