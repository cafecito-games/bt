// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// DefaultLuaDefinitionsNamespace prefixes generated class and alias names when
// LuaDefinitionsOptions leaves Namespace empty.
const DefaultLuaDefinitionsNamespace = "BT"

var luaDefinitionsNamespacePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

// luaDefinitionsClassPattern bounds a declared LuaFieldDoc.Class to a plain
// identifier, so a host-supplied name cannot inject Lua into a class line.
var luaDefinitionsClassPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

// luaScalarTypeNames maps host API scalar type names onto Lua Language Server
// type names. Names absent from the table pass through unchanged, so a host may
// emit "table", "string", or its own alias name directly.
var luaScalarTypeNames = map[string]string{
	"bool":    "boolean",
	"int32":   "integer",
	"int64":   "integer",
	"float32": "number",
	"float64": "number",
}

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

	renderer := &luaDefinitionsRenderer{
		namespace:      namespace,
		enums:          make(map[string]bool, len(spec.ParameterEnums)),
		enumClasses:    make(map[string]string, len(spec.ParameterEnums)),
		emittedClasses: make(map[string]bool),
		shared:         make(map[string]string),
	}
	for _, enum := range spec.ParameterEnums {
		renderer.enums[enum.Name] = true
		renderer.enumClasses[renderer.className(enum.Name)] = enum.Name
	}
	if err := renderer.collectMethods(spec); err != nil {
		return nil, err
	}

	renderer.lines = append(renderer.lines, "---@meta _")
	for _, line := range options.Header {
		if strings.HasPrefix(line, "-") {
			renderer.lines = append(renderer.lines, line)
			continue
		}
		renderer.lines = append(renderer.lines, strings.TrimRight("-- "+line, " "))
	}
	renderer.lines = append(
		renderer.lines,
		fmt.Sprintf(`---@alias %s.Decision "success" | "failure" | "running"`, namespace),
		"",
	)

	for _, enum := range spec.ParameterEnums {
		values := make([]string, 0, len(enum.Values))
		for _, value := range enum.Values {
			encoded, err := json.Marshal(value.Value)
			if err != nil {
				return nil, fmt.Errorf("bt: encoding enum %q value %q: %w", enum.Name, value.Value, err)
			}
			values = append(values, string(encoded))
		}
		renderer.lines = append(
			renderer.lines,
			fmt.Sprintf("---@alias %s %s", renderer.className(enum.Name), strings.Join(values, " | ")),
			"",
		)
	}

	renderer.emitRecord("", "", spec.ContextFields)

	if len(renderer.conflicts) > 0 {
		return nil, fmt.Errorf(
			"bt: lua definitions have conflicting class name(s): %s",
			strings.Join(renderer.conflicts, ", "),
		)
	}

	if unreachable := renderer.unreachableMethodPaths(); len(unreachable) > 0 {
		return nil, fmt.Errorf(
			"bt: lua definitions cannot nest method(s) under missing context field path(s): %s",
			strings.Join(unreachable, ", "),
		)
	}

	return []byte(strings.Join(renderer.lines, "\n")), nil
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

// luaDefinitionsMethod is one query or action resolved to its parent path.
type luaDefinitionsMethod struct {
	name         string
	parameters   []LuaFunctionParamDoc
	returns      string
	returnNil    bool
	returnFields []LuaFieldDoc
	returnClass  string
	description  string
}

type luaDefinitionsRenderer struct {
	namespace string
	lines     []string
	// enums names every declared parameter enum, so a field or parameter
	// declared with an enum's name resolves to that enum's generated alias.
	enums map[string]bool
	// enumClasses maps each enum's rendered alias name back to the enum, so a
	// record that would shadow one is refused rather than silently emitted.
	enumClasses map[string]string
	// byParent preserves declaration order within each parent path.
	byParent map[string][]luaDefinitionsMethod
	// names answers whether a parent path declares a method of a given name.
	names map[string]map[string]bool
	// emitted records which parent paths produced a class.
	emitted map[string]bool
	// emittedClasses records which class names have already been rendered, so a
	// record declared under a shared Class renders exactly once.
	emittedClasses map[string]bool
	// shared maps a declared Class onto the path that first rendered it, for
	// diagnostics when a second path would contribute members to it.
	shared map[string]string
	// conflicts collects classes a second path tried to extend after the first
	// had already rendered them.
	conflicts []string
}

func (renderer *luaDefinitionsRenderer) collectMethods(spec LuaLeafAPISpec) error {
	renderer.byParent = make(map[string][]luaDefinitionsMethod)
	renderer.names = make(map[string]map[string]bool)
	renderer.emitted = make(map[string]bool)

	add := func(method luaDefinitionsMethod, qualifiedName string) error {
		parent, _, leaf := cutLast(qualifiedName, ".")
		if leaf == "" {
			return fmt.Errorf("bt: lua definitions method name %q must not be empty", qualifiedName)
		}
		if renderer.names[parent][leaf] {
			return fmt.Errorf("bt: lua definitions declare method %q more than once", qualifiedName)
		}
		method.name = leaf
		renderer.byParent[parent] = append(renderer.byParent[parent], method)
		if renderer.names[parent] == nil {
			renderer.names[parent] = make(map[string]bool)
		}
		renderer.names[parent][leaf] = true
		return nil
	}

	for _, query := range spec.Queries {
		err := add(luaDefinitionsMethod{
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
		err := add(luaDefinitionsMethod{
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
func (renderer *luaDefinitionsRenderer) unreachableMethodPaths() []string {
	var missing []string
	for _, query := range sortedKeys(renderer.byParent) {
		if query != "" && !renderer.emitted[query] {
			missing = append(missing, query)
		}
	}
	return missing
}

func (renderer *luaDefinitionsRenderer) className(path string) string {
	if path == "" {
		return renderer.namespace + ".Context"
	}
	var builder strings.Builder
	builder.WriteString(renderer.namespace)
	builder.WriteByte('.')
	for part := range strings.SplitSeq(strings.ReplaceAll(path, ".", "_"), "_") {
		builder.WriteString(titleCaseWord(part))
	}
	return builder.String()
}

// structuredClassName is the class name for a structured value: the declared
// Class when the host named one, so every path carrying that record shares a
// single class, and otherwise a name derived from the value's path.
func (renderer *luaDefinitionsRenderer) structuredClassName(path string, class string) string {
	if class != "" {
		// A declared Class is a host type name that is already cased the way
		// its author wrote it, so it is used verbatim rather than re-cased.
		return renderer.namespace + "." + class
	}
	return renderer.className(path)
}

// fieldType renders the Lua type of one field, emitting a nested class first
// when the field carries its own members or methods.
func (renderer *luaDefinitionsRenderer) fieldType(path string, field LuaFieldDoc, suppressNil bool) string {
	if len(field.Fields) == 0 && len(renderer.byParent[path]) == 0 {
		return renderer.typeExpression(field.Type, suppressNil)
	}
	renderer.emitRecord(path, field.Class, field.Fields)
	name := renderer.structuredClassName(path, field.Class)
	if field.Type == "list<table>" {
		name += "[]"
	}
	if field.Nullable && !suppressNil {
		// A structured value that may be absent is a union, the same as a
		// scalar that may be absent.
		name += " | nil"
	}
	return name
}

func (renderer *luaDefinitionsRenderer) methodType(path string, method luaDefinitionsMethod) string {
	parameters := make([]string, 0, len(method.parameters))
	for _, parameter := range method.parameters {
		// Optional means the argument may be omitted, which LuaLS writes as a
		// trailing "?". Nullable means it must be passed but may be nil, which
		// is a union. Collapsing the two would let a required argument be left
		// out.
		optional := ""
		if parameter.Optional {
			optional = "?"
		}
		parameterType := renderer.fieldType(path+"."+parameter.Name, LuaFieldDoc{
			Name:     parameter.Name,
			Type:     parameter.Type,
			Fields:   parameter.Fields,
			Nullable: parameter.Nullable,
			Class:    parameter.Class,
		}, parameter.Optional)
		parameters = append(parameters, parameter.Name+optional+": "+parameterType)
	}

	returnType := method.returns
	if method.returnNil && !strings.Contains(returnType, "nil") {
		returnType += "|nil"
	}
	returns := renderer.typeExpression(returnType, false)
	if len(method.returnFields) > 0 {
		resultPath := path + ".result"
		renderer.emitRecord(resultPath, method.returnClass, method.returnFields)
		returns = strings.Replace(returns, "table", renderer.structuredClassName(resultPath, method.returnClass), 1)
	}
	return "fun(" + strings.Join(parameters, ", ") + "): " + returns
}

type luaDefinitionsAnnotation struct {
	name        string
	annotation  string
	description string
}

// emitRecord appends the class for path. Nested classes are emitted first, so
// a reader meets every referenced type before the type that references it.
func (renderer *luaDefinitionsRenderer) emitRecord(path string, class string, fields []LuaFieldDoc) {
	renderer.emitted[path] = true
	if class != "" && !luaDefinitionsClassPattern.MatchString(class) {
		renderer.conflicts = append(renderer.conflicts, fmt.Sprintf(
			"%q (declared at %q) must match %s", class, path, luaDefinitionsClassPattern,
		))
		return
	}
	name := renderer.structuredClassName(path, class)
	if renderer.emittedClasses[name] {
		// Already rendered, because another path declared the same Class.
		// Methods attach to a path, so a second path carrying its own would be
		// silently dropped rather than merged.
		if len(renderer.byParent[path]) > 0 {
			renderer.conflicts = append(renderer.conflicts, fmt.Sprintf(
				"%s (declared at %q, already rendered from %q)", name, path, renderer.shared[name],
			))
		}
		return
	}
	if enum, shadowed := renderer.enumClasses[name]; shadowed {
		renderer.conflicts = append(renderer.conflicts, fmt.Sprintf(
			"%s (record at %q collides with the alias for enum %q)", name, path, enum,
		))
		return
	}
	renderer.emittedClasses[name] = true
	if class != "" {
		renderer.shared[name] = path
	}

	qualified := func(name string) string {
		if path == "" {
			return name
		}
		return path + "." + name
	}

	annotations := make([]luaDefinitionsAnnotation, 0, len(fields)+len(renderer.byParent[path]))
	for _, field := range fields {
		if renderer.names[path][field.Name] {
			// A method of the same name documents this field as callable.
			continue
		}
		name := field.Name
		if field.Nullable {
			name += "?"
		}
		annotations = append(annotations, luaDefinitionsAnnotation{
			name:        name,
			annotation:  renderer.fieldType(qualified(field.Name), field, field.Nullable),
			description: field.Description,
		})
	}
	for _, method := range renderer.byParent[path] {
		annotations = append(annotations, luaDefinitionsAnnotation{
			name:        method.name,
			annotation:  renderer.methodType(qualified(method.name), method),
			description: method.description,
		})
	}

	renderer.lines = append(renderer.lines, "---@class "+name)
	for _, entry := range annotations {
		line := "---@field " + entry.name + " " + entry.annotation + " " + collapseWhitespace(entry.description)
		renderer.lines = append(renderer.lines, strings.TrimRight(line, " "))
	}
	renderer.lines = append(renderer.lines, "")
}

// typeExpression maps a host API type name onto a Lua Language Server type
// expression: list<T> resolves to T[], declared enum names resolve to their
// generated alias, and union members that collapse onto the same Lua type
// (int32|int64 both map to integer) are deduplicated.
//
// suppressNil drops a nil member from the union, for a field or parameter
// already marked optional with "?", where "integer | nil" would be redundant.
func (renderer *luaDefinitionsRenderer) typeExpression(apiType string, suppressNil bool) string {
	if inner, found := strings.CutPrefix(apiType, "list<"); found {
		if element, closed := strings.CutSuffix(inner, ">"); closed {
			return renderer.typeExpression(element, false) + "[]"
		}
	}

	parts := strings.Split(apiType, "|")
	members := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		switch {
		case suppressNil && part == "nil" && len(parts) > 1:
			continue
		case renderer.enums[part]:
			part = renderer.className(part)
		default:
			if mapped, isScalar := luaScalarTypeNames[part]; isScalar {
				part = mapped
			}
		}
		if seen[part] {
			continue
		}
		seen[part] = true
		members = append(members, part)
	}
	return strings.Join(members, " | ")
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
