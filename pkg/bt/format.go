// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

const (
	// TreeSchemaVersion is the only tree-document contract version this package
	// accepts. Documents with any other schema_version are refused rather than
	// silently migrated.
	TreeSchemaVersion = 1

	// TreeSchemaName is the canonical schema name for serialized tree documents.
	TreeSchemaName = "behavior-tree"
)

// TreeDocument is one serialized behavior tree document.
type TreeDocument struct {
	SchemaVersion int    `json:"schema_version"`
	Name          string `json:"name"`
	// Comment carries authoring notes ignored by the compiler.
	Comment string `json:"comment,omitempty"`
	// SharedBlackboardKeys optionally declares per-tree host-owned typed memory
	// keys accessible to Lua leaves in this tree.
	SharedBlackboardKeys []MemoryKeyDeclaration `json:"shared_blackboard_keys,omitempty"`
	// Root is the root node of the tree. Required.
	Root *NodeSpec `json:"root"`
}

// NodeSpec is one node in a serialized tree document.
type NodeSpec struct {
	Type        string            `json:"type"`
	Comment     string            `json:"comment,omitempty"`
	Label       string            `json:"label,omitempty"`
	IncludeWhen string            `json:"include_when,omitempty"`
	Params      map[string]any    `json:"params,omitempty"`
	Bind        map[string]string `json:"bind,omitempty"`
	Children    []NodeSpec        `json:"children,omitempty"`
	Child       *NodeSpec         `json:"child,omitempty"`
}

// NodeShape describes how a registered behavior tree node carries its subtree.
type NodeShape string

const (
	// ShapeLeaf carries neither a child nor children.
	ShapeLeaf NodeShape = "leaf"
	// ShapeComposite carries an ordered children slice.
	ShapeComposite NodeShape = "composite"
	// ShapeDecorator carries a single child node.
	ShapeDecorator NodeShape = "decorator"
)

// ParamKind describes the scalar type of a node parameter or binding result.
type ParamKind string

const (
	// ParamKindInt32 represents a signed 32-bit integer value.
	ParamKindInt32 ParamKind = "int32"
	// ParamKindInt64 represents a signed 64-bit integer value.
	ParamKindInt64 ParamKind = "int64"
	// ParamKindFloat32 represents a 32-bit floating-point value.
	ParamKindFloat32 ParamKind = "float32"
	// ParamKindFloat64 represents a 64-bit floating-point value.
	ParamKindFloat64 ParamKind = "float64"
	// ParamKindBool represents a boolean value.
	ParamKindBool ParamKind = "bool"
	// ParamKindString represents a bounded UTF-8 string value.
	ParamKindString ParamKind = "string"
)

// EnumValue documents one allowed string value in a host-registered enum catalog.
type EnumValue struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

// EnumSpec declares one named enum vocabulary usable by Lua leaf parameters via
// enum_ref.
type EnumSpec struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Values      []EnumValue `json:"values"`
}
