// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

// DefaultLuaDefinitionsNamespace prefixes generated class and alias names when
// LuaDefinitionsOptions leaves Namespace empty.
const DefaultLuaDefinitionsNamespace = "BT"

var luaDefinitionsNamespacePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

// luaDefinitionsClassPattern bounds a declared LuaFieldDoc.Class to a plain
// identifier, so a host-supplied name cannot inject Lua into a class line.
var luaDefinitionsClassPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

// LuaDefinitionsOptions configures RenderLuaDefinitions.
type LuaDefinitionsOptions struct {
	// Namespace prefixes every generated class and alias name. "BT" produces
	// BT.Context and BT.Decision. Defaults to DefaultLuaDefinitionsNamespace.
	Namespace string
	// Header lines are emitted verbatim as Lua comments below the ---@meta tag.
	// Each line is prefixed with "-- " unless it already starts with "-".
	Header []string
}

func (options LuaDefinitionsOptions) namespace() string {
	if options.Namespace == "" {
		return DefaultLuaDefinitionsNamespace
	}
	return options.Namespace
}

// RenderLuaDefinitions renders spec as a Lua Language Server (`---@meta`)
// definitions file describing the leaf context: one `---@class` per structured
// value, one `---@field` per context field, query, and action, and one
// `---@alias` per parameter enum. Field descriptions carry through as hover
// documentation.
//
// Queries and actions nest by dotted name: a query named
// "blackboard.custom.get" becomes a method on the class generated for the
// "custom" field of the "blackboard" context field. A method shadows a context
// field of the same name, letting a host document a callable field as a
// function signature rather than an opaque type.
//
// The projection onto Lua types -- which Lua type each host scalar becomes,
// how a list and a union are written, how classes are laid out -- belongs to
// luascript, which owns the marshalling those types describe. What stays here
// is bt's own: the path model that gives each structured value its class name,
// the status alias, and the fail-closed checks that refuse a surface whose
// documentation would not describe it.
//
// Output is deterministic: the same spec always renders byte-identical bytes.
func RenderLuaDefinitions(spec LuaLeafAPISpec, options LuaDefinitionsOptions) ([]byte, error) {
	namespace := options.namespace()
	if !luaDefinitionsNamespacePattern.MatchString(namespace) {
		return nil, fmt.Errorf(
			"bt: lua definitions namespace %q must match %s",
			namespace,
			luaDefinitionsNamespacePattern,
		)
	}

	projector := &luaDefinitionsProjector{
		namespace:   namespace,
		enums:       make(map[string]bool, len(spec.ParameterEnums)),
		enumClasses: make(map[string]string, len(spec.ParameterEnums)),
		classPaths:  make(map[string]string),
		memoryTypes: make(map[string]string, len(spec.MemoryValueTypes)),
	}
	for _, memoryType := range spec.MemoryValueTypes {
		if memoryType.Type.IsBuiltin() {
			continue
		}
		projector.memoryTypes[string(memoryType.Type)] = memoryType.LuaType
	}
	for _, enum := range spec.ParameterEnums {
		projector.enums[enum.Name] = true
		projector.enumClasses[projector.className(enum.Name)] = enum.Name
	}
	if err := projector.collectMethods(spec); err != nil {
		return nil, err
	}

	surface := luascript.HostSurface{
		Enums: make([]luascript.SurfaceEnum, 0, len(spec.ParameterEnums)+1),
	}
	surface.Enums = append(surface.Enums, luascript.SurfaceEnum{
		Name:        namespace + ".Decision",
		Description: "The status a leaf returns.",
		Values:      []string{"success", "failure", "running"},
	})
	for _, enum := range spec.ParameterEnums {
		values := make([]string, 0, len(enum.Values))
		for _, value := range enum.Values {
			values = append(values, value.Value)
		}
		surface.Enums = append(surface.Enums, luascript.SurfaceEnum{
			Name:        projector.className(enum.Name),
			Description: enum.Description,
			Values:      values,
		})
	}

	projector.projectRecord("", "", "The context one leaf invocation receives.", spec.ContextFields)
	surface.Handles = projector.handles

	if len(projector.conflicts) > 0 {
		return nil, fmt.Errorf(
			"bt: lua definitions have conflicting class name(s): %s",
			strings.Join(projector.conflicts, ", "),
		)
	}
	if unreachable := projector.unreachableMethodPaths(); len(unreachable) > 0 {
		return nil, fmt.Errorf(
			"bt: lua definitions cannot nest method(s) under missing context field path(s): %s",
			strings.Join(unreachable, ", "),
		)
	}

	rendered, err := luascript.RenderDefinitions(surface, luascript.DefinitionsOptions{
		MetaName: "_",
		Header:   options.Header,
	})
	if err != nil {
		return nil, fmt.Errorf("bt: rendering lua definitions: %w", err)
	}
	return rendered, nil
}

// LuaDefinitions renders this registry's host surface as Lua Language Server
// definitions. It is shorthand for LuaLeafAPIMetadata followed by
// RenderLuaDefinitions.
func (registry *Registry[B, E, P]) LuaDefinitions(options LuaDefinitionsOptions) ([]byte, error) {
	spec, err := registry.LuaLeafAPIMetadata()
	if err != nil {
		return nil, err
	}
	return RenderLuaDefinitions(spec, options)
}

// luaSurfaceMethod is one query or action resolved to its parent path.
type luaSurfaceMethod struct {
	channel      string
	name         string
	parameters   []LuaFunctionParamDoc
	returns      string
	returnNil    bool
	returnFields []LuaFieldDoc
	returnClass  string
	description  string
}

// luaDefinitionsProjector turns a LuaLeafAPISpec into a luascript.HostSurface.
type luaDefinitionsProjector struct {
	namespace string
	handles   []luascript.SurfaceHandle
	// enums names every declared parameter enum, so a field or parameter
	// declared with an enum's name resolves to that enum's generated alias.
	enums map[string]bool
	// enumClasses maps each enum's rendered alias name back to the enum, so a
	// record that would shadow one is refused rather than silently emitted.
	enumClasses map[string]string
	// memoryTypes maps each host-registered memory type's wire name to the Lua
	// type its codec named, or to the empty string when the codec named none.
	// The built-in types are absent: the renderer already knows their Lua
	// types, and a host cannot redefine them.
	memoryTypes map[string]string
	luaMethodIndex
	// classPaths maps each projected class name onto the path that produced it,
	// so a record reachable from several paths is projected once and the second
	// path is checked rather than silently dropped.
	classPaths map[string]string
	// conflicts collects classes a second path tried to extend after the first
	// had already been projected.
	conflicts []string
}

// luaMethodIndex gives both Lua projections the same dotted paths and shadowing rules.
type luaMethodIndex struct {
	// byParent preserves declaration order within each parent path.
	byParent map[string][]luaSurfaceMethod
	// names answers whether a parent path declares a method of a given name.
	names map[string]map[string]bool
	// emitted records which parent paths produced a class.
	emitted map[string]bool
}

func (projector *luaMethodIndex) collectMethods(spec LuaLeafAPISpec) error {
	projector.byParent = make(map[string][]luaSurfaceMethod)
	projector.names = make(map[string]map[string]bool)
	projector.emitted = make(map[string]bool)

	add := func(method luaSurfaceMethod, qualifiedName string) error {
		parent, _, leaf := cutLast(qualifiedName, ".")
		if leaf == "" || strings.HasPrefix(qualifiedName, ".") || strings.Contains(qualifiedName, "..") {
			return fmt.Errorf("bt: lua method name %q has an empty component", qualifiedName)
		}
		if projector.names[parent][leaf] {
			return fmt.Errorf("bt: lua API declares method %q more than once", qualifiedName)
		}
		method.name = leaf
		projector.byParent[parent] = append(projector.byParent[parent], method)
		if projector.names[parent] == nil {
			projector.names[parent] = make(map[string]bool)
		}
		projector.names[parent][leaf] = true
		return nil
	}

	for _, query := range spec.Queries {
		err := add(luaSurfaceMethod{
			parameters:   query.Parameters,
			returns:      query.Returns,
			returnNil:    query.Nullable,
			returnFields: query.ReturnFields,
			returnClass:  query.ReturnClass,
			description:  query.Description,
		}, query.Name)
		if err != nil {
			return err
		}
	}
	for _, action := range spec.Actions {
		err := add(luaSurfaceMethod{
			channel:      action.Channel,
			parameters:   action.Parameters,
			returns:      action.Returns,
			returnNil:    action.Nullable,
			returnFields: action.ReturnFields,
			returnClass:  action.ReturnClass,
			description:  action.Description,
		}, action.Name)
		if err != nil {
			return err
		}
	}
	return nil
}

// unreachableMethodPaths lists parent paths that declared methods but never
// produced a class, which means the methods would be silently dropped.
func (projector *luaMethodIndex) unreachableMethodPaths() []string {
	var missing []string
	for _, query := range sortedKeys(projector.byParent) {
		if query != "" && !projector.emitted[query] {
			missing = append(missing, query)
		}
	}
	return missing
}

func (projector *luaDefinitionsProjector) className(path string) string {
	return projector.namespace + "." + luaClassName(path)
}

func luaClassName(path string) string {
	if path == "" {
		return "Context"
	}
	var builder strings.Builder
	for part := range strings.SplitSeq(strings.ReplaceAll(path, ".", "_"), "_") {
		builder.WriteString(titleCaseWord(part))
	}
	return builder.String()
}

// structuredClassName is the class name for a structured value: the declared
// Class when the host named one, so every path carrying that record shares a
// single class, and otherwise a name derived from the value's path.
func (projector *luaDefinitionsProjector) structuredClassName(path string, class string) string {
	if class != "" {
		// A declared Class is a host type name that is already cased the way
		// its author wrote it, so it is used verbatim rather than re-cased.
		return projector.namespace + "." + class
	}
	return projector.className(path)
}

// projectRecord appends one SurfaceHandle for the structured value at path and
// returns its class name. A class already projected from another path is
// returned without being projected twice, which is how a record reachable from
// several paths stays one type.
// description is set only for the context itself: a record reachable from
// several paths has no description of its own in the spec, and borrowing one
// from whichever field or parameter reached it first would read as the record's
// own documentation while being arbitrary.
func (projector *luaDefinitionsProjector) projectRecord(
	path string,
	class string,
	description string,
	fields []LuaFieldDoc,
) string {
	projector.emitted[path] = true
	if class != "" && !luaDefinitionsClassPattern.MatchString(class) {
		projector.conflicts = append(projector.conflicts, fmt.Sprintf(
			"%q (declared at %q) must match %s", class, path, luaDefinitionsClassPattern,
		))
		return ""
	}
	name := projector.structuredClassName(path, class)
	if first, already := projector.classPaths[name]; already {
		// Methods attach to a path, so a second path carrying its own would be
		// silently dropped rather than merged.
		if len(projector.byParent[path]) > 0 {
			projector.conflicts = append(projector.conflicts, fmt.Sprintf(
				"%s (declared at %q, already rendered from %q)", name, path, first,
			))
		}
		return name
	}
	if enum, shadowed := projector.enumClasses[name]; shadowed {
		projector.conflicts = append(projector.conflicts, fmt.Sprintf(
			"%s (record at %q collides with the alias for enum %q)", name, path, enum,
		))
		return ""
	}
	projector.classPaths[name] = path

	// Reserve this handle's slot before recursing, so a nested record cannot
	// claim the same class name through a different path.
	index := len(projector.handles)
	projector.handles = append(projector.handles, luascript.SurfaceHandle{})

	qualified := func(leaf string) string {
		if path == "" {
			return leaf
		}
		return path + "." + leaf
	}

	surfaceFields := make([]luascript.SurfaceField, 0, len(fields))
	for _, field := range fields {
		if projector.names[path][field.Name] {
			// A method of the same name documents this field as callable.
			continue
		}
		surfaceFields = append(surfaceFields, projector.projectField(qualified(field.Name), field))
	}

	functions := make([]luascript.SurfaceFunction, 0, len(projector.byParent[path]))
	for _, method := range projector.byParent[path] {
		functions = append(functions, projector.projectMethod(qualified(method.name), method))
	}

	projector.handles[index] = luascript.SurfaceHandle{
		// Name identifies the handle to luascript, which bounds it to letters,
		// digits and underscores; ClassName is the dotted name a leaf author
		// annotates against.
		Name:        strings.NewReplacer(".", "_", "-", "_").Replace(name),
		ClassName:   name,
		Description: collapseWhitespace(description),
		Fields:      surfaceFields,
		Functions:   functions,
	}
	return name
}

// projectField renders one field, projecting a class for it first when the
// field carries its own members or methods.
func (projector *luaDefinitionsProjector) projectField(path string, field LuaFieldDoc) luascript.SurfaceField {
	projected := luascript.SurfaceField{
		Name:        field.Name,
		Description: collapseWhitespace(field.Description),
	}
	if len(field.Fields) == 0 && len(projector.byParent[path]) == 0 {
		// On a field, LuaLS's "?" already means "may be nil": there is no call
		// site for an argument to be omitted from. So a nullable field renders
		// as "name?" with nil dropped from its union, which is what bt has
		// always emitted, and a field that merely carries nil among its types
		// keeps it there.
		resolved, carriesNil := projector.typeExpression(field.Type, field.Nullable)
		if carriesNil {
			projected.Type = resolved
			projected.Optional = true
			return projected
		}
		projected.Type = resolved
		return projected
	}
	name := projector.projectRecord(path, field.Class, "", field.Fields)
	if field.Type == "list<table>" {
		// A list of records is never itself nil here: an absent list reaches
		// Lua as an empty one.
		projected.Type = name + "[]"
		return projected
	}
	projected.Type = name
	projected.Optional = field.Nullable
	return projected
}

func (projector *luaDefinitionsProjector) projectMethod(
	path string,
	method luaSurfaceMethod,
) luascript.SurfaceFunction {
	projected := luascript.SurfaceFunction{
		Name:        method.name,
		Description: collapseWhitespace(method.description),
	}
	for _, parameter := range method.parameters {
		// Optional means the argument may be omitted, which LuaLS writes as a
		// trailing "?". Nullable means it must be passed but may be nil, which
		// is a union. Collapsing the two would let a required argument be left
		// out, so each is carried separately.
		projectedParam := luascript.SurfaceParam{
			Name:        parameter.Name,
			Description: collapseWhitespace(parameter.Description),
			Optional:    parameter.Optional,
		}
		if len(parameter.Fields) > 0 {
			projectedParam.Type = projector.projectRecord(
				path+"."+parameter.Name, parameter.Class, "", parameter.Fields)
			projectedParam.Nullable = parameter.Nullable
		} else {
			projectedParam.Type, projectedParam.Nullable =
				projector.typeExpression(parameter.Type, parameter.Nullable)
		}
		projected.Params = append(projected.Params, projectedParam)
	}

	// A host may say a return is nullable either with the flag or with a nil
	// member in the type, so both are normalized before the class name, when
	// there is one, replaces the "table" the spec declared.
	returnType, returnNullable := projector.typeExpression(method.returns, method.returnNil)
	returned := luascript.SurfaceReturn{Type: returnType, Nullable: returnNullable}
	if len(method.returnFields) > 0 {
		// A return's record hangs off ".result" under the method's own path, so
		// an undeclared one is named for what it is: observe yields
		// <namespace>.ObserveResult.
		name := projector.projectRecord(path+".result", method.returnClass, "", method.returnFields)
		if strings.HasPrefix(returnType, "list<") {
			returned.Type = name + "[]"
			returned.Nullable = false
		} else {
			returned.Type = name
		}
	}
	projected.Returns = []luascript.SurfaceReturn{returned}
	return projected
}

// typeExpression resolves the bt-specific parts of a host API type name and
// leaves the rest to luascript: a declared enum name becomes that enum's
// generated alias, and a nil member becomes the structured Nullable flag so
// luascript can tell "may be omitted" from "may be nil". Scalar mapping, list
// syntax and union deduplication are luascript's.
func (projector *luaDefinitionsProjector) typeExpression(
	apiType string,
	nullable bool,
) (string, bool) {
	if inner, found := strings.CutPrefix(apiType, "list<"); found {
		if element, closed := strings.CutSuffix(inner, ">"); closed {
			elementType, _ := projector.typeExpression(element, false)
			return "list<" + elementType + ">", nullable
		}
	}

	parts := strings.Split(apiType, "|")
	members := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		switch {
		case part == "nil":
			// A nil member is the nullable flag, not a type.
			nullable = true
			continue
		case projector.enums[part]:
			part = projector.className(part)
		default:
			if luaType, registered := projector.memoryTypes[part]; registered {
				if luaType == "" {
					// The codec named no Lua type, so nothing here can name
					// one either. A union with an unresolvable member would
					// not type-check at all, and any does, at the cost of
					// checking the members the renderer does know.
					return "any", nullable
				}
				part = luaType
			}
		}
		members = append(members, part)
	}
	if len(members) == 0 {
		// A type of exactly "nil" carries no other member to be nullable about.
		return "nil", false
	}
	return strings.Join(members, "|"), nullable
}

// titleCaseWord uppercases the first letter of each run of letters and
// lowercases the rest, so "last_seen_x" yields "LastSeenX".
func titleCaseWord(word string) string {
	runes := []rune(word)
	previousWasLetter := false
	for index, letter := range runes {
		switch {
		case !unicode.IsLetter(letter):
			previousWasLetter = false
		case previousWasLetter:
			runes[index] = unicode.ToLower(letter)
		default:
			runes[index] = unicode.ToUpper(letter)
			previousWasLetter = true
		}
	}
	return string(runes)
}

func collapseWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// cutLast splits text at the final occurrence of separator.
func cutLast(text string, separator string) (before string, found bool, after string) {
	index := strings.LastIndex(text, separator)
	if index < 0 {
		return "", false, text
	}
	return text[:index], true, text[index+len(separator):]
}
