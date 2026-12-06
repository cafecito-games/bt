// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"strings"
)

// DocumentDecodeError reports a document whose JSON could not be decoded into
// the wire types—malformed JSON, an unknown key, invalid UTF-8, or a wrong JSON kind.
type DocumentDecodeError struct {
	Source string
	Err    error
}

func (err *DocumentDecodeError) Error() string {
	return fmt.Sprintf("bt: tree document %s: decode: %v", err.Source, err.Err)
}

func (err *DocumentDecodeError) Unwrap() error { return err.Err }

// NullValueError reports an explicit JSON null anywhere in a document.
type NullValueError struct {
	Source string
	Path   string
}

func (err *NullValueError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: explicit null; omit the key instead", err.Source, err.Path)
}

// EmptyStringError reports an empty string value in a document field where an
// empty string is not meaningful.
type EmptyStringError struct {
	Source string
	Path   string
}

func (err *EmptyStringError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: empty string; omit the key instead", err.Source, err.Path)
}

// DuplicateKeyError reports a JSON object that declares one key more than once.
type DuplicateKeyError struct {
	Source string
	Path   string
	Key    string
}

func (err *DuplicateKeyError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: key %q is declared more than once", err.Source, err.Path, err.Key)
}

// SchemaVersionError reports a document whose schema_version does not match
// TreeSchemaVersion.
type SchemaVersionError struct {
	Source string
	Got    int
	Want   int
}

func (err *SchemaVersionError) Error() string {
	return fmt.Sprintf("bt: tree document %s: schema_version %d is not supported (want %d)", err.Source, err.Got, err.Want)
}

// MissingDocumentFieldError reports a required top-level document field that is absent.
type MissingDocumentFieldError struct {
	Source string
	Field  string
}

func (err *MissingDocumentFieldError) Error() string {
	return fmt.Sprintf("bt: tree document %s: missing required field %q", err.Source, err.Field)
}

// DuplicateTreeNameError reports two documents claiming the same tree name.
type DuplicateTreeNameError struct {
	Name   string
	First  string
	Second string
}

func (err *DuplicateTreeNameError) Error() string {
	return fmt.Sprintf("bt: tree name %q is declared by both %s and %s", err.Name, err.First, err.Second)
}

// UnknownTreeError reports a lookup or build naming a tree not in the set.
type UnknownTreeError struct {
	Name  string
	Known []string
}

func (err *UnknownTreeError) Error() string {
	return fmt.Sprintf("bt: unknown tree %q; known trees: %s", err.Name, strings.Join(err.Known, ", "))
}

// UnknownNodeTypeError reports a node whose type is neither registered nor a
// declared Lua leaf in the set.
type UnknownNodeTypeError struct {
	Source string
	Path   string
	Type   string
	Known  []string
}

func (err *UnknownNodeTypeError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: unknown node type %q; known types: %s",
		err.Source, err.Path, err.Type, strings.Join(err.Known, ", "))
}

// MissingNodeTypeError reports a node spec with no type.
type MissingNodeTypeError struct {
	Source string
	Path   string
}

func (err *MissingNodeTypeError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: missing node type", err.Source, err.Path)
}

type paramSection string

const (
	sectionParams paramSection = "params"
	sectionBind   paramSection = "bind"
)

// UnknownParamError reports a params or bind key not declared on the node type.
type UnknownParamError struct {
	Source   string
	Path     string
	NodeType string
	Section  string
	Key      string
	Known    []string
}

func (err *UnknownParamError) Error() string {
	known := "none"
	if len(err.Known) > 0 {
		known = strings.Join(err.Known, ", ")
	}
	return fmt.Sprintf("bt: tree document %s: %s: node type %s has no parameter %q (in %s); parameters: %s",
		err.Source, err.Path, err.NodeType, err.Key, err.Section, known)
}

// MissingParamError reports a declared parameter supplied neither as a literal
// nor as a binding.
type MissingParamError struct {
	Source   string
	Path     string
	NodeType string
	Key      string
	EnumRef  string
}

func (err *MissingParamError) Error() string {
	if err.EnumRef != "" {
		return fmt.Sprintf("bt: tree document %s: %s: node type %s parameter %q (enum %q) is neither a literal nor a binding",
			err.Source, err.Path, err.NodeType, err.Key, err.EnumRef)
	}
	return fmt.Sprintf("bt: tree document %s: %s: node type %s parameter %q is neither a literal nor a binding",
		err.Source, err.Path, err.NodeType, err.Key)
}

// ParamValueError reports a literal that cannot be represented in the field's
// declared type or enum vocabulary.
type ParamValueError struct {
	Source   string
	Path     string
	NodeType string
	Key      string
	Kind     string
	Reason   string
}

func (err *ParamValueError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: node type %s parameter %q is not representable as %s: %s",
		err.Source, err.Path, err.NodeType, err.Key, err.Kind, err.Reason)
}

// UnknownBindingError reports a bind value not present in the registry's
// binding vocabulary.
type UnknownBindingError struct {
	Source   string
	Path     string
	NodeType string
	Key      string
	Binding  string
	Known    []string
}

func (err *UnknownBindingError) Error() string {
	known := "none"
	if len(err.Known) > 0 {
		known = strings.Join(err.Known, ", ")
	}
	return fmt.Sprintf("bt: tree document %s: %s: node type %s parameter %q names unknown binding %q; bindings: %s",
		err.Source, err.Path, err.NodeType, err.Key, err.Binding, known)
}

// BindingTypeError reports a binding whose resolved type does not match the
// bound parameter's declared type.
type BindingTypeError struct {
	Source      string
	Path        string
	NodeType    string
	Key         string
	Binding     string
	FieldKind   string
	BindingKind string
}

func (err *BindingTypeError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: node type %s parameter %q is %s but binding %q resolves to %s",
		err.Source, err.Path, err.NodeType, err.Key, err.FieldKind, err.Binding, err.BindingKind)
}

// UnknownIncludePredicateError reports an include_when predicate not registered
// on the registry.
type UnknownIncludePredicateError struct {
	Source    string
	Path      string
	Predicate string
	Known     []string
}

func (err *UnknownIncludePredicateError) Error() string {
	known := "none"
	if len(err.Known) > 0 {
		known = strings.Join(err.Known, ", ")
	}
	return fmt.Sprintf("bt: tree document %s: %s: unknown include_when predicate %q; predicates: %s",
		err.Source, err.Path, err.Predicate, known)
}

// ChildShapeProblem names one way a node's child fields disagree with its
// registered shape.
type ChildShapeProblem string

const (
	// ChildrenNotAllowed reports a leaf or decorator carrying a children array.
	ChildrenNotAllowed ChildShapeProblem = "children not allowed"
	// ChildNotAllowed reports a leaf or composite carrying a child.
	ChildNotAllowed ChildShapeProblem = "child not allowed"
	// ChildrenRequired reports a composite carrying no children.
	ChildrenRequired ChildShapeProblem = "children required"
	// ChildRequired reports a decorator carrying no child.
	ChildRequired ChildShapeProblem = "child required"
)

// ChildShapeError reports a node whose child fields disagree with its shape.
type ChildShapeError struct {
	Source   string
	Path     string
	NodeType string
	Problem  ChildShapeProblem
}

func (err *ChildShapeError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: node type %s: %s", err.Source, err.Path, err.NodeType, err.Problem)
}

// EmptyChildListError reports a composite or decorator left with no children
// after include_when filtering.
type EmptyChildListError struct {
	Source   string
	Path     string
	NodeType string
}

func (err *EmptyChildListError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: node type %s has no children left after include_when filtering",
		err.Source, err.Path, err.NodeType)
}

// RootExcludedError reports a root node excluded by its include_when predicate.
type RootExcludedError struct {
	Source    string
	Predicate string
}

func (err *RootExcludedError) Error() string {
	return fmt.Sprintf("bt: tree document %s: root node is excluded by include_when %q", err.Source, err.Predicate)
}

// DuplicateNodeTypeError reports a node type name registered twice.
type DuplicateNodeTypeError struct {
	Name string
}

func (err *DuplicateNodeTypeError) Error() string {
	return fmt.Sprintf("bt: node type %q is registered twice", err.Name)
}

// UnsupportedParamKindError reports a registered node type with a parameter
// field the format cannot express.
type UnsupportedParamKindError struct {
	NodeType string
	Field    string
	GoType   string
}

func (err *UnsupportedParamKindError) Error() string {
	return fmt.Sprintf("bt: node type %s field %s has unsupported parameter type %s",
		err.NodeType, err.Field, err.GoType)
}

// DuplicateLabelError reports two nodes in one document claiming the same label.
type DuplicateLabelError struct {
	Source string
	Label  string
	First  string
	Second string
}

func (err *DuplicateLabelError) Error() string {
	return fmt.Sprintf("bt: tree document %s: label %q is claimed by both %s and %s",
		err.Source, err.Label, err.First, err.Second)
}

// TreeNodeCountLimitError reports a tree document exceeding MaxNodes.
type TreeNodeCountLimitError struct {
	Source   string
	Path     string
	Nodes    int
	MaxNodes int
}

func (err *TreeNodeCountLimitError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: node count %d exceeds maximum %d",
		err.Source, err.Path, err.Nodes, err.MaxNodes)
}

// TreeDepthLimitError reports a tree document exceeding MaxDepth.
type TreeDepthLimitError struct {
	Source   string
	Path     string
	Depth    int
	MaxDepth int
}

func (err *TreeDepthLimitError) Error() string {
	return fmt.Sprintf("bt: tree document %s: %s: depth %d exceeds maximum %d",
		err.Source, err.Path, err.Depth, err.MaxDepth)
}

// TreeNameMismatchError reports an authored tree whose declared key differs
// from its JSON document's top-level name.
type TreeNameMismatchError struct {
	Source   string
	Expected string
	Actual   string
}

func (err *TreeNameMismatchError) Error() string {
	return fmt.Sprintf("bt: tree document %s: document name %q does not match declared name %q",
		err.Source, err.Actual, err.Expected)
}

// ReservedTreeNameError reports a strict authored overlay attempting to shadow
// a tree present in the base set.
type ReservedTreeNameError struct {
	Source string
	Name   string
}

func (err *ReservedTreeNameError) Error() string {
	return fmt.Sprintf("bt: tree document %s: tree name %q is reserved by the base set", err.Source, err.Name)
}

// MemoryDeclarationError reports a malformed host-owned memory key declaration
// on a Lua leaf or behavior tree.
type MemoryDeclarationError struct {
	Scope  string
	Source string
	Key    string
	Reason string
}

func (err *MemoryDeclarationError) Error() string {
	if err.Key == "" {
		return fmt.Sprintf("bt: %s (%s): %s", err.Scope, err.Source, err.Reason)
	}
	return fmt.Sprintf("bt: %s (%s): key %q: %s", err.Scope, err.Source, err.Key, err.Reason)
}

// InvalidLuaLeafTypeError reports a Lua leaf descriptor with an invalid or
// colliding type name.
type InvalidLuaLeafTypeError struct {
	Type   string
	Source string
	Reason string
}

func (err *InvalidLuaLeafTypeError) Error() string {
	return fmt.Sprintf("bt: lua leaf %q (%s): invalid type: %s", err.Type, err.Source, err.Reason)
}

// DuplicateLuaLeafError reports two descriptors claiming the same Lua leaf type.
type DuplicateLuaLeafError struct {
	Type   string
	First  string
	Second string
}

func (err *DuplicateLuaLeafError) Error() string {
	return fmt.Sprintf("bt: lua leaf type %q is declared by both %s and %s", err.Type, err.First, err.Second)
}

// LuaLeafAPIVersionError reports a Lua leaf descriptor with an unsupported api_version.
type LuaLeafAPIVersionError struct {
	Type   string
	Source string
	Got    int
	Want   int
}

func (err *LuaLeafAPIVersionError) Error() string {
	return fmt.Sprintf("bt: lua leaf %q (%s): api_version %d is not supported (want %d)",
		err.Type, err.Source, err.Got, err.Want)
}

// LuaLeafDescriptorError reports a malformed Lua leaf descriptor.
type LuaLeafDescriptorError struct {
	Type   string
	Source string
	Field  string
	Reason string
}

func (err *LuaLeafDescriptorError) Error() string {
	return fmt.Sprintf("bt: lua leaf %q (%s): %s: %s", err.Type, err.Source, err.Field, err.Reason)
}

// LuaLeafCompileError reports a Lua leaf whose source failed compilation or
// callability verification.
type LuaLeafCompileError struct {
	Type   string
	Source string
	Err    error
}

func (err *LuaLeafCompileError) Error() string {
	return fmt.Sprintf("bt: lua leaf %q (%s): compile: %v", err.Type, err.Source, err.Err)
}

func (err *LuaLeafCompileError) Unwrap() error { return err.Err }
