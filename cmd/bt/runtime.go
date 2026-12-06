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

	"github.com/cafecito-games/luascript/pkg/luascript"

	"github.com/cafecito-games/bt/pkg/bt"
)

type diagnostic struct {
	Code    string `json:"code"`
	Source  string `json:"source,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

type emittedEvent struct {
	Name    string `json:"name"`
	Payload any    `json:"payload,omitempty"`
}

type cliEnv struct {
	input  luascript.Value
	events []emittedEvent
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
	bridge.Action(
		"emit",
		bt.LuaActionDoc{
			Name:    "emit",
			Channel: "events",
			Parameters: []bt.LuaFunctionParamDoc{
				{Name: "name", Type: "string", Description: "Non-empty event name (at most 64 bytes)."},
				{Name: "payload", Type: "any", Optional: true, Description: "Optional JSON-compatible scalar, list, or table payload."},
			},
			Returns:     "bool",
			Description: "Stages an event emitted if the leaf returns running or success; discarded on failure or fault.",
		},
		luascript.Bool(false),
		func(session *bt.LuaSession[bt.Empty, *cliEnv], call *luascript.HostCall) (luascript.Value, error) {
			name, argErr := call.ArgString(0)
			if argErr != nil || name == "" || len(name) > bt.MaxMemoryStringBytes {
				return luascript.Bool(false), nil
			}
			var payload any
			if rawPayload := call.Arg(1); !rawPayload.IsNil() {
				converted, ok := luaValueToJSON(rawPayload)
				if !ok {
					return luascript.Bool(false), nil
				}
				payload = converted
			}
			session.StageIntent(func(env *cliEnv) {
				if env == nil {
					return
				}
				env.events = append(env.events, emittedEvent{
					Name:    name,
					Payload: payload,
				})
			})
			return luascript.Bool(true), nil
		},
	)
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

func luaValueToJSON(value luascript.Value) (any, bool) {
	switch value.Kind() {
	case luascript.KindNil:
		return nil, true
	case luascript.KindBool:
		flag, _ := value.AsBool()
		return flag, true
	case luascript.KindInt:
		number, _ := value.AsInt()
		return number, true
	case luascript.KindFloat:
		number, _ := value.AsFloat()
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, false
		}
		return number, true
	case luascript.KindString:
		text, _ := value.AsString()
		return text, true
	case luascript.KindList:
		items, _ := value.AsList()
		out := make([]any, len(items))
		for index, item := range items {
			converted, ok := luaValueToJSON(item)
			if !ok {
				return nil, false
			}
			out[index] = converted
		}
		return out, true
	case luascript.KindTable:
		fields, _ := value.AsTable()
		out := make(map[string]any, len(fields))
		for key, item := range fields {
			converted, ok := luaValueToJSON(item)
			if !ok {
				return nil, false
			}
			out[key] = converted
		}
		return out, true
	default:
		return nil, false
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
	var decodeErr *bt.DocumentDecodeError
	if errors.As(err, &decodeErr) {
		return diagnostic{Code: "document_decode", Source: decodeErr.Source, Message: decodeErr.Error()}
	}
	var nullErr *bt.NullValueError
	if errors.As(err, &nullErr) {
		return diagnostic{Code: "null_value", Source: nullErr.Source, Path: nullErr.Path, Message: nullErr.Error()}
	}
	var emptyStrErr *bt.EmptyStringError
	if errors.As(err, &emptyStrErr) {
		return diagnostic{Code: "empty_string", Source: emptyStrErr.Source, Path: emptyStrErr.Path, Message: emptyStrErr.Error()}
	}
	var dupKeyErr *bt.DuplicateKeyError
	if errors.As(err, &dupKeyErr) {
		return diagnostic{Code: "duplicate_key", Source: dupKeyErr.Source, Path: dupKeyErr.Path, Message: dupKeyErr.Error()}
	}
	var versionErr *bt.SchemaVersionError
	if errors.As(err, &versionErr) {
		return diagnostic{Code: "schema_version", Source: versionErr.Source, Message: versionErr.Error()}
	}
	var missingDocErr *bt.MissingDocumentFieldError
	if errors.As(err, &missingDocErr) {
		return diagnostic{Code: "missing_document_field", Source: missingDocErr.Source, Path: missingDocErr.Field, Message: missingDocErr.Error()}
	}
	var dupTreeErr *bt.DuplicateTreeNameError
	if errors.As(err, &dupTreeErr) {
		return diagnostic{Code: "duplicate_tree_name", Source: dupTreeErr.Second, Message: dupTreeErr.Error()}
	}
	var unknownNodeErr *bt.UnknownNodeTypeError
	if errors.As(err, &unknownNodeErr) {
		return diagnostic{Code: "unknown_node_type", Source: unknownNodeErr.Source, Path: unknownNodeErr.Path, Message: unknownNodeErr.Error()}
	}
	var missingNodeErr *bt.MissingNodeTypeError
	if errors.As(err, &missingNodeErr) {
		return diagnostic{Code: "missing_node_type", Source: missingNodeErr.Source, Path: missingNodeErr.Path, Message: missingNodeErr.Error()}
	}
	var unknownParamErr *bt.UnknownParamError
	if errors.As(err, &unknownParamErr) {
		return diagnostic{Code: "unknown_param", Source: unknownParamErr.Source, Path: unknownParamErr.Path, Message: unknownParamErr.Error()}
	}
	var missingParamErr *bt.MissingParamError
	if errors.As(err, &missingParamErr) {
		return diagnostic{Code: "missing_param", Source: missingParamErr.Source, Path: missingParamErr.Path, Message: missingParamErr.Error()}
	}
	var paramValErr *bt.ParamValueError
	if errors.As(err, &paramValErr) {
		return diagnostic{Code: "param_value", Source: paramValErr.Source, Path: paramValErr.Path, Message: paramValErr.Error()}
	}
	var unknownBindErr *bt.UnknownBindingError
	if errors.As(err, &unknownBindErr) {
		return diagnostic{Code: "unknown_binding", Source: unknownBindErr.Source, Path: unknownBindErr.Path, Message: unknownBindErr.Error()}
	}
	var bindTypeErr *bt.BindingTypeError
	if errors.As(err, &bindTypeErr) {
		return diagnostic{Code: "binding_type", Source: bindTypeErr.Source, Path: bindTypeErr.Path, Message: bindTypeErr.Error()}
	}
	var unknownPredErr *bt.UnknownIncludePredicateError
	if errors.As(err, &unknownPredErr) {
		return diagnostic{Code: "unknown_include_predicate", Source: unknownPredErr.Source, Path: unknownPredErr.Path, Message: unknownPredErr.Error()}
	}
	var childShapeErr *bt.ChildShapeError
	if errors.As(err, &childShapeErr) {
		return diagnostic{Code: "child_shape", Source: childShapeErr.Source, Path: childShapeErr.Path, Message: childShapeErr.Error()}
	}
	var dupLabelErr *bt.DuplicateLabelError
	if errors.As(err, &dupLabelErr) {
		return diagnostic{Code: "duplicate_label", Source: dupLabelErr.Source, Path: dupLabelErr.Second, Message: dupLabelErr.Error()}
	}
	var countLimitErr *bt.TreeNodeCountLimitError
	if errors.As(err, &countLimitErr) {
		return diagnostic{Code: "node_count_limit", Source: countLimitErr.Source, Path: countLimitErr.Path, Message: countLimitErr.Error()}
	}
	var depthLimitErr *bt.TreeDepthLimitError
	if errors.As(err, &depthLimitErr) {
		return diagnostic{Code: "depth_limit", Source: depthLimitErr.Source, Path: depthLimitErr.Path, Message: depthLimitErr.Error()}
	}
	var memDeclErr *bt.MemoryDeclarationError
	if errors.As(err, &memDeclErr) {
		return diagnostic{Code: "memory_declaration", Source: memDeclErr.Source, Path: memDeclErr.Key, Message: memDeclErr.Error()}
	}
	var luaTypeErr *bt.InvalidLuaLeafTypeError
	if errors.As(err, &luaTypeErr) {
		return diagnostic{Code: "invalid_lua_leaf_type", Source: luaTypeErr.Source, Message: luaTypeErr.Error()}
	}
	var luaDupErr *bt.DuplicateLuaLeafError
	if errors.As(err, &luaDupErr) {
		return diagnostic{Code: "duplicate_lua_leaf", Source: luaDupErr.Second, Message: luaDupErr.Error()}
	}
	var luaVerErr *bt.LuaLeafAPIVersionError
	if errors.As(err, &luaVerErr) {
		return diagnostic{Code: "lua_leaf_api_version", Source: luaVerErr.Source, Message: luaVerErr.Error()}
	}
	var luaDescErr *bt.LuaLeafDescriptorError
	if errors.As(err, &luaDescErr) {
		return diagnostic{Code: "lua_leaf_descriptor", Source: luaDescErr.Source, Path: luaDescErr.Field, Message: luaDescErr.Error()}
	}
	var luaCompileErr *bt.LuaLeafCompileError
	if errors.As(err, &luaCompileErr) {
		return diagnostic{Code: "lua_leaf_compile", Source: luaCompileErr.Source, Message: luaCompileErr.Error()}
	}
	return diagnostic{Code: "error", Message: err.Error()}
}
