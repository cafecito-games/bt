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
//
// Each field carries a doc tag as well as its own comment, so a host that
// generates a JSON Schema for a tree editor (huma and others read `doc`)
// publishes the same description the Go source states, rather than an
// undocumented schema or one that drifts from it.
type TreeDocument struct {
	SchemaVersion int    `json:"schema_version" doc:"Tree-document contract version. Must equal TreeSchemaVersion; an older document is refused, never migrated."`
	Name          string `json:"name" doc:"Tree name, unique across the compiled documents. This is the name BuildTree takes."`
	// Comment carries authoring notes ignored by the compiler.
	Comment string `json:"comment,omitempty" doc:"Authoring note. Ignored by the compiler."`
	// SharedBlackboardKeys optionally declares per-tree host-owned typed memory
	// keys accessible to Lua leaves in this tree.
	SharedBlackboardKeys []MemoryKeyDeclaration `json:"shared_blackboard_keys,omitempty" nullable:"false" doc:"Per-tree host-owned typed memory keys every Lua leaf in this tree may read and write."`
	// Root is the root node of the tree. Required.
	Root *NodeSpec `json:"root" doc:"The tree's root node. Required."`
}

// NodeSpec is one node in a serialized tree document.
//
// Its fields carry doc tags for the same reason TreeDocument's do.
type NodeSpec struct {
	Type        string            `json:"type" doc:"Node type name, from the registry the document is compiled against."`
	Comment     string            `json:"comment,omitempty" doc:"Authoring note. Ignored by the compiler."`
	Label       string            `json:"label,omitempty" doc:"Optional stable name for this node, unique within the document. Tools resolve a branch name through it; the builder ignores it."`
	IncludeWhen string            `json:"include_when,omitempty" doc:"Closed include-predicate name. A false predicate omits this node and its subtree. Absent means always included."`
	Params      map[string]any    `json:"params,omitempty" doc:"Literal parameter values, keyed by the lower-camel Go field name."`
	Bind        map[string]string `json:"bind,omitempty" doc:"Parameter key to closed binding name. A binding overrides the literal in params."`
	Children    []NodeSpec        `json:"children,omitempty" nullable:"false" doc:"Ordered children of a composite node."`
	Child       *NodeSpec         `json:"child,omitempty" doc:"The single child of a decorator node."`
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
	Value string `json:"value" doc:"The literal string a parameter may carry."`
	Label string `json:"label,omitempty" doc:"Human-readable name for the value, for an editor's picker. Absent means the value speaks for itself."`
}

// EnumSpec declares one named enum vocabulary usable by Lua leaf parameters via
// enum_ref.
type EnumSpec struct {
	Name        string      `json:"name" doc:"Vocabulary name a parameter's enum_ref points at."`
	Description string      `json:"description,omitempty" doc:"What the vocabulary means, for an editor and for an agent reading the schema."`
	Values      []EnumValue `json:"values" nullable:"false" doc:"Every value the vocabulary allows. A parameter carrying anything else is refused at compile time."`
}
