// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

// Blackboard is the per-entity persistent working memory passed through a
// behavior tree.
//
// Data holds the host's typed Go state by value (zero bytes when B is Empty),
// giving native Go nodes direct, zero-allocation field access. Script-declared
// shared blackboard memory and per-node Lua instance state are lazily allocated
// alongside Data and roll back transactionally on Lua faults.
type Blackboard[B any] struct {
	// Data holds the host's typed state by value.
	Data B

	shared    *MemoryScope
	nodeState map[string]*MemoryScope
}

// SimpleBlackboard is a turnkey key-value blackboard for consumers that do not
// define a custom host state struct.
type SimpleBlackboard = Blackboard[Empty]

// NewSimpleBlackboard constructs a fresh SimpleBlackboard.
func NewSimpleBlackboard() *SimpleBlackboard {
	return &SimpleBlackboard{}
}

// Stager is an optional interface that a host blackboard type B may implement
// when B contains reference fields (maps, slices, or pointers) that a shallow
// struct copy cannot isolate during Lua transactional staging.
type Stager[B any] interface {
	Stage() (staged B, commit func(destination *B))
}

// ResetScriptMemory clears all host-owned Lua shared blackboard memory and
// per-node instance state while leaving Data intact.
func (blackboard *Blackboard[B]) ResetScriptMemory() {
	if blackboard == nil {
		return
	}
	blackboard.shared = nil
	blackboard.nodeState = nil
}

// Shared returns the committed shared script memory scope, or nil if no shared
// script memory has been initialized yet.
//
// Shared is a pure reader; calling Set on a nil *MemoryScope is a no-op. Host
// Go code writing to shared memory should use SetSharedValue (or Set with a
// typed Key).
func (blackboard *Blackboard[B]) Shared() *MemoryScope {
	if blackboard == nil {
		return nil
	}
	return blackboard.shared
}

// NodeState returns the committed per-node script memory scope for nodePath, or
// nil if that node has not initialized any state yet.
//
// NodeState is a pure reader; calling Set on a nil *MemoryScope is a no-op.
// Host Go code writing to per-node state should use SetNodeStateValue.
func (blackboard *Blackboard[B]) NodeState(nodePath string) *MemoryScope {
	if blackboard == nil || len(blackboard.nodeState) == 0 {
		return nil
	}
	return blackboard.nodeState[nodePath]
}

// SharedSnapshot returns a copy of all committed shared memory values, or nil
// when empty.
func (blackboard *Blackboard[B]) SharedSnapshot() map[string]MemoryValue {
	if blackboard == nil {
		return nil
	}
	return blackboard.shared.Snapshot()
}

// NodeStateSnapshot returns a copy of all committed per-node state values for
// every node path that holds state, or nil when empty.
func (blackboard *Blackboard[B]) NodeStateSnapshot() map[string]map[string]MemoryValue {
	if blackboard == nil || len(blackboard.nodeState) == 0 {
		return nil
	}
	snapshot := make(map[string]map[string]MemoryValue, len(blackboard.nodeState))
	for nodePath, scope := range blackboard.nodeState {
		values := scope.Snapshot()
		if len(values) > 0 {
			snapshot[nodePath] = values
		}
	}
	if len(snapshot) == 0 {
		return nil
	}
	return snapshot
}

// GetSharedValue reads one committed shared memory value by key.
func (blackboard *Blackboard[B]) GetSharedValue(key string) (MemoryValue, bool) {
	if blackboard == nil || blackboard.shared == nil {
		return MemoryValue{}, false
	}
	return blackboard.shared.Get(key)
}

// SetSharedValue writes one committed shared memory value by key from Go code.
func (blackboard *Blackboard[B]) SetSharedValue(key string, value MemoryValue) {
	if blackboard == nil {
		return
	}
	if blackboard.shared == nil {
		blackboard.shared = &MemoryScope{}
	}
	blackboard.shared.Set(key, value)
}

// ClearSharedValue removes key from committed shared memory.
func (blackboard *Blackboard[B]) ClearSharedValue(key string) {
	if blackboard == nil || blackboard.shared == nil {
		return
	}
	blackboard.shared.Clear(key)
}

// GetNodeStateValue reads one committed per-node state value for nodePath by
// key.
func (blackboard *Blackboard[B]) GetNodeStateValue(nodePath, key string) (MemoryValue, bool) {
	if blackboard == nil || len(blackboard.nodeState) == 0 {
		return MemoryValue{}, false
	}
	return blackboard.nodeState[nodePath].Get(key)
}

// SetNodeStateValue writes one committed per-node state value for nodePath by
// key from Go code, initializing the per-node scope lazily if needed.
func (blackboard *Blackboard[B]) SetNodeStateValue(nodePath, key string, value MemoryValue) {
	if blackboard == nil {
		return
	}
	if blackboard.nodeState == nil {
		blackboard.nodeState = make(map[string]*MemoryScope)
	}
	scope := blackboard.nodeState[nodePath]
	if scope == nil {
		scope = &MemoryScope{}
		blackboard.nodeState[nodePath] = scope
	}
	scope.Set(key, value)
}

// ClearNodeStateValue removes key from committed per-node state for nodePath.
func (blackboard *Blackboard[B]) ClearNodeStateValue(nodePath, key string) {
	if blackboard == nil || len(blackboard.nodeState) == 0 {
		return
	}
	scope := blackboard.nodeState[nodePath]
	if scope == nil {
		return
	}
	scope.Clear(key)
	if scope.Len() == 0 && scope.schema == nil && scope.treeIdentity == "" {
		delete(blackboard.nodeState, nodePath)
		if len(blackboard.nodeState) == 0 {
			blackboard.nodeState = nil
		}
	}
}

// BlackboardScalar constrains the built-in Go scalar types supported by Key[T].
type BlackboardScalar interface {
	~bool | ~int32 | ~int64 | ~float64 | ~string
}

// Key is a compile-time typed handle for reading and writing a named entry in
// a Blackboard's shared memory from Go code, sharing the exact same storage
// namespace that Lua leaves read and write.
type Key[T BlackboardScalar] struct {
	name         string
	defaultValue *T
}

// NewKey creates a typed blackboard key without a static default.
func NewKey[T BlackboardScalar](name string) Key[T] {
	return Key[T]{name: name}
}

// NewKeyWithDefault creates a typed blackboard key with a static default value.
func NewKeyWithDefault[T BlackboardScalar](name string, defaultValue T) Key[T] {
	copied := defaultValue
	return Key[T]{name: name, defaultValue: &copied}
}

// Name returns the key's wire name.
func (key Key[T]) Name() string {
	return key.name
}

// Declaration produces the corresponding MemoryKeyDeclaration for compiling a
// TreeSet or MemoryScope.
func (key Key[T]) Declaration() MemoryKeyDeclaration {
	var zero T
	valueType := memoryValueTypeFor(zero)
	var defaultValue *MemoryValue
	if key.defaultValue != nil {
		encoded := encodeScalarMemoryValue(*key.defaultValue)
		defaultValue = &encoded
	}
	return MemoryKeyDeclaration{
		Name:    key.name,
		Type:    valueType,
		Default: defaultValue,
	}
}

// Get reads a typed key from the blackboard's shared memory. If the key is
// unset and key declares a default value, the default value and true are
// returned.
func (blackboard *Blackboard[B]) Get[T BlackboardScalar](key Key[T]) (T, bool) {
	var zero T
	if blackboard != nil && blackboard.shared != nil {
		if stored, ok := blackboard.shared.Get(key.name); ok {
			if decoded, match := decodeScalarMemoryValue[T](stored); match {
				return decoded, true
			}
		}
	}
	if key.defaultValue != nil {
		return *key.defaultValue, true
	}
	return zero, false
}

// Set writes a typed key into the blackboard's shared memory.
func (blackboard *Blackboard[B]) Set[T BlackboardScalar](key Key[T], value T) {
	if blackboard == nil {
		return
	}
	blackboard.SetSharedValue(key.name, encodeScalarMemoryValue(value))
}

// Clear removes a typed key from the blackboard's shared memory.
func (blackboard *Blackboard[B]) Clear[T BlackboardScalar](key Key[T]) {
	if blackboard == nil {
		return
	}
	blackboard.ClearSharedValue(key.name)
}

// Get is the function form of Blackboard.Get.
func Get[B any, T BlackboardScalar](blackboard *Blackboard[B], key Key[T]) (T, bool) {
	return blackboard.Get(key)
}

// Set is the function form of Blackboard.Set.
func Set[B any, T BlackboardScalar](blackboard *Blackboard[B], key Key[T], value T) {
	blackboard.Set(key, value)
}

// Clear is the function form of Blackboard.Clear.
func Clear[B any, T BlackboardScalar](blackboard *Blackboard[B], key Key[T]) {
	blackboard.Clear(key)
}

func memoryValueTypeFor[T BlackboardScalar](sample T) MemoryValueType {
	switch reflect.TypeOf(sample).Kind() {
	case reflect.Bool:
		return MemoryValueTypeBool
	case reflect.Int32:
		return MemoryValueTypeInt32
	case reflect.Int64:
		return MemoryValueTypeInt64
	case reflect.Float64:
		return MemoryValueTypeFloat64
	case reflect.String:
		return MemoryValueTypeString
	default:
		panic(fmt.Sprintf("bt: unsupported scalar key type %T", sample))
	}
}

func encodeScalarMemoryValue[T BlackboardScalar](value T) MemoryValue {
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Bool:
		return MemoryValue{Type: MemoryValueTypeBool, BoolValue: reflected.Bool()}
	case reflect.Int32:
		return MemoryValue{Type: MemoryValueTypeInt32, Int64Value: reflected.Int()}
	case reflect.Int64:
		return MemoryValue{Type: MemoryValueTypeInt64, Int64Value: reflected.Int()}
	case reflect.Float64:
		return MemoryValue{Type: MemoryValueTypeFloat64, Float64Value: reflected.Float()}
	case reflect.String:
		return MemoryValue{Type: MemoryValueTypeString, StringValue: reflected.String()}
	default:
		panic(fmt.Sprintf("bt: unsupported scalar key type %T", value))
	}
}

func decodeScalarMemoryValue[T BlackboardScalar](stored MemoryValue) (T, bool) {
	var zero T
	targetType := reflect.TypeOf(zero)
	switch targetType.Kind() {
	case reflect.Bool:
		if stored.Type != MemoryValueTypeBool {
			return zero, false
		}
		return reflect.ValueOf(stored.BoolValue).Convert(targetType).Interface().(T), true
	case reflect.Int32:
		if stored.Type != MemoryValueTypeInt32 && stored.Type != MemoryValueTypeInt64 {
			return zero, false
		}
		if stored.Int64Value < math.MinInt32 || stored.Int64Value > math.MaxInt32 {
			return zero, false
		}
		return reflect.ValueOf(int32(stored.Int64Value)).Convert(targetType).Interface().(T), true
	case reflect.Int64:
		if stored.Type != MemoryValueTypeInt64 && stored.Type != MemoryValueTypeInt32 {
			return zero, false
		}
		return reflect.ValueOf(stored.Int64Value).Convert(targetType).Interface().(T), true
	case reflect.Float64:
		if stored.Type != MemoryValueTypeFloat64 {
			return zero, false
		}
		return reflect.ValueOf(stored.Float64Value).Convert(targetType).Interface().(T), true
	case reflect.String:
		if stored.Type != MemoryValueTypeString {
			return zero, false
		}
		return reflect.ValueOf(stored.StringValue).Convert(targetType).Interface().(T), true
	default:
		return zero, false
	}
}

var reservedBlackboardFieldNames = map[string]struct{}{
	"get":    {},
	"set":    {},
	"clear":  {},
	"custom": {},
	"read":   {},
}

type hostBlackboardField[B any] struct {
	name     string
	goField  string
	typeName string
	readonly bool
	maxBytes int
	read     func(target *B) luascript.Value
	write    func(target *B, value luascript.Value) bool
	probe    luascript.Value
}

type hostBlackboardSchema[B any] struct {
	fields          map[string]hostBlackboardField[B]
	orderedNames    []string
	hasWritable     bool
	customStager    bool
	structTypeLabel string
}

func compileHostBlackboardSchema[B any]() (*hostBlackboardSchema[B], error) {
	goType := reflect.TypeFor[B]()
	schema := &hostBlackboardSchema[B]{
		fields:          make(map[string]hostBlackboardField[B]),
		structTypeLabel: goType.String(),
	}
	var zero B
	if _, ok := any(zero).(Stager[B]); ok {
		schema.customStager = true
	} else if _, ok := any(&zero).(Stager[B]); ok {
		schema.customStager = true
	}
	if goType.Kind() != reflect.Struct {
		return schema, nil
	}

	for field := range goType.Fields() {
		tag, hasTag := field.Tag.Lookup("bt")
		if !hasTag || tag == "" || tag == "-" {
			continue
		}
		if !field.IsExported() {
			return nil, fmt.Errorf("bt: host blackboard %s field %s carries a bt tag but is unexported", goType.String(), field.Name)
		}
		parsed, err := parseBlackboardFieldTag[B](goType.String(), field, tag)
		if err != nil {
			return nil, err
		}
		if _, duplicate := schema.fields[parsed.name]; duplicate {
			return nil, fmt.Errorf("bt: host blackboard %s declares duplicate bt field %q", goType.String(), parsed.name)
		}
		schema.fields[parsed.name] = parsed
		schema.orderedNames = append(schema.orderedNames, parsed.name)
		if !parsed.readonly {
			schema.hasWritable = true
		}
	}
	slices.Sort(schema.orderedNames)
	return schema, nil
}

func parseBlackboardFieldTag[B any](typeLabel string, field reflect.StructField, tag string) (hostBlackboardField[B], error) {
	parts := strings.Split(tag, ",")
	name := strings.TrimSpace(parts[0])
	if name == "" {
		return hostBlackboardField[B]{}, fmt.Errorf("bt: host blackboard %s field %s has empty bt tag name", typeLabel, field.Name)
	}
	if !memoryKeyNameRegex.MatchString(name) {
		return hostBlackboardField[B]{}, fmt.Errorf("bt: host blackboard %s field %s tag name %q must match %s", typeLabel, field.Name, name, MemoryKeyNamePattern)
	}
	if _, reserved := reservedBlackboardFieldNames[name]; reserved {
		return hostBlackboardField[B]{}, fmt.Errorf("bt: host blackboard %s field %s tag name %q is reserved", typeLabel, field.Name, name)
	}

	readonly := false
	maxBytes := MaxMemoryStringBytes
	for _, option := range parts[1:] {
		option = strings.TrimSpace(option)
		if option == "" {
			continue
		}
		switch {
		case option == "readonly":
			readonly = true
		case strings.HasPrefix(option, "maxbytes="):
			raw := strings.TrimPrefix(option, "maxbytes=")
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed <= 0 {
				return hostBlackboardField[B]{}, fmt.Errorf("bt: host blackboard %s field %s has invalid maxbytes=%q", typeLabel, field.Name, raw)
			}
			maxBytes = parsed
		default:
			return hostBlackboardField[B]{}, fmt.Errorf("bt: host blackboard %s field %s has unknown bt tag option %q", typeLabel, field.Name, option)
		}
	}

	fieldIndex := field.Index
	entry := hostBlackboardField[B]{
		name:     name,
		goField:  field.Name,
		readonly: readonly,
		maxBytes: maxBytes,
	}

	switch field.Type.Kind() {
	case reflect.Bool:
		entry.typeName = "bool"
		entry.probe = luascript.Bool(false)
		entry.read = func(target *B) luascript.Value {
			return luascript.Bool(reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).Bool())
		}
		if !readonly {
			entry.write = func(target *B, value luascript.Value) bool {
				parsed, ok := value.AsBool()
				if !ok {
					return false
				}
				reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).SetBool(parsed)
				return true
			}
		}
	case reflect.Int32:
		entry.typeName = "int32"
		entry.probe = luascript.Int(0)
		entry.read = func(target *B) luascript.Value {
			return luascript.Int(reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).Int())
		}
		if !readonly {
			entry.write = func(target *B, value luascript.Value) bool {
				parsed, ok := value.AsInt()
				if !ok || parsed < math.MinInt32 || parsed > math.MaxInt32 {
					return false
				}
				reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).SetInt(parsed)
				return true
			}
		}
	case reflect.Int64:
		entry.typeName = "int64"
		entry.probe = luascript.Int(0)
		entry.read = func(target *B) luascript.Value {
			return luascript.Int(reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).Int())
		}
		if !readonly {
			entry.write = func(target *B, value luascript.Value) bool {
				parsed, ok := value.AsInt()
				if !ok {
					return false
				}
				reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).SetInt(parsed)
				return true
			}
		}
	case reflect.Float32:
		entry.typeName = "float32"
		entry.probe = luascript.Float(0)
		entry.read = func(target *B) luascript.Value {
			return luascript.Float(reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).Float())
		}
		if !readonly {
			entry.write = func(target *B, value luascript.Value) bool {
				parsed, ok := value.AsFloat()
				if !ok || math.IsNaN(parsed) || math.IsInf(parsed, 0) || math.Abs(parsed) > math.MaxFloat32 {
					return false
				}
				reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).SetFloat(parsed)
				return true
			}
		}
	case reflect.Float64:
		entry.typeName = "float64"
		entry.probe = luascript.Float(0)
		entry.read = func(target *B) luascript.Value {
			return luascript.Float(reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).Float())
		}
		if !readonly {
			entry.write = func(target *B, value luascript.Value) bool {
				parsed, ok := value.AsFloat()
				if !ok || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
					return false
				}
				reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).SetFloat(parsed)
				return true
			}
		}
	case reflect.String:
		entry.typeName = "string"
		entry.probe = luascript.String("")
		entry.read = func(target *B) luascript.Value {
			return luascript.String(reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).String())
		}
		if !readonly {
			entry.write = func(target *B, value luascript.Value) bool {
				parsed, ok := value.AsString()
				if !ok || validateMemoryString(parsed, maxBytes) != nil {
					return false
				}
				reflect.ValueOf(target).Elem().FieldByIndex(fieldIndex).SetString(parsed)
				return true
			}
		}
	default:
		return hostBlackboardField[B]{}, fmt.Errorf(
			"bt: host blackboard %s field %s has unsupported bt-tagged type %s (supported: bool, int32, int64, float32, float64, string)",
			typeLabel, field.Name, field.Type.String(),
		)
	}

	return entry, nil
}
