package qac

import (
	"fmt"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// strictDecodeNode decodes a YAML node into v, rejecting unknown fields.
// Working on the node keeps anchors and the line numbers of the source file.
func strictDecodeNode(node *yaml.Node, v interface{}) error {
	if errs := unknownFields(node, reflect.TypeOf(v)); len(errs) > 0 {
		return &yaml.TypeError{Errors: errs}
	}
	return node.Decode(v)
}

func resolveAlias(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

// unknownFields returns an error message for each mapping key under node with
// no corresponding field in t.
func unknownFields(node *yaml.Node, t reflect.Type) []string {
	node = resolveAlias(node)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var errs []string
	switch {
	case t.Kind() == reflect.Slice && node.Kind == yaml.SequenceNode:
		for _, item := range node.Content {
			errs = append(errs, unknownFields(item, t.Elem())...)
		}
	case t.Kind() == reflect.Struct && node.Kind == yaml.MappingNode:
		fields := yamlFields(t)
		for i := 0; i < len(node.Content)-1; i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			if key.ShortTag() == "!!merge" {
				errs = append(errs, unknownMergedFields(value, t)...)
				continue
			}
			field, ok := fields[key.Value]
			if !ok {
				errs = append(errs, fmt.Sprintf("line %d: field %s not found in type %s", key.Line, key.Value, t))
				continue
			}
			errs = append(errs, unknownFields(value, field)...)
		}
	}
	return errs
}

// unknownMergedFields checks the value of a merge key: a mapping or a list of mappings.
func unknownMergedFields(value *yaml.Node, t reflect.Type) []string {
	value = resolveAlias(value)
	if value.Kind != yaml.SequenceNode {
		return unknownFields(value, t)
	}
	var errs []string
	for _, item := range value.Content {
		errs = append(errs, unknownFields(item, t)...)
	}
	return errs
}

func yamlFields(t reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if name != "" && name != "-" {
			fields[name] = t.Field(i).Type
		}
	}
	return fields
}
