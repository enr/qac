package qac

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// loadPlanFile reads the YAML plan at absPath, recursively merges the included
// plans and replaces the variables, which are shared by all the files.
// visiting holds the absolute paths currently on the include stack and is
// used to detect circular references.
func loadPlanFile(absPath string, visiting map[string]bool) (TestPlan, error) {
	l := &planLoader{visiting: visiting, files: map[string]*planFile{}}
	vars := map[string]string{}
	if err := l.read(absPath, vars); err != nil {
		return TestPlan{}, err
	}
	plan, err := l.build(absPath, vars)
	if err != nil {
		return TestPlan{}, err
	}
	plan.expanded = true
	return plan, nil
}

type planFile struct {
	node     *yaml.Node
	includes []string
	merged   bool
}

type planLoader struct {
	visiting map[string]bool
	files    map[string]*planFile
}

// read parses the file and all the included ones, collecting in vars the
// variables not already defined by an including file.
func (l *planLoader) read(absPath string, vars map[string]string) error {
	if l.visiting[absPath] {
		return fmt.Errorf("circular include: %s", absPath)
	}
	if _, done := l.files[absPath]; done {
		return nil
	}
	l.visiting[absPath] = true
	defer delete(l.visiting, absPath)

	dat, err := os.ReadFile(absPath)
	if err != nil {
		return err
	}
	node, err := parseYAML(dat)
	if err != nil {
		return err
	}
	if node.Kind == 0 {
		return asConfigError(errors.New("the plan is empty"))
	}
	var head struct {
		Vars    map[string]string `yaml:"vars"`
		Include []string          `yaml:"include"`
	}
	// Errors are reported with more details when the whole plan is decoded.
	_ = node.Decode(&head)
	for k, v := range head.Vars {
		if _, exists := vars[k]; !exists {
			vars[k] = v
		}
	}
	file := &planFile{node: node}
	l.files[absPath] = file
	for _, inc := range head.Include {
		incPath := expand(inc, vars, nil)
		if !filepath.IsAbs(incPath) {
			incPath = filepath.Join(filepath.Dir(absPath), incPath)
		}
		incPath = filepath.Clean(incPath)
		if err := l.read(incPath, vars); err != nil {
			return fmt.Errorf("include %q: %w", inc, err)
		}
		file.includes = append(file.includes, incPath)
	}
	return nil
}

// build decodes the file and merges the included plans. A file included more
// than once is merged only the first time.
func (l *planLoader) build(absPath string, vars map[string]string) (TestPlan, error) {
	file := l.files[absPath]
	file.merged = true
	interpolateNode(file.node, vars)
	var plan TestPlan
	if err := file.node.Decode(&plan); err != nil {
		return TestPlan{}, err
	}
	var included TestPlan
	for i, incPath := range file.includes {
		if l.files[incPath].merged {
			continue
		}
		incPlan, err := l.build(incPath, vars)
		if err != nil {
			return TestPlan{}, fmt.Errorf("include %q: %w", plan.Include[i], err)
		}
		// Keep the order of the include list: what comes first runs first.
		incPlan.Preconditions.FileSystemAssertions, included.Preconditions.FileSystemAssertions =
			included.Preconditions.FileSystemAssertions, incPlan.Preconditions.FileSystemAssertions
		incPlan.Setup, included.Setup = included.Setup, incPlan.Setup
		mergePlan(&included, incPlan)
	}
	mergePlan(&plan, included)
	return plan, nil
}

// mergePlan folds included into base. base always takes precedence on conflict.
//
// Merge semantics:
//   - vars: included vars become defaults; base vars override.
//   - preconditions: included checks are prepended (run first).
//   - setup: included commands are prepended (run first).
//   - teardown: included commands are appended (run last).
//   - specs: included specs that are not already in base are appended.
func mergePlan(base *TestPlan, included TestPlan) {
	for k, v := range included.Vars {
		if base.Vars == nil {
			base.Vars = make(map[string]string)
		}
		if _, exists := base.Vars[k]; !exists {
			base.Vars[k] = v
		}
	}

	base.Preconditions.FileSystemAssertions = append(
		included.Preconditions.FileSystemAssertions,
		base.Preconditions.FileSystemAssertions...,
	)

	base.Setup = append(included.Setup, base.Setup...)

	base.Teardown = append(base.Teardown, included.Teardown...)

	if base.Specs == nil && len(included.Specs) > 0 {
		base.Specs = make(map[string]Spec)
	}
	for _, key := range included.specOrder {
		if _, exists := base.Specs[key]; !exists {
			base.Specs[key] = included.Specs[key]
			base.specOrder = append(base.specOrder, key)
		}
	}
}
