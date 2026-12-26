// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"reflect"
	"strconv"
	"strings"
)

const renderIndent = "  "

// OutlineNode is one node of a built graph in deterministic render order.
type OutlineNode struct {
	// Path is the node's document path for graphs built with BuildTraced, or
	// empty for untraced graphs.
	Path string `json:"path,omitempty"`
	// Depth is the node's nesting depth; the root is 0.
	Depth int `json:"depth"`
	// Label is the rendered line: node type name followed by sorted parameters.
	Label string `json:"label"`
}

// RenderTree renders a built node graph as deterministic, diffable text: one
// line per node with sorted parameters and two-space child indentation.
func RenderTree[B, E any](node Node[B, E]) string {
	return renderOutline(TreeOutline(node))
}

// RenderTree renders a built node graph using registry's registered node names.
func (registry *Registry[B, E, P]) RenderTree(node Node[B, E]) string {
	return renderOutline(registry.TreeOutline(node))
}

// RenderTree renders a built node graph using the TreeSet's registered node names.
func (set *TreeSet[B, E, P]) RenderTree(node Node[B, E]) string {
	return renderOutline(set.TreeOutline(node))
}

func renderOutline(outline []OutlineNode) string {
	var builder strings.Builder
	for _, entry := range outline {
		builder.WriteString(strings.Repeat(renderIndent, entry.Depth))
		builder.WriteString(entry.Label)
		builder.WriteString("\n")
	}
	return builder.String()
}

// TreeOutline walks a built node graph in render order and returns one entry
// per node. Tracing decorators and NodeUnwrapper wrappers are transparent.
func TreeOutline[B, E any](node Node[B, E]) []OutlineNode {
	var entries []OutlineNode
	appendOutline(&entries, node, 0, nil)
	return entries
}

// TreeOutline walks a built node graph in render order using registry's
// registered node names.
func (registry *Registry[B, E, P]) TreeOutline(node Node[B, E]) []OutlineNode {
	var entries []OutlineNode
	var lookup map[reflect.Type]*nodeRegistration
	if registry != nil {
		lookup = registry.nodesByType
	}
	appendOutline(&entries, node, 0, lookup)
	return entries
}

// TreeOutline walks a built node graph in render order using the TreeSet's
// registered node names.
func (set *TreeSet[B, E, P]) TreeOutline(node Node[B, E]) []OutlineNode {
	if set == nil {
		return TreeOutline(node)
	}
	return set.registry.TreeOutline(node)
}

func appendOutline[B, E any](
	entries *[]OutlineNode,
	node Node[B, E],
	depth int,
	lookup map[reflect.Type]*nodeRegistration,
) {
	var nodePath string
	for node != nil {
		if unwrapped, ok := node.(NodeUnwrapper[B, E]); ok {
			node = unwrapped.UnwrapNode()
			continue
		}
		if traced, ok := node.(*tracedNode[B, E]); ok {
			if nodePath == "" {
				nodePath = traced.path
			}
			node = traced.child
			continue
		}
		break
	}

	entry := OutlineNode{Path: nodePath, Depth: depth}
	if node == nil {
		entry.Label = "<nil>"
		*entries = append(*entries, entry)
		return
	}
	if luaNode, isLua := node.(*luaLeafNode[B, E]); isLua {
		entry.Label = luaNode.renderLabel()
		*entries = append(*entries, entry)
		return
	}
	value := reflect.ValueOf(node)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		entry.Label = "<invalid " + value.Type().String() + ">"
		*entries = append(*entries, entry)
		return
	}
	registration := lookup[value.Type().Elem()]
	if registration == nil {
		var err error
		registration, err = reflectNodeRegistration("", node)
		if err != nil {
			entry.Label = "<unregistered " + value.Type().Elem().String() + ">"
			*entries = append(*entries, entry)
			return
		}
	}
	fields := value.Elem()
	entry.Label = registration.name + renderParams(registration, fields)
	*entries = append(*entries, entry)

	switch registration.shape {
	case ShapeComposite:
		children := fields.Field(registration.childrenIndex)
		for index := range children.Len() {
			child, _ := reflect.TypeAssert[Node[B, E]](children.Index(index))
			appendOutline(entries, child, depth+1, lookup)
		}
	case ShapeDecorator:
		child, _ := reflect.TypeAssert[Node[B, E]](fields.Field(registration.childIndex))
		appendOutline(entries, child, depth+1, lookup)
	case ShapeLeaf:
	}
}

func renderParams(registration *nodeRegistration, fields reflect.Value) string {
	if len(registration.paramKeys) == 0 {
		return ""
	}
	rendered := make([]string, 0, len(registration.paramKeys))
	for _, key := range registration.paramKeys {
		parameter := registration.params[key]
		rendered = append(rendered, key+"="+renderParamValue(parameter, fields.Field(parameter.index)))
	}
	return "(" + strings.Join(rendered, ", ") + ")"
}

func renderParamValue(parameter paramField, field reflect.Value) string {
	switch parameter.kind {
	case ParamKindInt32, ParamKindInt64:
		return strconv.FormatInt(field.Int(), 10)
	case ParamKindFloat32:
		return strconv.FormatFloat(field.Float(), 'g', -1, 32)
	case ParamKindFloat64:
		return strconv.FormatFloat(field.Float(), 'g', -1, 64)
	case ParamKindBool:
		return strconv.FormatBool(field.Bool())
	case ParamKindString:
		return strconv.Quote(field.String())
	default:
		return "<unsupported kind>"
	}
}
