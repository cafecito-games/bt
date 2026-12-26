// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/cafecito-games/luascript/pkg/luascript"

	"github.com/cafecito-games/bt/pkg/bt"
)

type diagnostic struct {
	Code    string `json:"code"`
	Source  string `json:"source,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`

	// Range locates the problem in Source when a single place is at fault. It
	// is zero-based and counts UTF-16 code units.
	Range *analysis.Range `json:"range,omitempty"`

	// Only the opt-in Lua analysis pass fills these fields. Source continues
	// to name the input file, and Analyzer names the upstream provider.
	Analyzer string                      `json:"analyzer,omitempty"`
	LeafType string                      `json:"leaf_type,omitempty"`
	Tree     string                      `json:"tree,omitempty"`
	Severity analysis.DiagnosticSeverity `json:"severity,omitempty"`
	Data     any                         `json:"data,omitempty"`
}

type cliEnv struct {
	input  luascript.Value
	events []bt.Event
}

func newCLIRegistry(allowDynamicMemory bool) (*bt.Registry[bt.Empty, *cliEnv, bt.Empty], error) {
	bridge, err := bt.NewLuaBridge[bt.Empty, *cliEnv]()
	if err != nil {
		return nil, err
	}
	if allowDynamicMemory {
		bridge.WithMemoryPolicy(bt.MemoryPolicyBoundedDynamic)
	}
	bridge.Field(
		"env",
		bt.LuaFieldDoc{
			Name:        "env",
			Type:        "table",
			Description: "Read-only frozen table decoded from the tick's JSON --env input (empty table when omitted).",
		},
		luascript.FrozenTable(nil),
		func(session *bt.LuaSession[bt.Empty, *cliEnv]) luascript.Value {
			if session.Env() == nil || session.Env().input.IsNil() {
				return luascript.FrozenTable(nil)
			}
			return session.Env().input
		},
	)
	bridge.WithEventSink(func(env *cliEnv, event bt.Event) {
		if env == nil {
			return
		}
		env.events = append(env.events, event)
	})
	registry := bt.NewRegistry[bt.Empty, *cliEnv, bt.Empty]()
	registry.SetLuaBridge(bridge)
	return registry, nil
}

func (app *cliApp) readInputBytes(filePath string) ([]byte, string, error) {
	if filePath == "-" {
		data, err := io.ReadAll(app.stdin)
		if err != nil {
			return nil, "<stdin>", fmt.Errorf("reading stdin: %w", err)
		}
		return data, "<stdin>", nil
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, filePath, err
	}
	return data, filepath.Base(filePath), nil
}

func loadLuaLeavesFromFlags(luaDir string, luaLeafFiles []string) ([]bt.LuaLeafDescriptor, error) {
	var leaves []bt.LuaLeafDescriptor
	if luaDir != "" {
		dirFS := os.DirFS(luaDir)
		loaded, err := bt.LoadLuaLeafDescriptors(dirFS, ".")
		if err != nil {
			return nil, err
		}
		leaves = append(leaves, loaded...)
	}
	for _, leafFile := range luaLeafFiles {
		dir := filepath.Dir(leafFile)
		base := filepath.Base(leafFile)
		descriptor, err := bt.DecodeLuaLeafDescriptorFile(os.DirFS(dir), ".", base)
		if err != nil {
			return nil, err
		}
		leaves = append(leaves, descriptor)
	}
	return leaves, nil
}

func decodeJSONObject(data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var parsed map[string]any
	if err := decoder.Decode(&parsed); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after JSON object")
	}
	if parsed == nil {
		return map[string]any{}, nil
	}
	return parsed, nil
}

func jsonToLuaValue(raw any) (luascript.Value, error) {
	switch typed := raw.(type) {
	case nil:
		return luascript.Nil(), nil
	case bool:
		return luascript.Bool(typed), nil
	case json.Number:
		text := typed.String()
		if !strings.ContainsAny(text, ".eE") {
			if parsedInt, err := typed.Int64(); err == nil {
				return luascript.Int(parsedInt), nil
			}
		}
		parsedFloat, err := typed.Float64()
		if err != nil || math.IsNaN(parsedFloat) || math.IsInf(parsedFloat, 0) {
			return luascript.Nil(), fmt.Errorf("invalid JSON number %q", text)
		}
		return luascript.Float(parsedFloat), nil
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return luascript.Nil(), errors.New("non-finite JSON number")
		}
		return luascript.Float(typed), nil
	case string:
		return luascript.String(typed), nil
	case []any:
		items := make([]luascript.Value, len(typed))
		for index, element := range typed {
			converted, err := jsonToLuaValue(element)
			if err != nil {
				return luascript.Nil(), err
			}
			items[index] = converted
		}
		return luascript.FrozenList(items), nil
	case map[string]any:
		fields := make(map[string]luascript.Value, len(typed))
		for key, element := range typed {
			converted, err := jsonToLuaValue(element)
			if err != nil {
				return luascript.Nil(), err
			}
			fields[key] = converted
		}
		return luascript.FrozenTable(fields), nil
	default:
		return luascript.Nil(), fmt.Errorf("unsupported JSON value %T", raw)
	}
}

func seedBlackboardFromJSON(blackboard *bt.SimpleBlackboard, values map[string]any) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		raw := values[key]
		switch typed := raw.(type) {
		case nil:
			blackboard.ClearSharedValue(key)
		case bool:
			blackboard.SetSharedValue(key, *bt.BoolMemoryValue(typed))
		case json.Number:
			text := typed.String()
			if !strings.ContainsAny(text, ".eE") {
				parsedInt, err := typed.Int64()
				if err != nil {
					return fmt.Errorf("blackboard key %q: invalid integer %q", key, text)
				}
				blackboard.SetSharedValue(key, *bt.Int64MemoryValue(parsedInt))
			} else {
				parsedFloat, err := typed.Float64()
				if err != nil || math.IsNaN(parsedFloat) || math.IsInf(parsedFloat, 0) {
					return fmt.Errorf("blackboard key %q: invalid number %q", key, text)
				}
				blackboard.SetSharedValue(key, *bt.Float64MemoryValue(parsedFloat))
			}
		case string:
			blackboard.SetSharedValue(key, *bt.StringMemoryValue(typed))
		default:
			return fmt.Errorf("blackboard key %q: expected scalar (bool, number, or string), got %T", key, raw)
		}
	}
	return nil
}

func memorySnapshotToJSON(snapshot map[string]bt.MemoryValue) map[string]any {
	if len(snapshot) == 0 {
		return nil
	}
	result := make(map[string]any, len(snapshot))
	for key, value := range snapshot {
		switch value.Type {
		case bt.MemoryValueTypeBool:
			result[key] = value.BoolValue
		case bt.MemoryValueTypeInt32, bt.MemoryValueTypeInt64:
			result[key] = value.Int64Value
		case bt.MemoryValueTypeFloat64:
			result[key] = value.Float64Value
		case bt.MemoryValueTypeString:
			result[key] = value.StringValue
		default:
			result[key] = value.CustomValue
		}
	}
	return result
}

func nodeStateSnapshotToJSON(snapshot map[string]map[string]bt.MemoryValue) map[string]map[string]any {
	if len(snapshot) == 0 {
		return nil
	}
	result := make(map[string]map[string]any, len(snapshot))
	for nodePath, values := range snapshot {
		converted := memorySnapshotToJSON(values)
		if len(converted) > 0 {
			result[nodePath] = converted
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func classifyDiagnostic(err error) diagnostic {
	if err == nil {
		return diagnostic{}
	}
	classified := classifyErrorKind(err)
	if located, ok := errors.AsType[*bt.LocatedError](err); ok {
		classified.Range = &located.Range
	}
	return classified
}

func classifyErrorKind(err error) diagnostic {
	if decodeErr, ok := errors.AsType[*bt.DocumentDecodeError](err); ok {
		return diagnostic{Code: "document_decode", Source: decodeErr.Source, Message: decodeErr.Error()}
	}
	if nullErr, ok := errors.AsType[*bt.NullValueError](err); ok {
		return diagnostic{Code: "null_value", Source: nullErr.Source, Path: nullErr.Path, Message: nullErr.Error()}
	}
	if emptyStrErr, ok := errors.AsType[*bt.EmptyStringError](err); ok {
		return diagnostic{Code: "empty_string", Source: emptyStrErr.Source, Path: emptyStrErr.Path, Message: emptyStrErr.Error()}
	}
	if dupKeyErr, ok := errors.AsType[*bt.DuplicateKeyError](err); ok {
		return diagnostic{Code: "duplicate_key", Source: dupKeyErr.Source, Path: dupKeyErr.Path, Message: dupKeyErr.Error()}
	}
	if versionErr, ok := errors.AsType[*bt.SchemaVersionError](err); ok {
		return diagnostic{Code: "schema_version", Source: versionErr.Source, Message: versionErr.Error()}
	}
	if missingDocErr, ok := errors.AsType[*bt.MissingDocumentFieldError](err); ok {
		return diagnostic{Code: "missing_document_field", Source: missingDocErr.Source, Path: missingDocErr.Field, Message: missingDocErr.Error()}
	}
	if dupTreeErr, ok := errors.AsType[*bt.DuplicateTreeNameError](err); ok {
		return diagnostic{Code: "duplicate_tree_name", Source: dupTreeErr.Second, Message: dupTreeErr.Error()}
	}
	if unknownNodeErr, ok := errors.AsType[*bt.UnknownNodeTypeError](err); ok {
		return diagnostic{Code: "unknown_node_type", Source: unknownNodeErr.Source, Path: unknownNodeErr.Path, Message: unknownNodeErr.Error()}
	}
	if missingNodeErr, ok := errors.AsType[*bt.MissingNodeTypeError](err); ok {
		return diagnostic{Code: "missing_node_type", Source: missingNodeErr.Source, Path: missingNodeErr.Path, Message: missingNodeErr.Error()}
	}
	if unknownParamErr, ok := errors.AsType[*bt.UnknownParamError](err); ok {
		return diagnostic{Code: "unknown_param", Source: unknownParamErr.Source, Path: unknownParamErr.Path, Message: unknownParamErr.Error()}
	}
	if missingParamErr, ok := errors.AsType[*bt.MissingParamError](err); ok {
		return diagnostic{Code: "missing_param", Source: missingParamErr.Source, Path: missingParamErr.Path, Message: missingParamErr.Error()}
	}
	if paramValErr, ok := errors.AsType[*bt.ParamValueError](err); ok {
		return diagnostic{Code: "param_value", Source: paramValErr.Source, Path: paramValErr.Path, Message: paramValErr.Error()}
	}
	if unknownBindErr, ok := errors.AsType[*bt.UnknownBindingError](err); ok {
		return diagnostic{Code: "unknown_binding", Source: unknownBindErr.Source, Path: unknownBindErr.Path, Message: unknownBindErr.Error()}
	}
	if bindTypeErr, ok := errors.AsType[*bt.BindingTypeError](err); ok {
		return diagnostic{Code: "binding_type", Source: bindTypeErr.Source, Path: bindTypeErr.Path, Message: bindTypeErr.Error()}
	}
	if unknownPredErr, ok := errors.AsType[*bt.UnknownIncludePredicateError](err); ok {
		return diagnostic{Code: "unknown_include_predicate", Source: unknownPredErr.Source, Path: unknownPredErr.Path, Message: unknownPredErr.Error()}
	}
	if childShapeErr, ok := errors.AsType[*bt.ChildShapeError](err); ok {
		return diagnostic{Code: "child_shape", Source: childShapeErr.Source, Path: childShapeErr.Path, Message: childShapeErr.Error()}
	}
	if dupLabelErr, ok := errors.AsType[*bt.DuplicateLabelError](err); ok {
		return diagnostic{Code: "duplicate_label", Source: dupLabelErr.Source, Path: dupLabelErr.Second, Message: dupLabelErr.Error()}
	}
	if countLimitErr, ok := errors.AsType[*bt.TreeNodeCountLimitError](err); ok {
		return diagnostic{Code: "node_count_limit", Source: countLimitErr.Source, Path: countLimitErr.Path, Message: countLimitErr.Error()}
	}
	if depthLimitErr, ok := errors.AsType[*bt.TreeDepthLimitError](err); ok {
		return diagnostic{Code: "depth_limit", Source: depthLimitErr.Source, Path: depthLimitErr.Path, Message: depthLimitErr.Error()}
	}
	if memDeclErr, ok := errors.AsType[*bt.MemoryDeclarationError](err); ok {
		return diagnostic{Code: "memory_declaration", Source: memDeclErr.Source, Path: memDeclErr.Key, Message: memDeclErr.Error()}
	}
	if luaTypeErr, ok := errors.AsType[*bt.InvalidLuaLeafTypeError](err); ok {
		return diagnostic{Code: "invalid_lua_leaf_type", Source: luaTypeErr.Source, Message: luaTypeErr.Error()}
	}
	if luaDupErr, ok := errors.AsType[*bt.DuplicateLuaLeafError](err); ok {
		return diagnostic{Code: "duplicate_lua_leaf", Source: luaDupErr.Second, Message: luaDupErr.Error()}
	}
	if luaVerErr, ok := errors.AsType[*bt.LuaLeafAPIVersionError](err); ok {
		return diagnostic{Code: "lua_leaf_api_version", Source: luaVerErr.Source, Message: luaVerErr.Error()}
	}
	if luaDescErr, ok := errors.AsType[*bt.LuaLeafDescriptorError](err); ok {
		return diagnostic{Code: "lua_leaf_descriptor", Source: luaDescErr.Source, Path: luaDescErr.Field, Message: luaDescErr.Error()}
	}
	if luaCompileErr, ok := errors.AsType[*bt.LuaLeafCompileError](err); ok {
		return diagnostic{Code: "lua_leaf_compile", Source: luaCompileErr.Source, Message: luaCompileErr.Error()}
	}
	return diagnostic{Code: "error", Message: err.Error()}
}
