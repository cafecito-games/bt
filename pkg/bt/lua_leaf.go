// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

const (
	// LuaLeafAPIVersion is the Lua leaf contract version accepted by this runtime.
	LuaLeafAPIVersion = 1

	// LuaLeafTypePrefix prefixes every custom Lua behavior tree leaf node type.
	LuaLeafTypePrefix = "lua:"

	// LuaLeafTypePattern is the canonical grammar for custom Lua leaf type names.
	LuaLeafTypePattern = `^lua:[a-z0-9]+(?:-[a-z0-9]+)*$`
)

var (
	luaLeafTypeRegex = regexp.MustCompile(LuaLeafTypePattern)
	luaParamNameRe   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// LuaLeafParamKind identifies the declared value kind of a Lua leaf parameter.
type LuaLeafParamKind string

const (
	// LuaLeafParamKindInt32 identifies a signed 32-bit integer parameter.
	LuaLeafParamKindInt32 LuaLeafParamKind = "int32"
	// LuaLeafParamKindInt64 identifies a signed 64-bit integer parameter.
	LuaLeafParamKindInt64 LuaLeafParamKind = "int64"
	// LuaLeafParamKindFloat32 identifies a 32-bit floating-point parameter.
	LuaLeafParamKindFloat32 LuaLeafParamKind = "float32"
	// LuaLeafParamKindFloat64 identifies a 64-bit floating-point parameter.
	LuaLeafParamKindFloat64 LuaLeafParamKind = "float64"
	// LuaLeafParamKindBool identifies a boolean parameter.
	LuaLeafParamKindBool LuaLeafParamKind = "bool"
	// LuaLeafParamKindString identifies a bounded UTF-8 string parameter.
	LuaLeafParamKindString LuaLeafParamKind = "string"
	// LuaLeafParamKindEnum identifies a catalog-backed enum string parameter.
	LuaLeafParamKindEnum LuaLeafParamKind = "enum"
)

// LuaLeafParamKinds returns every supported Lua leaf parameter kind in
// canonical order.
func LuaLeafParamKinds() []LuaLeafParamKind {
	return []LuaLeafParamKind{
		LuaLeafParamKindInt32,
		LuaLeafParamKindInt64,
		LuaLeafParamKindFloat32,
		LuaLeafParamKindFloat64,
		LuaLeafParamKindBool,
		LuaLeafParamKindString,
		LuaLeafParamKindEnum,
	}
}

// IsValid reports whether kind is a supported Lua leaf parameter kind.
func (kind LuaLeafParamKind) IsValid() bool {
	switch kind {
	case LuaLeafParamKindInt32,
		LuaLeafParamKindInt64,
		LuaLeafParamKindFloat32,
		LuaLeafParamKindFloat64,
		LuaLeafParamKindBool,
		LuaLeafParamKindString,
		LuaLeafParamKindEnum:
		return true
	default:
		return false
	}
}

// LuaLeafParamDescriptor declares one named parameter on a Lua leaf.
type LuaLeafParamDescriptor struct {
	Name    string           `json:"name"`
	Kind    LuaLeafParamKind `json:"kind"`
	EnumRef string           `json:"enum_ref,omitempty"`
}

// LuaLeafDescriptor declares one bounded custom Lua behavior tree leaf.
type LuaLeafDescriptor struct {
	Type       string
	APIVersion int
	Params     []LuaLeafParamDescriptor
	StateKeys  []MemoryKeyDeclaration
	Source     []byte
	SourceName string
}

// LuaLeafFileSpec is the JSON descriptor format for a Lua leaf stored beside
// its source file on disk or in an fs.FS.
type LuaLeafFileSpec struct {
	Type       string                   `json:"type"`
	APIVersion int                      `json:"api_version"`
	Params     []LuaLeafParamDescriptor `json:"params,omitempty"`
	StateKeys  []MemoryKeyDeclaration   `json:"state_keys,omitempty"`
	SourceFile string                   `json:"source_file"`
}

// IsValidLuaLeafType reports whether nodeType matches the lua:<kebab-id> grammar.
func IsValidLuaLeafType(nodeType string) bool {
	return luaLeafTypeRegex.MatchString(nodeType)
}

type compiledLuaLeaf[B, E any] struct {
	descriptor     LuaLeafDescriptor
	sourceName     string
	chunk          *luascript.Chunk
	bridge         *LuaBridge[B, E]
	compiledBridge *compiledLuaBridge[B, E]
	params         map[string]paramField
	paramKeys      []string
	stateSchema    *compiledMemorySchema
}

// ValidateLuaLeaf validates and compiles a single Lua leaf descriptor against
// registry without installing it into a TreeSet.
func (registry *Registry[B, E, P]) ValidateLuaLeaf(descriptor LuaLeafDescriptor) error {
	_, _, err := registry.compileLuaLeaves([]LuaLeafDescriptor{descriptor})
	return err
}

func (registry *Registry[B, E, P]) compileLuaLeaves(
	descriptors []LuaLeafDescriptor,
) (map[string]*compiledLuaLeaf[B, E], []string, error) {
	if len(descriptors) == 0 {
		return nil, nil, nil
	}
	bridge, err := registry.LuaBridge()
	if err != nil {
		return nil, nil, err
	}
	probeVM, err := luascript.NewVM(luascript.VMOptions{
		Limits: luascript.Limits{
			MaxSourceBytes:    DefaultLuaMaxSourceBytes,
			MaxExecutionUnits: DefaultLuaMaxExecutionUnits,
			MaxMemoryBytes:    DefaultLuaMaxMemoryBytes,
		},
		UncheckedBytecode: true,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("bt: initializing lua validation VM: %w", err)
	}

	compiled := make(map[string]*compiledLuaLeaf[B, E], len(descriptors))
	types := make([]string, 0, len(descriptors))
	compiledBridge, err := bridge.compile()
	if err != nil {
		return nil, nil, err
	}
	for index := range descriptors {
		leaf, compileErr := registry.compileLuaLeaf(
			descriptors[index],
			bridge,
			compiledBridge,
			probeVM,
		)
		if compileErr != nil {
			return nil, nil, compileErr
		}
		if existing, duplicate := compiled[leaf.descriptor.Type]; duplicate {
			return nil, nil, &DuplicateLuaLeafError{
				Type:   leaf.descriptor.Type,
				First:  existing.sourceName,
				Second: leaf.sourceName,
			}
		}
		compiled[leaf.descriptor.Type] = leaf
		types = append(types, leaf.descriptor.Type)
	}
	slices.Sort(types)
	return compiled, types, nil
}

func (registry *Registry[B, E, P]) compileLuaLeaf(
	descriptor LuaLeafDescriptor,
	bridge *LuaBridge[B, E],
	compiledBridge *compiledLuaBridge[B, E],
	probeVM *luascript.VM,
) (*compiledLuaLeaf[B, E], error) {
	declaration, err := resolveLuaLeafDeclaration(
		descriptor, registry.isNativeNodeType(descriptor.Type), registry.enums, DefaultLuaMaxParams,
	)
	if err != nil {
		return nil, err
	}
	sourceName, params, paramKeys := declaration.sourceName, declaration.params, declaration.paramKeys
	stateSchema, err := compileMemorySchema(
		"lua leaf state_keys",
		sourceName,
		descriptor.StateKeys,
		bridge.maxStateKeys,
		bridge.memoryTypeSpecs(),
	)
	if err != nil {
		return nil, err
	}

	if len(bytes.TrimSpace(descriptor.Source)) == 0 {
		return nil, &LuaLeafDescriptorError{
			Type:   descriptor.Type,
			Source: sourceName,
			Field:  "source",
			Reason: "source must not be empty",
		}
	}
	if !utf8.Valid(descriptor.Source) {
		return nil, &LuaLeafDescriptorError{
			Type:   descriptor.Type,
			Source: sourceName,
			Field:  "source",
			Reason: "source must be valid UTF-8",
		}
	}
	if len(descriptor.Source) > DefaultLuaMaxSourceBytes {
		return nil, &LuaLeafDescriptorError{
			Type:   descriptor.Type,
			Source: sourceName,
			Field:  "source",
			Reason: fmt.Sprintf("source size %d bytes exceeds maximum %d bytes", len(descriptor.Source), DefaultLuaMaxSourceBytes),
		}
	}

	sourceCopy := bytes.Clone(descriptor.Source)
	chunk, err := luascript.Compile(sourceName, sourceCopy, luascript.CompileOptions{
		MaxSourceBytes: DefaultLuaMaxSourceBytes,
	})
	if err != nil {
		return nil, &LuaLeafCompileError{Type: descriptor.Type, Source: sourceName, Err: err}
	}

	if err := registry.verifyLuaChunkCallable(probeVM, compiledBridge, chunk, params, paramKeys, stateSchema); err != nil {
		return nil, &LuaLeafCompileError{Type: descriptor.Type, Source: sourceName, Err: err}
	}

	clonedDescriptor := LuaLeafDescriptor{
		Type:       descriptor.Type,
		APIVersion: descriptor.APIVersion,
		Params:     slices.Clone(descriptor.Params),
		StateKeys:  cloneMemoryKeyDeclarations(descriptor.StateKeys),
		Source:     sourceCopy,
		SourceName: sourceName,
	}
	return &compiledLuaLeaf[B, E]{
		descriptor:     clonedDescriptor,
		sourceName:     sourceName,
		chunk:          chunk,
		bridge:         bridge,
		compiledBridge: compiledBridge,
		params:         params,
		paramKeys:      paramKeys,
		stateSchema:    stateSchema,
	}, nil
}

// luaLeafDeclaration is the validated identity and parameter layout shared
// by compilation and editor tooling. Resolving it never touches Lua source.
type luaLeafDeclaration struct {
	sourceName string
	params     map[string]paramField
	paramKeys  []string
}

func resolveLuaLeafDeclaration[T any](
	descriptor LuaLeafDescriptor,
	nativeType bool,
	enums map[string]T,
	maxParams int,
) (*luaLeafDeclaration, error) {
	sourceName := descriptor.SourceName
	if sourceName == "" {
		sourceName = descriptor.Type
	}
	if sourceName == "" {
		sourceName = "<unnamed-lua-leaf>"
	}

	if descriptor.Type == "" {
		return nil, &InvalidLuaLeafTypeError{
			Type:   descriptor.Type,
			Source: sourceName,
			Reason: "type must not be empty",
		}
	}
	if nativeType {
		return nil, &InvalidLuaLeafTypeError{
			Type:   descriptor.Type,
			Source: sourceName,
			Reason: "collides with reserved native node type",
		}
	}
	if !luaLeafTypeRegex.MatchString(descriptor.Type) {
		return nil, &InvalidLuaLeafTypeError{
			Type:   descriptor.Type,
			Source: sourceName,
			Reason: fmt.Sprintf("must match %s", LuaLeafTypePattern),
		}
	}
	if descriptor.APIVersion != LuaLeafAPIVersion {
		return nil, &LuaLeafAPIVersionError{
			Type:   descriptor.Type,
			Source: sourceName,
			Got:    descriptor.APIVersion,
			Want:   LuaLeafAPIVersion,
		}
	}
	if len(descriptor.Params) > maxParams {
		return nil, &LuaLeafDescriptorError{
			Type:   descriptor.Type,
			Source: sourceName,
			Field:  "params",
			Reason: fmt.Sprintf("declares %d parameters, maximum allowed is %d", len(descriptor.Params), maxParams),
		}
	}

	params := make(map[string]paramField, len(descriptor.Params))
	paramKeys := make([]string, 0, len(descriptor.Params))
	for _, parameter := range descriptor.Params {
		if parameter.Name == "" || len(parameter.Name) > luaMaxParamNameLength || !luaParamNameRe.MatchString(parameter.Name) {
			return nil, &LuaLeafDescriptorError{
				Type:   descriptor.Type,
				Source: sourceName,
				Field:  "params",
				Reason: fmt.Sprintf("invalid parameter name %q", parameter.Name),
			}
		}
		if _, duplicate := params[parameter.Name]; duplicate {
			return nil, &LuaLeafDescriptorError{
				Type:   descriptor.Type,
				Source: sourceName,
				Field:  "params",
				Reason: fmt.Sprintf("duplicate parameter %q", parameter.Name),
			}
		}
		resolvedKind, resolvedEnumRef, resolveErr := resolveLuaParamDescriptor(descriptor.Type, sourceName, parameter, enums)
		if resolveErr != nil {
			return nil, resolveErr
		}
		paramKeys = append(paramKeys, parameter.Name)
		params[parameter.Name] = paramField{
			key:       parameter.Name,
			fieldName: parameter.Name,
			kind:      resolvedKind,
			enumRef:   resolvedEnumRef,
		}
	}
	slices.Sort(paramKeys)
	for index, key := range paramKeys {
		field := params[key]
		field.index = index
		params[key] = field
	}

	return &luaLeafDeclaration{sourceName: sourceName, params: params, paramKeys: paramKeys}, nil
}

func resolveLuaParamDescriptor[T any](
	leafType string,
	sourceName string,
	parameter LuaLeafParamDescriptor,
	enums map[string]T,
) (ParamKind, string, error) {
	rejectEnumRef := func() error {
		if parameter.EnumRef == "" {
			return nil
		}
		return &LuaLeafDescriptorError{
			Type:   leafType,
			Source: sourceName,
			Field:  "params." + parameter.Name,
			Reason: fmt.Sprintf("enum_ref %q is forbidden for parameter kind %q", parameter.EnumRef, parameter.Kind),
		}
	}
	switch parameter.Kind {
	case LuaLeafParamKindInt32:
		return ParamKindInt32, "", rejectEnumRef()
	case LuaLeafParamKindInt64:
		return ParamKindInt64, "", rejectEnumRef()
	case LuaLeafParamKindFloat32:
		return ParamKindFloat32, "", rejectEnumRef()
	case LuaLeafParamKindFloat64:
		return ParamKindFloat64, "", rejectEnumRef()
	case LuaLeafParamKindBool:
		return ParamKindBool, "", rejectEnumRef()
	case LuaLeafParamKindString, LuaLeafParamKindEnum:
		if parameter.Kind == LuaLeafParamKindEnum && parameter.EnumRef == "" {
			return "", "", &LuaLeafDescriptorError{
				Type:   leafType,
				Source: sourceName,
				Field:  "params." + parameter.Name,
				Reason: fmt.Sprintf("parameter kind %q requires non-empty enum_ref", LuaLeafParamKindEnum),
			}
		}
		if _, known := enums[parameter.EnumRef]; parameter.EnumRef != "" && !known {
			return "", "", &LuaLeafDescriptorError{
				Type:   leafType,
				Source: sourceName,
				Field:  "params." + parameter.Name,
				Reason: fmt.Sprintf("unknown enum_ref %q (supported enums: %s)", parameter.EnumRef, strings.Join(sortedKeys(enums), ", ")),
			}
		}
		return ParamKindString, parameter.EnumRef, nil
	default:
		return "", "", &LuaLeafDescriptorError{
			Type:   leafType,
			Source: sourceName,
			Field:  "params." + parameter.Name,
			Reason: fmt.Sprintf("unsupported parameter kind %q", parameter.Kind),
		}
	}
}

func (registry *Registry[B, E, P]) verifyLuaChunkCallable(
	probeVM *luascript.VM,
	compiledBridge *compiledLuaBridge[B, E],
	chunk *luascript.Chunk,
	params map[string]paramField,
	paramKeys []string,
	stateSchema *compiledMemorySchema,
) error {
	baseLimits := luascript.Limits{
		MaxSourceBytes:    DefaultLuaMaxSourceBytes,
		MaxExecutionUnits: DefaultLuaMaxExecutionUnits,
		MaxMemoryBytes:    DefaultLuaMaxMemoryBytes,
	}
	if err := probeVM.Reset(baseLimits); err != nil {
		return err
	}
	evalResult, evalErr := probeVM.Eval(chunk, luascript.CallOptions{})
	if evalErr != nil {
		return evalErr
	}
	returned := evalResult.First()
	unsupportedType, isUnsupported := returned.UnsupportedType()
	isFunction := returned.Kind() == luascript.KindFunc ||
		(isUnsupported && unsupportedType == "function")
	if !isFunction {
		gotKind := returned.Kind().String()
		if isUnsupported && unsupportedType != "" {
			gotKind = unsupportedType
		}
		return fmt.Errorf("%w (got %s)", luascript.ErrNotCallable, gotKind)
	}

	probeExecLimit := min(evalResult.Usage.ExecutionUnits+luaProbeHeadroomUnits, DefaultLuaMaxExecutionUnits)
	if err := probeVM.Reset(luascript.Limits{
		MaxSourceBytes:    DefaultLuaMaxSourceBytes,
		MaxExecutionUnits: probeExecLimit,
		MaxMemoryBytes:    DefaultLuaMaxMemoryBytes,
	}); err != nil {
		return err
	}

	probeContext := compiledBridge.buildProbeContext(stateSchema)
	probeArgsMap, argsErr := registry.buildProbeLuaArgs(params, paramKeys)
	if argsErr != nil {
		return argsErr
	}
	_, callErr := probeVM.Call1(
		chunk,
		luascript.CallOptions{},
		probeContext,
		luascript.FrozenTable(probeArgsMap),
	)
	if errors.Is(callErr, luascript.ErrNotCallable) {
		return luascript.ErrNotCallable
	}
	return nil
}

func (registry *Registry[B, E, P]) buildProbeLuaArgs(
	params map[string]paramField,
	paramKeys []string,
) (map[string]luascript.Value, error) {
	probeArgsMap := make(map[string]luascript.Value, len(paramKeys))
	for _, key := range paramKeys {
		field := params[key]
		switch field.kind {
		case ParamKindInt32, ParamKindInt64:
			probeArgsMap[key] = luascript.Int(1)
		case ParamKindFloat32, ParamKindFloat64:
			probeArgsMap[key] = luascript.Float(1.0)
		case ParamKindBool:
			probeArgsMap[key] = luascript.Bool(false)
		case ParamKindString:
			if field.enumRef != "" {
				enumEntry, known := registry.lookupEnum(field.enumRef)
				if !known || len(enumEntry.spec.Values) == 0 {
					return nil, fmt.Errorf("bt: parameter %q references unknown or empty enum %q", key, field.enumRef)
				}
				probeArgsMap[key] = luascript.String(enumEntry.spec.Values[0].Value)
			} else {
				probeArgsMap[key] = luascript.String("sample")
			}
		}
	}
	return probeArgsMap, nil
}

// LoadLuaLeafDescriptors reads every *.json Lua leaf descriptor in dir of fsys
// alongside its referenced *.lua source file and returns descriptors sorted by Type.
func LoadLuaLeafDescriptors(fsys fs.FS, dir string) ([]LuaLeafDescriptor, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("bt: reading lua leaf directory %s: %w", dir, err)
	}
	descriptors := make([]LuaLeafDescriptor, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".json" {
			continue
		}
		manifestName := entry.Name()
		manifestData, readErr := fs.ReadFile(fsys, joinFSPath(dir, manifestName))
		if readErr != nil {
			return nil, fmt.Errorf("bt: reading lua leaf descriptor %s: %w", manifestName, readErr)
		}
		descriptor, decodeErr := decodeLuaLeafFileSpec(fsys, dir, manifestName, manifestData)
		if decodeErr != nil {
			return nil, decodeErr
		}
		descriptors = append(descriptors, descriptor)
	}
	slices.SortFunc(descriptors, func(left, right LuaLeafDescriptor) int {
		if left.Type < right.Type {
			return -1
		}
		if left.Type > right.Type {
			return 1
		}
		return strings.Compare(left.SourceName, right.SourceName)
	})
	return descriptors, nil
}

// DecodeLuaLeafDescriptorFile decodes a single Lua leaf JSON manifest from fsys
// and reads its sibling source_file from dir.
func DecodeLuaLeafDescriptorFile(fsys fs.FS, dir string, manifestName string) (LuaLeafDescriptor, error) {
	manifestData, err := fs.ReadFile(fsys, joinFSPath(dir, manifestName))
	if err != nil {
		return LuaLeafDescriptor{}, fmt.Errorf("bt: reading lua leaf descriptor %s: %w", manifestName, err)
	}
	return decodeLuaLeafFileSpec(fsys, dir, manifestName, manifestData)
}

// DecodeLuaLeafManifest strictly decodes one JSON manifest without opening
// the source file. The descriptor's SourceName is the declared sibling
// filename. BuildLuaDocumentContext validates its declarations against the API.
func DecodeLuaLeafManifest(data []byte, manifestName string) (LuaLeafDescriptor, error) {
	if err := validateDocumentShape(data, manifestName, false); err != nil {
		return LuaLeafDescriptor{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var spec LuaLeafFileSpec
	if err := decoder.Decode(&spec); err != nil {
		return LuaLeafDescriptor{}, &LuaLeafDescriptorError{
			Type:   spec.Type,
			Source: manifestName,
			Field:  "descriptor",
			Reason: err.Error(),
		}
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return LuaLeafDescriptor{}, &LuaLeafDescriptorError{
			Type:   spec.Type,
			Source: manifestName,
			Field:  "descriptor",
			Reason: "trailing data after JSON document",
		}
	}
	if spec.SourceFile == "" || strings.ContainsAny(spec.SourceFile, `/\`) || spec.SourceFile == "." || spec.SourceFile == ".." || path.Base(spec.SourceFile) != spec.SourceFile {
		return LuaLeafDescriptor{}, &LuaLeafDescriptorError{
			Type:   spec.Type,
			Source: manifestName,
			Field:  "source_file",
			Reason: fmt.Sprintf("invalid source_file %q; must be a plain filename in the lua directory", spec.SourceFile),
		}
	}
	return LuaLeafDescriptor{
		Type:       spec.Type,
		APIVersion: spec.APIVersion,
		Params:     spec.Params,
		StateKeys:  spec.StateKeys,
		SourceName: spec.SourceFile,
	}, nil
}

func decodeLuaLeafFileSpec(fsys fs.FS, dir, manifestName string, data []byte) (LuaLeafDescriptor, error) {
	descriptor, err := DecodeLuaLeafManifest(data, manifestName)
	if err != nil {
		return LuaLeafDescriptor{}, err
	}
	sourceBytes, err := fs.ReadFile(fsys, joinFSPath(dir, descriptor.SourceName))
	if err != nil {
		return LuaLeafDescriptor{}, &LuaLeafDescriptorError{
			Type:   descriptor.Type,
			Source: manifestName,
			Field:  "source_file",
			Reason: fmt.Sprintf("reading %s: %v", descriptor.SourceName, err),
		}
	}
	descriptor.Source = sourceBytes
	return descriptor, nil
}

func joinFSPath(dir, name string) string {
	if dir == "" || dir == "." {
		return name
	}
	return path.Join(dir, name)
}

// ContainsLuaLeaf reports whether the built behavior tree graph contains at
// least one Lua leaf node.
func ContainsLuaLeaf[B, E any](node Node[B, E]) bool {
	for node != nil {
		if unwrapped, ok := node.(NodeUnwrapper[B, E]); ok {
			node = unwrapped.UnwrapNode()
			continue
		}
		if traced, ok := node.(*tracedNode[B, E]); ok {
			node = traced.child
			continue
		}
		break
	}
	if node == nil {
		return false
	}
	switch typed := node.(type) {
	case *luaLeafNode[B, E]:
		return true
	case *Selector[B, E]:
		return slices.ContainsFunc(typed.Children, ContainsLuaLeaf[B, E])
	case *Sequence[B, E]:
		return slices.ContainsFunc(typed.Children, ContainsLuaLeaf[B, E])
	case *Succeeder[B, E]:
		return ContainsLuaLeaf(typed.Child)
	case *Not[B, E]:
		return ContainsLuaLeaf(typed.Child)
	}
	return false
}
