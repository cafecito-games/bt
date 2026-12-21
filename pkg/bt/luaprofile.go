// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/cafecito-games/luascript/pkg/analysis"
)

// LuaProfile builds a validated LuaScript analysis profile from this registry's
// LuaLeafAPIMetadata. Building a profile neither probes nor executes a leaf.
func (registry *Registry[B, E, P]) LuaProfile() (analysis.Profile, error) {
	spec, err := registry.LuaLeafAPIMetadata()
	if err != nil {
		return analysis.Profile{}, err
	}
	return BuildLuaProfile(spec)
}

// BuildLuaProfile projects a published LuaLeafAPISpec into a validated
// LuaScript profile. The returned function receives Context and Args by
// position. A document context can add that leaf's fields to Args.
func BuildLuaProfile(spec LuaLeafAPISpec) (analysis.Profile, error) {
	profile, err := projectLuaProfile(spec)
	if err != nil {
		return analysis.Profile{}, err
	}
	if _, err := analysis.ValidateProfile(profile); err != nil {
		return analysis.Profile{}, fmt.Errorf("bt: Lua profile: %w", err)
	}
	return profile, nil
}

func projectLuaProfile(spec LuaLeafAPISpec) (analysis.Profile, error) {
	if spec.APIVersion != LuaLeafAPIVersion {
		return analysis.Profile{}, fmt.Errorf("bt: unsupported api_version %d", spec.APIVersion)
	}
	if spec.TreeSchemaVersion != TreeSchemaVersion {
		return analysis.Profile{}, fmt.Errorf("bt: unsupported tree_schema_version %d", spec.TreeSchemaVersion)
	}
	if spec.Limits.MaxSourceBytes <= 0 {
		return analysis.Profile{}, fmt.Errorf("bt: limits.max_source_bytes must be positive")
	}
	// These declarations are always present on a published bt registry.
	// Accepting a truncated API would silently produce a different host.
	if len(spec.ContextFields) == 0 {
		return analysis.Profile{}, fmt.Errorf("bt: missing context_fields")
	}
	if len(spec.MemoryValueTypes) == 0 {
		return analysis.Profile{}, fmt.Errorf("bt: missing memory_value_types")
	}
	projector := luaProfileProjector{
		aliases: make(map[string]analysis.Type),
		classes: map[string]luaProfileRecord{"Args": {path: "Args"}},
		types:   map[string]analysis.TypeDefinition{"Args": {}},
	}
	if err := projector.collectMethods(spec); err != nil {
		return analysis.Profile{}, err
	}
	// Parameter and result records have synthetic paths for naming and
	// diagnostics. A dotted API name cannot reach them through a function.
	for _, parent := range sortedKeys(projector.byParent) {
		if strings.Count(parent, ".") >= analysis.MaxNestingDepth {
			return analysis.Profile{}, fmt.Errorf("bt: Lua method parent %q exceeds maximum nesting depth", parent)
		}
		for path := parent; path != ""; {
			prefix, _, name := cutLast(path, ".")
			if projector.names[prefix][name] {
				return analysis.Profile{}, fmt.Errorf("bt: unreachable Lua method parent %q through function %q", parent, path)
			}
			path = prefix
		}
	}
	for _, doc := range spec.MemoryValueTypes {
		name := string(doc.Type)
		if _, duplicate := projector.aliases[name]; duplicate {
			return analysis.Profile{}, fmt.Errorf("bt: duplicate memory_value_types.%s", name)
		}
		t, err := luaProfileMemoryType(doc)
		if err != nil {
			return analysis.Profile{}, err
		}
		projector.aliases[name] = t
	}
	// As in LuaDefinitions, enum names take precedence on the host surface.
	// A memory codec may use the same wire name, as in the swarm example.
	for _, enum := range spec.ParameterEnums {
		name := luaClassName(enum.Name)
		_, scalar := luaProfileScalar(enum.Name)
		if _, found := projector.classes[name]; found || scalar || enum.Name == "table" || enum.Name == "any" {
			return analysis.Profile{}, fmt.Errorf("bt: parameter_enums.%s conflicts with type %q", enum.Name, name)
		}
		t, err := luaProfileEnum(enum)
		if err != nil {
			return analysis.Profile{}, fmt.Errorf("bt: parameter_enums.%s: %w", enum.Name, err)
		}
		projector.aliases[enum.Name] = t
		projector.classes[name] = luaProfileRecord{path: "parameter_enums." + enum.Name}
	}
	if _, err := projector.record("", "", spec.ContextFields); err != nil {
		return analysis.Profile{}, err
	}
	if missing := projector.unreachableMethodPaths(); len(missing) != 0 {
		return analysis.Profile{}, fmt.Errorf("bt: unreachable Lua method parent(s): %s", strings.Join(missing, ", "))
	}

	var results []analysis.Type
	for _, status := range Statuses() {
		results = append(results, analysis.LiteralType(status.String()))
	}
	profile := analysis.DefaultProfile()
	profile.Compile.MaxSourceBytes = spec.Limits.MaxSourceBytes
	profile.Types = projector.types
	sets, err := projector.memoryKeySets(spec.MemoryPolicy)
	if err != nil {
		return analysis.Profile{}, err
	}
	profile.KeySets = sets
	profile.Chunk = &analysis.Chunk{
		Returns: analysis.ChunkReturnsFunction,
		Entry: &analysis.Entry{
			Params: []analysis.Parameter{
				{Name: "ctx", Type: analysis.NamedType("Context")},
				{Name: "args", Type: analysis.NamedType("Args")},
			},
			Returns: []analysis.Type{analysis.UnionType(results...)},
		},
	}
	return profile, nil
}

type luaProfileProjector struct {
	luaMethodIndex
	aliases map[string]analysis.Type
	classes map[string]luaProfileRecord
	types   map[string]analysis.TypeDefinition
}

type luaProfileRecord struct {
	path     string
	explicit bool
	fields   []LuaFieldDoc
}

func (p *luaProfileProjector) record(path, class string, fields []LuaFieldDoc) (analysis.Type, error) {
	name := luaClassName(path)
	if class != "" {
		if !luaDefinitionsClassPattern.MatchString(class) {
			return analysis.Type{}, fmt.Errorf("bt: %s has invalid class %q", path, class)
		}
		name = class
	}
	if previous, exists := p.classes[name]; exists {
		// Only an explicit shared class may have more than one path. A
		// path-specific method would leak onto the other instances.
		if class == "" || !previous.explicit || len(p.byParent[path]) > 0 ||
			len(p.byParent[previous.path]) > 0 || !reflect.DeepEqual(previous.fields, fields) {
			return analysis.Type{}, fmt.Errorf("bt: %q conflicts with %q for class %s", path, previous.path, name)
		}
		return analysis.NamedType(name), nil
	}
	p.classes[name] = luaProfileRecord{path: path, explicit: class != "", fields: fields}
	p.emitted[path] = true
	members := make(map[string]analysis.Field)
	prefix := path
	if prefix != "" {
		prefix += "."
	}
	for _, field := range fields {
		qualified := prefix + field.Name
		if _, duplicate := members[field.Name]; duplicate {
			return analysis.Type{}, fmt.Errorf("bt: duplicate field %q", qualified)
		}
		if p.names[path][field.Name] {
			// A method describes this field as callable.
			members[field.Name] = analysis.Field{}
			continue
		}
		t, err := p.value(qualified, field.Type, field.Nullable, field.Class, field.Fields)
		if err != nil {
			return analysis.Type{}, err
		}
		members[field.Name] = analysis.Field{Type: t, Documentation: field.Description}
	}
	for _, method := range p.byParent[path] {
		member, err := p.function(prefix+method.name, method)
		if err != nil {
			return analysis.Type{}, err
		}
		members[method.name] = member
	}
	p.types[name] = analysis.TypeDefinition{Fields: members}
	return analysis.NamedType(name), nil
}

func (p *luaProfileProjector) function(path string, method luaSurfaceMethod) (analysis.Field, error) {
	var signature analysis.Signature
	var help strings.Builder
	help.WriteString(method.description)
	for _, param := range method.parameters {
		t, err := p.value(path+"."+param.Name, param.Type, param.Nullable, param.Class, param.Fields)
		if err != nil {
			return analysis.Field{}, err
		}
		signature.Params = append(signature.Params, analysis.Parameter{
			Name: param.Name, Type: t, Optional: param.Optional,
		})
		// LuaScript stores help on the callable field, not on parameters.
		if param.Description != "" {
			fmt.Fprintf(&help, "\n\n`%s` — %s", param.Name, param.Description)
		}
	}
	result, err := p.value(path+".result", method.returns, method.returnNil, method.returnClass, method.returnFields)
	if err != nil {
		return analysis.Field{}, err
	}
	signature.Returns = []analysis.Type{result}
	if err := p.bindMemory(path, method.name, &signature); err != nil {
		return analysis.Field{}, err
	}
	member := analysis.Field{Type: analysis.FunctionType(signature), Documentation: strings.TrimSpace(help.String())}
	if method.channel != "" {
		member.Effects = []string{method.channel}
	}
	return member, nil
}

func (p *luaProfileProjector) value(path, raw string, nullable bool, class string, fields []LuaFieldDoc) (analysis.Type, error) {
	if strings.Count(path, ".") >= analysis.MaxNestingDepth {
		return analysis.Type{}, fmt.Errorf("bt: %s exceeds maximum Lua profile nesting depth", path)
	}
	structured := len(fields) > 0 || class != "" || len(p.byParent[path]) > 0
	var alternatives []analysis.Type
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(raw, "|") {
		part = strings.TrimSpace(part)
		if part == "nil" {
			nullable = true
			continue
		}
		element, list := strings.CutPrefix(part, "list<")
		if list {
			var closed bool
			element, closed = strings.CutSuffix(element, ">")
			if !closed {
				return analysis.Type{}, fmt.Errorf("bt: %s has malformed list type %q", path, part)
			}
			element = strings.TrimSpace(element)
		}
		t, known := luaProfileScalar(element)
		switch {
		case structured && element == "table":
			var err error
			t, err = p.record(path, class, fields)
			if err != nil {
				return analysis.Type{}, err
			}
		case structured:
			return analysis.Type{}, fmt.Errorf("bt: %s cannot declare fields or methods on %q", path, part)
		case element == "table" || element == "any":
			// A table without a declared shape is open (for example ctx.env).
			// A bare any also accepts explicit nil, as in ctx.emit(name, nil).
			t = analysis.DynamicType()
			nullable = nullable || (element == "any" && !list)
		case !known:
			t, known = p.aliases[element]
			if !known {
				return analysis.Type{}, fmt.Errorf("bt: %s has unresolved Lua type %q", path, element)
			}
		}
		if list {
			t = analysis.ListType(t)
		}
		if key := t.String(); !seen[key] {
			seen[key] = true
			alternatives = append(alternatives, t)
		}
	}
	if len(alternatives) == 0 {
		if structured {
			return analysis.Type{}, fmt.Errorf("bt: %s requires a table type", path)
		}
		return analysis.NamedType(analysis.TypeNil), nil
	}
	t := luaProfileUnion(alternatives)
	if nullable {
		t = analysis.OptionalType(t)
	}
	return t, nil
}

func luaProfileUnion(types []analysis.Type) analysis.Type {
	if len(types) == 1 {
		return types[0]
	}
	return analysis.UnionType(types...)
}

func luaProfileEnum(enum EnumSpec) (analysis.Type, error) {
	if _, err := validateEnumMembers(enum); err != nil {
		return analysis.Type{}, err
	}
	values := make([]analysis.Type, 0, len(enum.Values))
	for _, member := range enum.Values {
		values = append(values, analysis.LiteralType(member.Value))
	}
	return luaProfileUnion(values), nil
}

func luaProfileScalar(name string) (analysis.Type, bool) {
	switch name {
	case "bool", "boolean":
		return analysis.NamedType(analysis.TypeBoolean), true
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "integer":
		return analysis.NamedType(analysis.TypeInteger), true
	case "float32", "float64", "number":
		return analysis.NamedType(analysis.TypeNumber), true
	case "string", "nil":
		return analysis.NamedType(name), true
	}
	return analysis.Type{}, false
}

// luaProfileMemoryType resolves a wire name to its non-nil Lua representation
// for both the host profile and a document's typed memory keys.
func luaProfileMemoryType(doc MemoryValueTypeDoc) (analysis.Type, error) {
	name := string(doc.Type)
	scalar, known := luaProfileScalar(name)
	if doc.Type.IsBuiltin() {
		if doc.LuaType != "" {
			return analysis.Type{}, fmt.Errorf("bt: memory_value_types.%s.lua_type cannot override a built-in type", name)
		}
		return scalar, nil
	}
	if known || name == "" || name == "any" || name == "table" || strings.ContainsAny(name, "|<>") {
		return analysis.Type{}, fmt.Errorf("bt: invalid memory_value_types name %q", name)
	}
	switch doc.LuaType {
	case "", "any", "table":
		return analysis.DynamicType(), nil
	}
	if t, ok := luaProfileScalar(doc.LuaType); ok && t.Name != analysis.TypeNil {
		return t, nil
	}
	return analysis.Type{}, fmt.Errorf("bt: memory_value_types.%s.lua_type has unresolved Lua type %q", name, doc.LuaType)
}
