// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"slices"
	"strings"

	"github.com/cafecito-games/luascript/pkg/analysis"
)

// LuaDocumentContext builds the LuaScript declarations for one leaf and an
// optional tree against this registry. It never reads or executes Lua source.
func (registry *Registry[B, E, P]) LuaDocumentContext(descriptor LuaLeafDescriptor, tree *TreeDocument) (analysis.DocumentContext, error) {
	spec, err := registry.LuaLeafAPIMetadata()
	if err != nil {
		return analysis.DocumentContext{}, err
	}
	return BuildLuaDocumentContext(spec, descriptor, tree)
}

// BuildLuaDocumentContext projects one leaf's arguments and memory into the
// profile of a published API. A selected tree must reference descriptor.Type.
// A nil tree describes a standalone leaf and omits the Shared key set. A
// selected tree with no shared keys includes an empty Shared set. Both admit
// undeclared keys only under bounded_dynamic.
//
// The descriptor's Source is ignored. Custom defaults are checked against the
// published static-default policy. Codec-specific checks run at compilation.
func BuildLuaDocumentContext(spec LuaLeafAPISpec, descriptor LuaLeafDescriptor, tree *TreeDocument) (analysis.DocumentContext, error) {
	profile, err := projectLuaProfile(spec)
	if err != nil {
		return analysis.DocumentContext{}, err
	}
	validated, err := analysis.ValidateProfile(profile)
	if err != nil {
		return analysis.DocumentContext{}, fmt.Errorf("bt: Lua profile: %w", err)
	}
	limits := spec.Limits
	if limits.MaxParamsPerLeaf <= 0 || limits.MaxStateKeysPerLeaf <= 0 || limits.MaxSharedBlackboardKeysPerTree <= 0 {
		return analysis.DocumentContext{}, fmt.Errorf("bt: limits for Lua parameters, state keys and shared keys must be positive")
	}
	enums := make(map[string]EnumSpec, len(spec.ParameterEnums))
	for _, enum := range spec.ParameterEnums {
		enums[enum.Name] = enum
	}
	native := slices.ContainsFunc(spec.Nodes, func(node NodeMetadata) bool { return node.Type == descriptor.Type })
	leaf, err := resolveLuaLeafDeclaration(descriptor, native, enums, min(DefaultLuaMaxParams, limits.MaxParamsPerLeaf))
	if err != nil {
		return analysis.DocumentContext{}, err
	}

	context := analysis.EmptyDocumentContext()
	args, err := leaf.argumentFields(enums)
	if err != nil {
		return analysis.DocumentContext{}, err
	}
	context.Fields = map[string]map[string]analysis.ContextField{"Args": args}

	context.Keys, err = spec.documentMemoryKeys(descriptor, leaf.sourceName, tree)
	if err != nil {
		return analysis.DocumentContext{}, err
	}
	if _, exists := profile.KeySets["Host"]; exists {
		host, err := spec.hostKeys()
		if err != nil {
			return analysis.DocumentContext{}, err
		}
		context.Keys["Host"] = host
	}
	if _, err := validated.ValidateContext(context); err != nil {
		return analysis.DocumentContext{}, fmt.Errorf("bt: Lua leaf %q: %w", descriptor.Type, err)
	}
	return context, nil
}

func (leaf *luaLeafDeclaration) argumentFields(enums map[string]EnumSpec) (map[string]analysis.ContextField, error) {
	args := make(map[string]analysis.ContextField, len(leaf.paramKeys))
	for _, name := range leaf.paramKeys {
		param := leaf.params[name]
		value, ok := luaProfileScalar(string(param.kind))
		if !ok {
			return nil, fmt.Errorf("bt: %s params.%s: unsupported kind %q", leaf.sourceName, name, param.kind)
		}
		if param.enumRef != "" {
			var err error
			value, err = luaProfileEnum(enums[param.enumRef])
			if err != nil {
				return nil, fmt.Errorf("bt: %s params.%s: %w", leaf.sourceName, name, err)
			}
		}
		args[name] = analysis.ContextField{Type: value}
	}
	return args, nil
}

func (spec LuaLeafAPISpec) documentMemoryKeys(descriptor LuaLeafDescriptor, source string, tree *TreeDocument) (map[string]map[string]analysis.Type, error) {
	catalog := make(map[MemoryValueType]MemoryValueTypeDoc, len(spec.MemoryValueTypes))
	custom := make(map[MemoryValueType]memoryTypeSpec)
	for _, doc := range spec.MemoryValueTypes {
		catalog[doc.Type] = doc
		if !doc.Type.IsBuiltin() {
			custom[doc.Type] = memoryTypeSpec{allowsStaticDefault: doc.AllowsStaticDefault}
		}
	}
	memoryKeys := func(scope, source string, keys []MemoryKeyDeclaration, limit int) (map[string]analysis.Type, error) {
		schema, err := compileMemorySchema(scope, source, keys, limit, custom)
		if err != nil {
			return nil, err
		}
		values := make(map[string]analysis.Type, len(schema.keys))
		for _, key := range schema.orderedKeys {
			doc, ok := catalog[schema.keys[key].Type]
			if !ok {
				return nil, fmt.Errorf("bt: %s %s.%s: missing memory type %q", source, scope, key, schema.keys[key].Type)
			}
			value, err := luaProfileMemoryType(doc)
			if err != nil {
				return nil, fmt.Errorf("bt: %s %s.%s: %w", source, scope, key, err)
			}
			values[key] = value
		}
		return values, nil
	}
	state, err := memoryKeys("lua leaf state_keys", source, descriptor.StateKeys, spec.Limits.MaxStateKeysPerLeaf)
	if err != nil {
		return nil, err
	}
	keys := map[string]map[string]analysis.Type{"State": state}
	if tree != nil {
		if err := tree.validateHeader(tree.Name); err != nil {
			return nil, err
		}
		if !slices.Contains(tree.LuaLeafTypes(), descriptor.Type) {
			return nil, fmt.Errorf("bt: tree %q does not reference Lua leaf %q", tree.Name, descriptor.Type)
		}
		shared, err := memoryKeys("behavior tree shared_blackboard_keys", tree.Name, tree.SharedBlackboardKeys, spec.Limits.MaxSharedBlackboardKeysPerTree)
		if err != nil {
			return nil, err
		}
		keys["Shared"] = shared
	}
	return keys, nil
}

func (spec LuaLeafAPISpec) hostKeys() (map[string]analysis.Type, error) {
	host := make(map[string]analysis.Type)
	for _, field := range spec.ContextFields {
		if field.Name != "blackboard" {
			continue
		}
		for _, member := range field.Fields {
			if member.Name == "custom" || member.Readonly {
				continue
			}
			value, ok := luaProfileScalar(member.Type)
			if !ok {
				return nil, fmt.Errorf("bt: blackboard.%s: unsupported writable type %q", member.Name, member.Type)
			}
			host[member.Name] = value
		}
	}
	return host, nil
}

// LuaLeafTypes reports distinct Lua leaf types referenced in the document,
// sorted by type. Conditional branches are included without evaluating them.
func (document *TreeDocument) LuaLeafTypes() []string {
	types := make(map[string]struct{})
	seen := make(map[*NodeSpec]bool)
	var visit func(*NodeSpec)
	visit = func(node *NodeSpec) {
		if node == nil || seen[node] {
			return
		}
		seen[node] = true
		if IsValidLuaLeafType(node.Type) {
			types[node.Type] = struct{}{}
		}
		visit(node.Child)
		for index := range node.Children {
			visit(&node.Children[index])
		}
	}
	visit(document.Root)
	return sortedKeys(types)
}

// LuaLeafTrees lists the effective trees that reference a particular Lua leaf
// type, in sorted order. A source filename alone never selects a leaf.
func (set *TreeSet[B, E, P]) LuaLeafTrees(leafType string) []string {
	var names []string
	for _, name := range set.names {
		if slices.Contains(set.trees[name].document.LuaLeafTypes(), leafType) {
			names = append(names, name)
		}
	}
	return names
}

// LuaDocumentContext resolves a leaf by type using this set's effective
// declarations, including externally supplied shared keys and replacements.
// An empty treeName selects the only referencing tree, yields a standalone
// context for an unused leaf, or reports all candidates if ambiguous.
func (set *TreeSet[B, E, P]) LuaDocumentContext(leafType, treeName string) (analysis.DocumentContext, error) {
	leaf, ok := set.luaLeaves[leafType]
	if !ok {
		return analysis.DocumentContext{}, fmt.Errorf("bt: unknown Lua leaf type %q; known types: %s", leafType, strings.Join(set.luaTypes, ", "))
	}
	if treeName == "" {
		names := set.LuaLeafTrees(leafType)
		switch len(names) {
		case 0:
			return set.registry.LuaDocumentContext(leaf.descriptor, nil)
		case 1:
			treeName = names[0]
		default:
			return analysis.DocumentContext{}, fmt.Errorf("bt: ambiguous tree for Lua leaf %q; select one of: %s", leafType, strings.Join(names, ", "))
		}
	}
	keys, err := set.SharedBlackboardKeys(treeName)
	if err != nil {
		return analysis.DocumentContext{}, err
	}
	document := *set.trees[treeName].document
	document.SharedBlackboardKeys = keys
	return set.registry.LuaDocumentContext(leaf.descriptor, &document)
}
