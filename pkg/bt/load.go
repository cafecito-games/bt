// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

// TreeCompileLimits bounds the structural size of a single compiled tree
// document. Zero fields disable the corresponding limit.
type TreeCompileLimits struct {
	MaxNodes int
	MaxDepth int
}

type compiledTree[B, E, P any] struct {
	document           *TreeDocument
	source             string
	raw                []byte
	root               *compiledNode[B, E, P]
	labels             []LabeledNode
	sharedMemorySchema *compiledMemorySchema
}

type compiledLiteral struct {
	index int
	value reflect.Value
}

type compiledBind[P any] struct {
	index    int
	resolver bindingResolver[P]
}

type compiledNode[B, E, P any] struct {
	registration *nodeRegistration
	luaLeaf      *compiledLuaLeaf[B, E]
	source       string
	nodePath     string
	label        string
	include      string
	literals     []compiledLiteral
	binds        []compiledBind[P]
	children     []*compiledNode[B, E, P]
	child        *compiledNode[B, E, P]
}

func (compiled *compiledNode[B, E, P]) typeName() string {
	if compiled.luaLeaf != nil {
		return compiled.luaLeaf.descriptor.Type
	}
	return compiled.registration.name
}

type compileBudget struct {
	limits TreeCompileLimits
	nodes  int
}

func (budget *compileBudget) enterNode(source, nodePath string, depth int) error {
	if budget == nil {
		return nil
	}
	if budget.limits.MaxDepth > 0 && depth > budget.limits.MaxDepth {
		return &TreeDepthLimitError{
			Source:   source,
			Path:     nodePath,
			Depth:    depth,
			MaxDepth: budget.limits.MaxDepth,
		}
	}
	budget.nodes++
	if budget.limits.MaxNodes > 0 && budget.nodes > budget.limits.MaxNodes {
		return &TreeNodeCountLimitError{
			Source:   source,
			Path:     nodePath,
			Nodes:    budget.nodes,
			MaxNodes: budget.limits.MaxNodes,
		}
	}
	return nil
}

// ParseTreeDocument decodes and validates one tree document from JSON bytes
// against registry (and optional Lua leaf descriptors) without registering it.
func (registry *Registry[B, E, P]) ParseTreeDocument(
	data []byte,
	source string,
	luaLeaves []LuaLeafDescriptor,
) (*TreeDocument, error) {
	compiledLeaves, _, err := registry.compileLuaLeaves(luaLeaves)
	if err != nil {
		return nil, err
	}
	tree, err := registry.compileTreeDocument(data, source, compiledLeaves, nil, TreeCompileLimits{})
	if err != nil {
		return nil, err
	}
	return tree.document, nil
}

func (registry *Registry[B, E, P]) compileTreeDocument(
	data []byte,
	source string,
	luaLeaves map[string]*compiledLuaLeaf[B, E],
	externalSharedKeys []MemoryKeyDeclaration,
	limits TreeCompileLimits,
) (*compiledTree[B, E, P], error) {
	document, err := DecodeLuaTreeDeclarations(data, source)
	if err != nil {
		return nil, err
	}

	sharedKeys := document.SharedBlackboardKeys
	if len(externalSharedKeys) > 0 {
		if len(sharedKeys) > 0 {
			return nil, &MemoryDeclarationError{
				Scope:  "behavior tree shared_blackboard_keys",
				Source: source,
				Reason: "shared_blackboard_keys declared both inline in document and externally",
			}
		}
		sharedKeys = externalSharedKeys
	}

	bridge, err := registry.LuaBridge()
	if err != nil {
		return nil, err
	}
	sharedSchema, err := compileMemorySchema(
		"behavior tree shared_blackboard_keys",
		source,
		sharedKeys,
		bridge.maxSharedKeys,
		bridge.memoryTypeSpecs(),
	)
	if err != nil {
		return nil, err
	}

	var budget *compileBudget
	if limits.MaxNodes > 0 || limits.MaxDepth > 0 {
		budget = &compileBudget{limits: limits}
	}
	root, err := registry.compileNode(document.Root, source, "root", luaLeaves, budget, 1)
	if err != nil {
		return nil, err
	}
	labels, err := collectLabels(root, source)
	if err != nil {
		return nil, err
	}
	return &compiledTree[B, E, P]{
		document:           document,
		source:             source,
		raw:                bytes.Clone(data),
		root:               root,
		labels:             labels,
		sharedMemorySchema: sharedSchema,
	}, nil
}

// DecodeLuaTreeDeclarations strictly decodes a tree and checks its header
// without compiling nodes, loading leaf sources, or invoking a Lua VM.
// BuildLuaDocumentContext checks the selected leaf and shared memory schema.
// Use Registry.ParseTreeDocument for full compilation and binding checks.
func DecodeLuaTreeDeclarations(data []byte, source string) (*TreeDocument, error) {
	document, err := decodeTreeDocument(data, source)
	if err != nil {
		return nil, err
	}
	if err := validateDocumentShape(data, source, true); err != nil {
		return nil, err
	}
	if err := document.validateHeader(source); err != nil {
		return nil, err
	}
	return document, nil
}

func (document *TreeDocument) validateHeader(source string) error {
	if document.SchemaVersion != TreeSchemaVersion {
		return &SchemaVersionError{Source: source, Got: document.SchemaVersion, Want: TreeSchemaVersion}
	}
	if document.Name == "" {
		return &MissingDocumentFieldError{Source: source, Field: "name"}
	}
	if document.Root == nil {
		return &MissingDocumentFieldError{Source: source, Field: "root"}
	}
	return nil
}

func decodeTreeDocument(data []byte, source string) (*TreeDocument, error) {
	if !utf8.Valid(data) {
		return nil, &DocumentDecodeError{Source: source, Err: errors.New("document must be valid UTF-8")}
	}
	if err := validateJSONUnicodeEscapes(data, source); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	document := &TreeDocument{}
	if err := decoder.Decode(document); err != nil {
		return nil, &DocumentDecodeError{Source: source, Err: err}
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected content after the document")
		}
		return nil, &DocumentDecodeError{Source: source, Err: fmt.Errorf("trailing data after the document: %w", err)}
	}
	return document, nil
}

type shapeObjectKind uint8

const (
	shapeObjectStruct shapeObjectKind = iota
	shapeObjectParamsMap
	shapeObjectBindMap
	shapeObjectOpaque
)

func validateDocumentShape(data []byte, source string, isTreeDocument bool) error {
	if !utf8.Valid(data) {
		return &DocumentDecodeError{Source: source, Err: errors.New("document must be valid UTF-8")}
	}
	if err := validateJSONUnicodeEscapes(data, source); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return scanValue(decoder, "", source, false, shapeObjectStruct, isTreeDocument)
}

// validateJSONUnicodeEscapes rejects unpaired UTF-16 surrogate escapes inside
// JSON string literals so encoding/json cannot silently coerce invalid Unicode
// into U+FFFD replacement characters.
func validateJSONUnicodeEscapes(data []byte, source string) error {
	inString := false
	for index := 0; index < len(data); index++ {
		currentByte := data[index]
		if !inString {
			if currentByte == '"' {
				inString = true
			}
			continue
		}
		if currentByte == '"' {
			inString = false
			continue
		}
		if currentByte != '\\' {
			continue
		}
		index++
		if index >= len(data) {
			return nil
		}
		if data[index] != 'u' {
			continue
		}
		codeUnit, ok := parseJSONHexUnit(data, index+1)
		if !ok {
			return nil
		}
		index += 4
		if codeUnit >= 0xD800 && codeUnit <= 0xDBFF {
			if index+6 >= len(data) || data[index+1] != '\\' || data[index+2] != 'u' {
				return &DocumentDecodeError{
					Source: source,
					Err:    fmt.Errorf("unpaired UTF-16 high surrogate \\u%04x", codeUnit),
				}
			}
			lowUnit, lowOK := parseJSONHexUnit(data, index+3)
			if !lowOK || lowUnit < 0xDC00 || lowUnit > 0xDFFF {
				return &DocumentDecodeError{
					Source: source,
					Err:    fmt.Errorf("unpaired UTF-16 high surrogate \\u%04x", codeUnit),
				}
			}
			index += 6
			continue
		}
		if codeUnit >= 0xDC00 && codeUnit <= 0xDFFF {
			return &DocumentDecodeError{
				Source: source,
				Err:    fmt.Errorf("unpaired UTF-16 low surrogate \\u%04x", codeUnit),
			}
		}
	}
	return nil
}

func parseJSONHexUnit(data []byte, start int) (uint16, bool) {
	if start+4 > len(data) {
		return 0, false
	}
	parsed, err := strconv.ParseUint(string(data[start:start+4]), 16, 16)
	if err != nil {
		return 0, false
	}
	return uint16(parsed), true
}

func isCanonicalStructKey(key string) bool {
	if key == "" {
		return false
	}
	for index := range len(key) {
		currentByte := key[index]
		if (currentByte < 'a' || currentByte > 'z') && currentByte != '_' {
			return false
		}
	}
	return true
}

func scanValue(
	decoder *json.Decoder,
	valuePath string,
	source string,
	allowEmptyString bool,
	objectKind shapeObjectKind,
	isTreeDocument bool,
) error {
	token, err := decoder.Token()
	if err != nil {
		return &DocumentDecodeError{Source: source, Err: err}
	}
	switch typed := token.(type) {
	case json.Delim:
		switch typed {
		case '{':
			return scanObject(decoder, valuePath, source, objectKind, isTreeDocument)
		case '[':
			elementKind := shapeObjectOpaque
			if objectKind == shapeObjectStruct {
				elementKind = shapeObjectStruct
			}
			return scanArray(decoder, valuePath, source, elementKind, isTreeDocument)
		default:
			return &DocumentDecodeError{Source: source, Err: fmt.Errorf("unexpected %q at %s", typed, shapePath(valuePath))}
		}
	case nil:
		return &NullValueError{Source: source, Path: shapePath(valuePath)}
	case string:
		if typed == "" && !allowEmptyString {
			return &EmptyStringError{Source: source, Path: shapePath(valuePath)}
		}
	}
	return nil
}

func scanObject(
	decoder *json.Decoder,
	valuePath string,
	source string,
	objectKind shapeObjectKind,
	isTreeDocument bool,
) error {
	seen := map[string]struct{}{}
	allowEmptyChildren := objectKind == shapeObjectParamsMap
	for {
		token, err := decoder.Token()
		if err != nil {
			return &DocumentDecodeError{Source: source, Err: err}
		}
		if delim, isDelim := token.(json.Delim); isDelim && delim == '}' {
			return nil
		}
		key, isKey := token.(string)
		if !isKey {
			return &DocumentDecodeError{Source: source, Err: fmt.Errorf("non-string object key at %s", shapePath(valuePath))}
		}
		childPath := key
		if valuePath != "" {
			childPath = valuePath + "." + key
		}
		if objectKind == shapeObjectStruct {
			foldedKey := strings.ToLower(key)
			if _, duplicate := seen[foldedKey]; duplicate {
				return &DuplicateKeyError{Source: source, Path: childPath, Key: key}
			}
			if !isCanonicalStructKey(key) {
				return &DocumentDecodeError{
					Source: source,
					Err:    fmt.Errorf("non-canonical field name %q at %s; struct keys must be lowercase ASCII", key, childPath),
				}
			}
			seen[foldedKey] = struct{}{}
		} else {
			if _, duplicate := seen[key]; duplicate {
				return &DuplicateKeyError{Source: source, Path: childPath, Key: key}
			}
			seen[key] = struct{}{}
		}
		childObjectKind := shapeObjectOpaque
		allowEmptyForKey := allowEmptyChildren
		if objectKind == shapeObjectStruct {
			childObjectKind = shapeObjectStruct
			// Custom memory codecs may publish an empty description.
			if key == "default" || key == "description" {
				allowEmptyForKey = true
			}
			if isTreeDocument {
				switch key {
				case "params":
					childObjectKind = shapeObjectParamsMap
				case "bind":
					childObjectKind = shapeObjectBindMap
				}
			}
		}
		if err := scanValue(decoder, childPath, source, allowEmptyForKey, childObjectKind, isTreeDocument); err != nil {
			return err
		}
	}
}

func scanArray(
	decoder *json.Decoder,
	valuePath string,
	source string,
	elementObjectKind shapeObjectKind,
	isTreeDocument bool,
) error {
	for index := 0; ; index++ {
		if !decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return &DocumentDecodeError{Source: source, Err: err}
			}
			if delim, isDelim := token.(json.Delim); !isDelim || delim != ']' {
				return &DocumentDecodeError{Source: source, Err: fmt.Errorf("unterminated array at %s", shapePath(valuePath))}
			}
			return nil
		}
		if err := scanValue(decoder, fmt.Sprintf("%s[%d]", valuePath, index), source, false, elementObjectKind, isTreeDocument); err != nil {
			return err
		}
	}
}

func shapePath(valuePath string) string {
	if valuePath == "" {
		return "document"
	}
	return valuePath
}

func (registry *Registry[B, E, P]) compileNode(
	spec *NodeSpec,
	source string,
	nodePath string,
	luaLeaves map[string]*compiledLuaLeaf[B, E],
	budget *compileBudget,
	depth int,
) (*compiledNode[B, E, P], error) {
	if err := budget.enterNode(source, nodePath, depth); err != nil {
		return nil, err
	}
	if spec.Type == "" {
		return nil, &MissingNodeTypeError{Source: source, Path: nodePath}
	}
	registration, knownNative := registry.nodes[spec.Type]
	var luaLeaf *compiledLuaLeaf[B, E]
	if !knownNative {
		luaLeaf = luaLeaves[spec.Type]
		if luaLeaf == nil {
			return nil, &UnknownNodeTypeError{
				Source: source,
				Path:   nodePath,
				Type:   spec.Type,
				Known:  registry.knownNodeTypes(luaLeaves),
			}
		}
	}
	compiled := &compiledNode[B, E, P]{
		registration: registration,
		luaLeaf:      luaLeaf,
		source:       source,
		nodePath:     nodePath,
		label:        spec.Label,
	}

	if spec.IncludeWhen != "" {
		if _, ok := registry.includePredicates[spec.IncludeWhen]; !ok {
			return nil, &UnknownIncludePredicateError{
				Source:    source,
				Path:      nodePath,
				Predicate: spec.IncludeWhen,
				Known:     registry.IncludePredicates(),
			}
		}
		compiled.include = spec.IncludeWhen
	}

	if luaLeaf != nil {
		if err := registry.compileParamMap(spec, luaLeaf.descriptor.Type, luaLeaf.params, luaLeaf.paramKeys, compiled, source, nodePath); err != nil {
			return nil, err
		}
		if spec.Children != nil {
			return nil, &ChildShapeError{Source: source, Path: nodePath, NodeType: luaLeaf.descriptor.Type, Problem: ChildrenNotAllowed}
		}
		if spec.Child != nil {
			return nil, &ChildShapeError{Source: source, Path: nodePath, NodeType: luaLeaf.descriptor.Type, Problem: ChildNotAllowed}
		}
		return compiled, nil
	}

	if err := registry.compileParamMap(spec, registration.name, registration.params, registration.paramKeys, compiled, source, nodePath); err != nil {
		return nil, err
	}
	if err := registry.compileChildren(spec, registration, compiled, source, nodePath, luaLeaves, budget, depth); err != nil {
		return nil, err
	}
	return compiled, nil
}

func (registry *Registry[B, E, P]) knownNodeTypes(luaLeaves map[string]*compiledLuaLeaf[B, E]) []string {
	nativeNames := registry.NodeTypeNames()
	if len(luaLeaves) == 0 {
		return nativeNames
	}
	names := make([]string, 0, len(nativeNames)+len(luaLeaves))
	names = append(names, nativeNames...)
	for leafType := range luaLeaves {
		names = append(names, leafType)
	}
	slices.Sort(names)
	return names
}

func (registry *Registry[B, E, P]) compileParamMap(
	spec *NodeSpec,
	nodeType string,
	params map[string]paramField,
	paramKeys []string,
	compiled *compiledNode[B, E, P],
	source string,
	nodePath string,
) error {
	bound := make(map[string]struct{}, len(spec.Bind))
	for _, key := range sortedKeys(spec.Bind) {
		field, ok := params[key]
		if !ok {
			return &UnknownParamError{
				Source:   source,
				Path:     nodePath,
				NodeType: nodeType,
				Section:  string(sectionBind),
				Key:      key,
				Known:    slices.Clone(paramKeys),
			}
		}
		bindingName := spec.Bind[key]
		resolver, known := registry.bindings[bindingName]
		if !known {
			return &UnknownBindingError{
				Source:   source,
				Path:     nodePath,
				NodeType: nodeType,
				Key:      key,
				Binding:  bindingName,
				Known:    registry.Bindings(),
			}
		}
		if field.enumRef != "" || resolver.kind != field.kind {
			return &BindingTypeError{
				Source:      source,
				Path:        nodePath,
				NodeType:    nodeType,
				Key:         key,
				Binding:     bindingName,
				FieldKind:   field.kindLabel(),
				BindingKind: string(resolver.kind),
			}
		}
		compiled.binds = append(compiled.binds, compiledBind[P]{index: field.index, resolver: resolver})
		bound[key] = struct{}{}
	}

	for _, key := range sortedKeys(spec.Params) {
		field, ok := params[key]
		if !ok {
			return &UnknownParamError{
				Source:   source,
				Path:     nodePath,
				NodeType: nodeType,
				Section:  string(sectionParams),
				Key:      key,
				Known:    slices.Clone(paramKeys),
			}
		}
		value, err := registry.literalValue(spec.Params[key], field, nodeType, source, nodePath)
		if err != nil {
			return err
		}
		if _, isBound := bound[key]; isBound {
			continue
		}
		compiled.literals = append(compiled.literals, compiledLiteral{index: field.index, value: value})
	}

	for _, key := range paramKeys {
		if _, isBound := bound[key]; isBound {
			continue
		}
		if _, hasLiteral := spec.Params[key]; hasLiteral {
			continue
		}
		field := params[key]
		return &MissingParamError{
			Source:   source,
			Path:     nodePath,
			NodeType: nodeType,
			Key:      key,
			EnumRef:  field.enumRef,
		}
	}
	return nil
}

func (registry *Registry[B, E, P]) compileChildren(
	spec *NodeSpec,
	registration *nodeRegistration,
	compiled *compiledNode[B, E, P],
	source string,
	nodePath string,
	luaLeaves map[string]*compiledLuaLeaf[B, E],
	budget *compileBudget,
	depth int,
) error {
	switch registration.shape {
	case ShapeComposite:
		if spec.Child != nil {
			return &ChildShapeError{Source: source, Path: nodePath, NodeType: registration.name, Problem: ChildNotAllowed}
		}
		if len(spec.Children) == 0 {
			return &ChildShapeError{Source: source, Path: nodePath, NodeType: registration.name, Problem: ChildrenRequired}
		}
		compiled.children = make([]*compiledNode[B, E, P], len(spec.Children))
		for index := range spec.Children {
			child, err := registry.compileNode(&spec.Children[index], source, fmt.Sprintf("%s.children[%d]", nodePath, index), luaLeaves, budget, depth+1)
			if err != nil {
				return err
			}
			compiled.children[index] = child
		}
	case ShapeDecorator:
		if spec.Children != nil {
			return &ChildShapeError{Source: source, Path: nodePath, NodeType: registration.name, Problem: ChildrenNotAllowed}
		}
		if spec.Child == nil {
			return &ChildShapeError{Source: source, Path: nodePath, NodeType: registration.name, Problem: ChildRequired}
		}
		child, err := registry.compileNode(spec.Child, source, nodePath+".child", luaLeaves, budget, depth+1)
		if err != nil {
			return err
		}
		compiled.child = child
	case ShapeLeaf:
		if spec.Children != nil {
			return &ChildShapeError{Source: source, Path: nodePath, NodeType: registration.name, Problem: ChildrenNotAllowed}
		}
		if spec.Child != nil {
			return &ChildShapeError{Source: source, Path: nodePath, NodeType: registration.name, Problem: ChildNotAllowed}
		}
	}
	return nil
}

func (registry *Registry[B, E, P]) literalValue(
	raw any,
	field paramField,
	nodeType string,
	source string,
	nodePath string,
) (reflect.Value, error) {
	fail := func(reason string) (reflect.Value, error) {
		return reflect.Value{}, &ParamValueError{
			Source:   source,
			Path:     nodePath,
			NodeType: nodeType,
			Key:      field.key,
			Kind:     field.kindLabel(),
			Reason:   reason,
		}
	}
	switch field.kind {
	case ParamKindBool:
		flag, ok := raw.(bool)
		if !ok {
			return fail(fmt.Sprintf("expected a JSON boolean, got %s", jsonKindOf(raw)))
		}
		return reflect.ValueOf(flag), nil
	case ParamKindString:
		text, ok := raw.(string)
		if !ok {
			if field.enumRef != "" {
				return fail(fmt.Sprintf("expected a JSON string for enum %q, got %s", field.enumRef, jsonKindOf(raw)))
			}
			return fail(fmt.Sprintf("expected a JSON string, got %s", jsonKindOf(raw)))
		}
		if err := validateLuaParamString(text); err != nil {
			return fail(err.Error())
		}
		if field.enumRef != "" {
			enumEntry, known := registry.lookupEnum(field.enumRef)
			if !known {
				return fail(fmt.Sprintf("unknown enum %q", field.enumRef))
			}
			if _, valid := enumEntry.allowed[text]; !valid {
				return fail(fmt.Sprintf("value %q is not a valid member of enum %q", text, field.enumRef))
			}
		}
		return reflect.ValueOf(text), nil
	case ParamKindInt32:
		number, ok := raw.(json.Number)
		if !ok {
			return fail(fmt.Sprintf("expected a JSON number, got %s", jsonKindOf(raw)))
		}
		parsed, err := strconv.ParseInt(number.String(), 10, 64)
		if err != nil {
			return fail(fmt.Sprintf("%s is not an integer", number.String()))
		}
		if parsed < math.MinInt32 || parsed > math.MaxInt32 {
			return fail(fmt.Sprintf("%s is outside the int32 range", number.String()))
		}
		return reflect.ValueOf(int32(parsed)), nil
	case ParamKindInt64:
		number, ok := raw.(json.Number)
		if !ok {
			return fail(fmt.Sprintf("expected a JSON number, got %s", jsonKindOf(raw)))
		}
		parsed, err := strconv.ParseInt(number.String(), 10, 64)
		if err != nil {
			return fail(fmt.Sprintf("%s is not an integer", number.String()))
		}
		return reflect.ValueOf(parsed), nil
	case ParamKindFloat32:
		number, ok := raw.(json.Number)
		if !ok {
			return fail(fmt.Sprintf("expected a JSON number, got %s", jsonKindOf(raw)))
		}
		parsed, err := number.Float64()
		if err != nil {
			return fail(fmt.Sprintf("%s is not a number", number.String()))
		}
		if math.IsInf(parsed, 0) || math.IsNaN(parsed) || math.Abs(parsed) > math.MaxFloat32 {
			return fail(fmt.Sprintf("%s is outside the float32 range", number.String()))
		}
		narrowed := float32(parsed)
		if narrowed == 0 && parsed != 0 {
			return fail(fmt.Sprintf("%s underflows to zero as a float32", number.String()))
		}
		return reflect.ValueOf(narrowed), nil
	case ParamKindFloat64:
		number, ok := raw.(json.Number)
		if !ok {
			return fail(fmt.Sprintf("expected a JSON number, got %s", jsonKindOf(raw)))
		}
		parsed, err := number.Float64()
		if err != nil {
			return fail(fmt.Sprintf("%s is not a number", number.String()))
		}
		if math.IsInf(parsed, 0) || math.IsNaN(parsed) {
			return fail(fmt.Sprintf("%s is not a finite float64", number.String()))
		}
		return reflect.ValueOf(parsed), nil
	default:
		return fail("unsupported parameter kind")
	}
}

func validateLuaParamString(value string) error {
	if len(value) > DefaultLuaMaxParamStringBytes {
		return fmt.Errorf("string length %d bytes exceeds maximum %d bytes", len(value), DefaultLuaMaxParamStringBytes)
	}
	if !utf8.ValidString(value) {
		return errors.New("string must be valid UTF-8")
	}
	if strings.ContainsRune(value, 0) {
		return errors.New("string must not contain NUL bytes")
	}
	return nil
}

func jsonKindOf(raw any) string {
	switch raw.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case json.Number:
		return "a number"
	case string:
		return "a string"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	default:
		return "an unexpected value"
	}
}

func sortedKeys[V any](entries map[string]V) []string {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func (compiled *compiledNode[B, E, P]) buildNode(
	registry *Registry[B, E, P],
	params P,
	hook TraceHook[B, E],
	treeSharedSchema *compiledMemorySchema,
) (Node[B, E], bool, error) {
	if compiled.include != "" && !registry.includePredicates[compiled.include](params) {
		return nil, false, nil
	}
	if compiled.luaLeaf != nil {
		node := compiled.buildLuaLeafNode(params, treeSharedSchema)
		if hook != nil {
			return &tracedNode[B, E]{path: compiled.nodePath, hook: hook, child: node}, true, nil
		}
		return node, true, nil
	}
	instance := reflect.New(compiled.registration.goType)
	fields := instance.Elem()
	for _, literal := range compiled.literals {
		setParamField(fields.Field(literal.index), literal.value)
	}
	for _, bind := range compiled.binds {
		setParamField(fields.Field(bind.index), bind.resolver.resolve(params))
	}

	switch compiled.registration.shape {
	case ShapeComposite:
		children := make([]Node[B, E], 0, len(compiled.children))
		for _, compiledChild := range compiled.children {
			child, included, err := compiledChild.buildNode(registry, params, hook, treeSharedSchema)
			if err != nil {
				return nil, false, err
			}
			if !included {
				continue
			}
			children = append(children, child)
		}
		if len(children) == 0 {
			return nil, false, &EmptyChildListError{
				Source:   compiled.source,
				Path:     compiled.nodePath,
				NodeType: compiled.registration.name,
			}
		}
		fields.Field(compiled.registration.childrenIndex).Set(reflect.ValueOf(children))
	case ShapeDecorator:
		child, included, err := compiled.child.buildNode(registry, params, hook, treeSharedSchema)
		if err != nil {
			return nil, false, err
		}
		if !included {
			return nil, false, &EmptyChildListError{
				Source:   compiled.source,
				Path:     compiled.nodePath,
				NodeType: compiled.registration.name,
			}
		}
		fields.Field(compiled.registration.childIndex).Set(reflect.ValueOf(child))
	case ShapeLeaf:
	}

	node, ok := reflect.TypeAssert[Node[B, E]](instance)
	if !ok {
		return nil, false, fmt.Errorf("bt: registered type %s does not implement Node", compiled.registration.name)
	}
	if hook != nil {
		return &tracedNode[B, E]{path: compiled.nodePath, hook: hook, child: node}, true, nil
	}
	return node, true, nil
}

// setParamField assigns a value whose kind the compiler already matched to the
// field. A named type on either side still needs an explicit conversion.
func setParamField(field reflect.Value, value reflect.Value) {
	if value.Type() != field.Type() {
		value = value.Convert(field.Type())
	}
	field.Set(value)
}

func (compiled *compiledNode[B, E, P]) buildLuaLeafNode(
	params P,
	treeSharedSchema *compiledMemorySchema,
) *luaLeafNode[B, E] {
	paramCount := len(compiled.luaLeaf.paramKeys)
	values := make([]luaParamValue, paramCount)
	for _, literal := range compiled.literals {
		values[literal.index] = reflectToLuaParamValue(literal.value)
	}
	for _, bind := range compiled.binds {
		values[bind.index] = reflectToLuaParamValue(bind.resolver.resolve(params))
	}
	var argsValue luascript.Value
	if paramCount == 0 {
		argsValue = emptyLuaArgsValue
	} else {
		argsMap := make(map[string]luascript.Value, paramCount)
		for index, key := range compiled.luaLeaf.paramKeys {
			argsMap[key] = values[index].toLuaValue()
		}
		argsValue = luascript.FrozenTable(argsMap)
	}
	return &luaLeafNode[B, E]{
		leaf:             compiled.luaLeaf,
		treeSharedSchema: treeSharedSchema,
		hasSharedSchema:  treeSharedSchema != nil && len(treeSharedSchema.orderedKeys) > 0,
		hasStateSchema:   compiled.luaLeaf.stateSchema != nil && len(compiled.luaLeaf.stateSchema.orderedKeys) > 0,
		source:           compiled.source,
		nodePath:         compiled.nodePath,
		label:            compiled.label,
		paramKeys:        compiled.luaLeaf.paramKeys,
		paramValues:      values,
		argsValue:        argsValue,
	}
}

func reflectToLuaParamValue(value reflect.Value) luaParamValue {
	switch value.Kind() {
	case reflect.Int32:
		return luaParamValue{kind: ParamKindInt32, int64Value: value.Int()}
	case reflect.Int64:
		return luaParamValue{kind: ParamKindInt64, int64Value: value.Int()}
	case reflect.Float32:
		return luaParamValue{kind: ParamKindFloat32, float64Value: value.Float()}
	case reflect.Float64:
		return luaParamValue{kind: ParamKindFloat64, float64Value: value.Float()}
	case reflect.Bool:
		return luaParamValue{kind: ParamKindBool, boolValue: value.Bool()}
	case reflect.String:
		return luaParamValue{kind: ParamKindString, stringValue: value.String()}
	default:
		return luaParamValue{}
	}
}
