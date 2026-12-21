// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// ParamMetadata describes one parameter accepted by a registered node type.
type ParamMetadata struct {
	Name string    `json:"name"`
	Kind ParamKind `json:"kind"`
}

// NodeMetadata describes one registered native node type.
type NodeMetadata struct {
	Type   string          `json:"type"`
	Shape  NodeShape       `json:"shape"`
	Params []ParamMetadata `json:"params,omitempty"`
}

// BindingMetadata describes one registered build-time parameter binding.
type BindingMetadata struct {
	Name string    `json:"name"`
	Kind ParamKind `json:"kind"`
}

// LuaFieldDoc documents one read-only field exposed on ctx or ctx.blackboard.
type LuaFieldDoc struct {
	Name        string        `json:"name"`
	Type        string        `json:"type"`
	Nullable    bool          `json:"nullable,omitempty"`
	Readonly    bool          `json:"readonly,omitempty"`
	Description string        `json:"description,omitempty"`
	Fields      []LuaFieldDoc `json:"fields,omitempty"`
	// Class optionally names the type this structured value projects. Every
	// field declaring the same Class renders as one shared class, so a record
	// reachable from several paths is one type to an editor rather than a
	// separate copy per path. Left empty, the class is named after the path.
	Class string `json:"class,omitempty"`
}

// LuaFunctionParamDoc documents one positional parameter of a Lua host callback.
type LuaFunctionParamDoc struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Optional bool   `json:"optional,omitempty"`
	Nullable bool   `json:"nullable,omitempty"`
	// Fields documents the members of a table-typed parameter, so editors can
	// type the argument's shape instead of accepting any table.
	Fields      []LuaFieldDoc `json:"fields,omitempty"`
	Description string        `json:"description,omitempty"`
	// Class optionally names the type a table-typed parameter projects, with
	// the same sharing semantics as LuaFieldDoc.Class.
	Class string `json:"class,omitempty"`
}

// LuaFunctionDoc documents one charged, bounded host query or memory method.
// A dotted Name such as "blackboard.custom.get" nests the method under the
// context field of that path.
type LuaFunctionDoc struct {
	Name       string                `json:"name"`
	Parameters []LuaFunctionParamDoc `json:"parameters,omitempty"`
	Returns    string                `json:"returns"`
	// Nullable reports that the return value may be nil. It is the canonical
	// spelling, matching LuaFieldDoc.Nullable; a "nil" member written into
	// Returns means the same thing and is still accepted.
	Nullable bool `json:"nullable,omitempty"`
	// ReturnFields documents the members of a table-typed return value.
	ReturnFields []LuaFieldDoc `json:"return_fields,omitempty"`
	// ReturnClass optionally names the type a table-typed return value
	// projects, with the same sharing semantics as LuaFieldDoc.Class.
	ReturnClass string `json:"return_class,omitempty"`
	Description string `json:"description,omitempty"`
}

// LuaActionDoc documents one charged, bounded mutating action on ctx.
type LuaActionDoc struct {
	Name       string                `json:"name"`
	Channel    string                `json:"channel,omitempty"`
	Parameters []LuaFunctionParamDoc `json:"parameters,omitempty"`
	Returns    string                `json:"returns"`
	// Nullable reports that the return value may be nil. It is the canonical
	// spelling, matching LuaFieldDoc.Nullable; a "nil" member written into
	// Returns means the same thing and is still accepted.
	Nullable bool `json:"nullable,omitempty"`
	// ReturnFields documents the members of a table-typed return value.
	ReturnFields []LuaFieldDoc `json:"return_fields,omitempty"`
	// ReturnClass optionally names the type a table-typed return value
	// projects, with the same sharing semantics as LuaFieldDoc.Class.
	ReturnClass string `json:"return_class,omitempty"`
	Description string `json:"description,omitempty"`
}

// LuaChannelDoc documents one named side-effect channel that ctx actions stage
// onto, naming the actions that feed it. It is the read side of
// LuaActionDoc.Channel.
type LuaChannelDoc struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Actions     []string `json:"actions,omitempty"`
}

// MemoryValueTypeDoc documents one host-enforced typed memory value kind.
type MemoryValueTypeDoc struct {
	Type                MemoryValueType `json:"type"`
	AllowsStaticDefault bool            `json:"allows_static_default"`
	Description         string          `json:"description"`
	// LuaType is the Lua type a host-registered type's values present as, from
	// its codec's LuaTypeNamer. It is absent for the built-in types, whose Lua
	// types the renderer already knows, and for a codec that does not name one.
	LuaType string `json:"lua_type,omitempty"`
}

// LuaCommitSemanticsDoc describes how staged state and intents commit or roll back.
type LuaCommitSemanticsDoc struct {
	Running string `json:"running"`
	Success string `json:"success"`
	Failure string `json:"failure"`
	Fault   string `json:"fault"`
}

// LuaAPILimitsDoc describes compile-time and runtime bounds for Lua leaves.
type LuaAPILimitsDoc struct {
	MaxSourceBytes                 int    `json:"max_source_bytes"`
	MaxExecutionUnitsPerCall       uint64 `json:"max_execution_units_per_call"`
	MaxMemoryBytesPerCall          uint64 `json:"max_memory_bytes_per_call"`
	TickExecutionUnitBudget        uint64 `json:"tick_execution_unit_budget"`
	TickMemoryByteBudget           uint64 `json:"tick_memory_byte_budget"`
	MaxParamsPerLeaf               int    `json:"max_params_per_leaf"`
	MaxParamStringBytes            int    `json:"max_param_string_bytes"`
	MaxHostCallsPerInvocation      int    `json:"max_host_calls_per_invocation"`
	HostCallExecutionUnits         uint64 `json:"host_call_execution_units"`
	MaxStateKeysPerLeaf            int    `json:"max_state_keys_per_leaf"`
	MaxSharedBlackboardKeysPerTree int    `json:"max_shared_blackboard_keys_per_tree"`
	MaxMemoryStringBytes           int    `json:"max_memory_string_bytes"`
	MemoryKeyNamePattern           string `json:"memory_key_name_pattern"`
	MaxEventNameBytes              int    `json:"max_event_name_bytes"`
	MaxEventPayloadDepth           int    `json:"max_event_payload_depth"`
}

// LuaLeafAPISpec is the machine-readable specification derived from a Registry
// and its LuaBridge, suitable for publishing to editors, schema generators, and
// AI agents.
type LuaLeafAPISpec struct {
	TreeSchemaVersion int                   `json:"tree_schema_version"`
	APIVersion        int                   `json:"api_version"`
	LeafTypePattern   string                `json:"leaf_type_pattern"`
	MemoryPolicy      string                `json:"memory_policy"`
	Limits            LuaAPILimitsDoc       `json:"limits"`
	Nodes             []NodeMetadata        `json:"nodes"`
	Bindings          []BindingMetadata     `json:"bindings,omitempty"`
	IncludePredicates []string              `json:"include_predicates,omitempty"`
	ParameterKinds    []LuaLeafParamKind    `json:"parameter_kinds"`
	ParameterEnums    []EnumSpec            `json:"parameter_enums,omitempty"`
	MemoryValueTypes  []MemoryValueTypeDoc  `json:"memory_value_types"`
	ContextFields     []LuaFieldDoc         `json:"context_fields"`
	Queries           []LuaFunctionDoc      `json:"queries,omitempty"`
	Actions           []LuaActionDoc        `json:"actions,omitempty"`
	Channels          []LuaChannelDoc       `json:"channels,omitempty"`
	CommitSemantics   LuaCommitSemanticsDoc `json:"commit_semantics"`
	FaultReasons      []LuaFaultReason      `json:"fault_reasons"`
}

// DecodeLuaLeafAPISpec strictly decodes one published API document. Use
// BuildLuaProfile or BuildLuaDocumentContext to validate the declarations
// and their versions before passing them to LuaScript.
func DecodeLuaLeafAPISpec(data []byte, source string) (LuaLeafAPISpec, error) {
	if err := validateDocumentShape(data, source, false); err != nil {
		return LuaLeafAPISpec{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var spec LuaLeafAPISpec
	if err := decoder.Decode(&spec); err != nil {
		return LuaLeafAPISpec{}, fmt.Errorf("bt: decoding Lua API %s: %w", source, err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return LuaLeafAPISpec{}, fmt.Errorf("bt: decoding Lua API %s: trailing data after document", source)
	}
	return spec, nil
}

// NodeCatalogMetadata returns sorted, read-only metadata for every registered
// native node type.
func (registry *Registry[B, E, P]) NodeCatalogMetadata() []NodeMetadata {
	names := registry.NodeTypeNames()
	catalog := make([]NodeMetadata, 0, len(names))
	for _, typeName := range names {
		registration := registry.nodes[typeName]
		parameters := make([]ParamMetadata, 0, len(registration.paramKeys))
		for _, key := range registration.paramKeys {
			field := registration.params[key]
			parameters = append(parameters, ParamMetadata{
				Name: field.key,
				Kind: field.kind,
			})
		}
		catalog = append(catalog, NodeMetadata{
			Type:   registration.name,
			Shape:  registration.shape,
			Params: parameters,
		})
	}
	return catalog
}

// BindingCatalogMetadata returns sorted metadata for every registered binding.
func (registry *Registry[B, E, P]) BindingCatalogMetadata() []BindingMetadata {
	names := registry.Bindings()
	catalog := make([]BindingMetadata, 0, len(names))
	for _, name := range names {
		catalog = append(catalog, BindingMetadata{
			Name: name,
			Kind: registry.bindings[name].kind,
		})
	}
	return catalog
}

// LuaLeafAPIMetadata builds the complete machine-readable specification for the
// Registry and its LuaBridge.
func (registry *Registry[B, E, P]) LuaLeafAPIMetadata() (LuaLeafAPISpec, error) {
	bridge, err := registry.LuaBridge()
	if err != nil {
		return LuaLeafAPISpec{}, err
	}

	enums := make([]EnumSpec, 0, len(registry.enums))
	for _, enumName := range registry.EnumNames() {
		enums = append(enums, registry.enums[enumName].spec)
	}

	memoryTypes := []MemoryValueTypeDoc{
		{
			Type:                MemoryValueTypeBool,
			AllowsStaticDefault: true,
			Description:         "Boolean value (true or false). Optional static default allowed.",
		},
		{
			Type:                MemoryValueTypeInt32,
			AllowsStaticDefault: true,
			Description:         "Signed 32-bit integer value. Optional static default allowed.",
		},
		{
			Type:                MemoryValueTypeInt64,
			AllowsStaticDefault: true,
			Description:         "Signed 64-bit integer value. Optional static default allowed.",
		},
		{
			Type:                MemoryValueTypeFloat64,
			AllowsStaticDefault: true,
			Description:         "Finite 64-bit floating-point number. Optional static default allowed.",
		},
		{
			Type:                MemoryValueTypeString,
			AllowsStaticDefault: true,
			Description:         fmt.Sprintf("Valid UTF-8 string containing no NUL bytes and at most %d bytes. Optional static default allowed.", MaxMemoryStringBytes),
		},
	}
	for _, customType := range bridge.orderedCustomMemoryTypes() {
		codec := bridge.customMemoryTypes[customType]
		doc := MemoryValueTypeDoc{
			Type:                codec.Type(),
			AllowsStaticDefault: codec.AllowsStaticDefault(),
			Description:         codec.Description(),
		}
		if namer, names := codec.(LuaTypeNamer); names {
			doc.LuaType = namer.LuaType()
		}
		memoryTypes = append(memoryTypes, doc)
	}

	contextFields := []LuaFieldDoc{
		{Name: "tick", Type: "int64", Readonly: true, Description: "Current authoritative simulation tick."},
	}
	for _, fieldName := range bridge.orderedContextFieldNames() {
		entry := bridge.contextFields[fieldName]
		doc := entry.doc
		if doc.Name == "" {
			doc.Name = fieldName
		}
		doc.Readonly = true
		contextFields = append(contextFields, doc)
	}

	blackboardDescription := bridge.blackboardDescription
	if blackboardDescription == "" {
		blackboardDescription = "Host blackboard fields plus tree-shared host-owned typed script memory (custom)."
	}
	blackboardFields := append(
		bridge.blackboardFieldDocs(),
		LuaFieldDoc{
			Name:        "custom",
			Type:        "table",
			Description: "Tree-shared host-owned typed memory declared by the tree's shared_blackboard_keys.",
		},
	)
	contextFields = append(
		contextFields,
		LuaFieldDoc{
			Name:        "blackboard",
			Type:        "table",
			Readonly:    true,
			Description: blackboardDescription,
			Fields:      blackboardFields,
		},
		LuaFieldDoc{
			Name:        "state",
			Type:        "table",
			Readonly:    true,
			Description: "Host-owned typed memory private to this node instance, declared by the leaf's state_keys.",
		},
	)

	queries := bridge.queryDocs()
	actions := bridge.actionDocs()

	return LuaLeafAPISpec{
		TreeSchemaVersion: TreeSchemaVersion,
		APIVersion:        LuaLeafAPIVersion,
		LeafTypePattern:   LuaLeafTypePattern,
		MemoryPolicy:      bridge.memoryPolicy.String(),
		Limits: LuaAPILimitsDoc{
			MaxSourceBytes:                 DefaultLuaMaxSourceBytes,
			MaxExecutionUnitsPerCall:       DefaultLuaMaxExecutionUnits,
			MaxMemoryBytesPerCall:          DefaultLuaMaxMemoryBytes,
			TickExecutionUnitBudget:        DefaultLuaTickExecutionBudget,
			TickMemoryByteBudget:           DefaultLuaTickMemoryBudget,
			MaxParamsPerLeaf:               DefaultLuaMaxParams,
			MaxParamStringBytes:            DefaultLuaMaxParamStringBytes,
			MaxHostCallsPerInvocation:      DefaultLuaMaxHostCalls,
			HostCallExecutionUnits:         bridge.hostCallExecutionUnits,
			MaxStateKeysPerLeaf:            bridge.maxStateKeys,
			MaxSharedBlackboardKeysPerTree: bridge.maxSharedKeys,
			MaxMemoryStringBytes:           MaxMemoryStringBytes,
			MemoryKeyNamePattern:           MemoryKeyNamePattern,
			MaxEventNameBytes:              MaxEventNameBytes,
			MaxEventPayloadDepth:           MaxEventPayloadDepth,
		},
		Nodes:             registry.NodeCatalogMetadata(),
		Bindings:          registry.BindingCatalogMetadata(),
		IncludePredicates: registry.IncludePredicates(),
		ParameterKinds:    LuaLeafParamKinds(),
		ParameterEnums:    enums,
		MemoryValueTypes:  memoryTypes,
		ContextFields:     contextFields,
		Queries:           queries,
		Actions:           actions,
		Channels:          bridge.channelDocs(),
		CommitSemantics: LuaCommitSemanticsDoc{
			Running: "Commits staged host blackboard fields, ctx.state writes, shared blackboard writes, and staged host intents; returns Running.",
			Success: "Commits staged host blackboard fields, ctx.state writes, shared blackboard writes, and staged host intents; returns Success.",
			Failure: "Commits staged host blackboard fields, ctx.state writes, and shared blackboard writes; discards staged host intents; returns Failure.",
			Fault:   "On invalid status return, Lua runtime error, undeclared strict memory key read, host-call exhaustion, or per-call/per-tick budget exhaustion, rolls back all staged blackboard, memory, and intent changes, records a bounded LuaFault, and returns Failure.",
		},
		FaultReasons: LuaFaultReasons(),
	}, nil
}
