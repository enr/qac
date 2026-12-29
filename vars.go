package qac

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

var placeholder = regexp.MustCompile(`\$\{([^{}\s$]+)\}`)

// Private use characters standing for "${" and "}" while the YAML is parsed, so
// that placeholders are plain text in any context, flow collections included.
const (
	placeholderOpen  = "\uE0F0"
	placeholderClose = "\uE0F1"
)

// interpolate replaces ${name} placeholders in src.
//
// Resolution order:
//  1. Plan-level vars (from the "vars:" section), whose values can in turn
//     contain placeholders.
//  2. System environment variables, reachable as ${env.NAME}.
//
// Placeholders that match nothing are left unchanged: in a cli they can be
// parameters of the shell.
func interpolate(src []byte, vars map[string]string) []byte {
	return []byte(expand(string(src), vars, nil))
}

// expand is interpolate on strings; active holds the variables being expanded,
// so that circular references are left unchanged.
func expand(s string, vars map[string]string, active []string) string {
	if !strings.Contains(s, "${") {
		return s
	}
	return placeholder.ReplaceAllStringFunc(s, func(match string) string {
		name := match[2 : len(match)-1]
		if sliceContains(active, name) {
			return match
		}
		if value, ok := vars[name]; ok {
			return expand(value, vars, append(active[:len(active):len(active)], name))
		}
		if env, ok := strings.CutPrefix(name, "env."); ok {
			if value, defined := os.LookupEnv(env); defined {
				return value
			}
		}
		return match
	})
}

// parseYAML parses src into a node tree, keeping the placeholders in the values.
func parseYAML(src []byte) (*yaml.Node, error) {
	protected := placeholder.ReplaceAll(src, []byte(placeholderOpen+"${1}"+placeholderClose))
	var doc, extra yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(protected))
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("line %d: a plan must be a single YAML document", extra.Line)
	} else if !errors.Is(err, io.EOF) {
		return nil, err
	}
	restore := strings.NewReplacer(placeholderOpen, "${", placeholderClose, "}")
	walkScalars(&doc, func(n *yaml.Node) { n.Value = restore.Replace(n.Value) })
	return &doc, nil
}

// interpolateNode replaces the placeholders in all the scalars of the tree.
// Values are replaced after parsing, so they cannot alter the structure of the plan.
func interpolateNode(node *yaml.Node, vars map[string]string) {
	walkScalars(node, func(n *yaml.Node) {
		value := expand(n.Value, vars, nil)
		if value == n.Value {
			return
		}
		n.Value = value
		if n.Style == 0 {
			// Plain scalar: let the type be resolved again, so that a variable can
			// be used for a number or a boolean.
			n.Tag = ""
			if n.ShortTag() == "!!null" {
				// An empty variable is an empty string, not a missing value.
				n.Tag = "!!str"
			}
		}
	})
}

func walkScalars(node *yaml.Node, visit func(*yaml.Node)) {
	if node.Kind == yaml.ScalarNode {
		visit(node)
	}
	for _, child := range node.Content {
		walkScalars(child, visit)
	}
}

// expandPlan returns a copy of a plan built in Go with the placeholders replaced.
// Plans loaded from a file have already been processed.
func expandPlan(plan TestPlan) TestPlan {
	if plan.expanded {
		return plan
	}
	expanded := expandValue(reflect.ValueOf(plan), plan.Vars).Interface().(TestPlan)
	expanded.Vars = plan.Vars
	expanded.expanded = true
	return expanded
}

// expandValue copies v replacing the placeholders in all its strings; map keys
// are left unchanged.
func expandValue(v reflect.Value, vars map[string]string) reflect.Value {
	out := reflect.New(v.Type()).Elem()
	out.Set(v)
	switch v.Kind() {
	case reflect.String:
		out.SetString(expand(v.String(), vars, nil))
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				out.Field(i).Set(expandValue(v.Field(i), vars))
			}
		}
	case reflect.Slice:
		if !v.IsNil() {
			out.Set(reflect.MakeSlice(v.Type(), v.Len(), v.Len()))
			for i := 0; i < v.Len(); i++ {
				out.Index(i).Set(expandValue(v.Index(i), vars))
			}
		}
	case reflect.Map:
		if !v.IsNil() {
			out.Set(reflect.MakeMapWithSize(v.Type(), v.Len()))
			for _, key := range v.MapKeys() {
				out.SetMapIndex(key, expandValue(v.MapIndex(key), vars))
			}
		}
	}
	return out
}
