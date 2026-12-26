// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

const (
	// MaxLuaStateKeysPerLeaf caps declared or dynamic per-node instance memory
	// keys on one Lua leaf (accessible via ctx.state).
	MaxLuaStateKeysPerLeaf = 32

	// MaxSharedBlackboardKeysPerTree caps declared or dynamic per-tree shared
	// memory keys (accessible via ctx.blackboard.custom or ctx.blackboard).
	MaxSharedBlackboardKeysPerTree = 32

	// MaxMemoryStringBytes caps the UTF-8 byte length of any string value stored
	// in host-owned script memory or declared as a static default.
	MaxMemoryStringBytes = 64

	// MemoryKeyNamePattern is the canonical identifier pattern for host-owned
	// script memory keys.
	MemoryKeyNamePattern = `^[a-z][a-z0-9_]{0,31}$`
)

var memoryKeyNameRegex = regexp.MustCompile(MemoryKeyNamePattern)

// MemoryPolicy controls whether Lua scripts may access only predeclared memory
// keys or may also create bounded dynamic keys at runtime.
type MemoryPolicy uint8

const (
	// MemoryPolicyStrict requires every shared blackboard key and per-node state
	// key to be explicitly declared in advance with a type. Reading an undeclared
	// key raises a Lua runtime error; writing or clearing an undeclared key
	// returns false. This is the default policy.
	MemoryPolicyStrict MemoryPolicy = iota

	// MemoryPolicyBoundedDynamic allows scripts to read and write undeclared
	// scalar keys (bool, int64, float64, bounded string) up to the scope's
	// configured key limit while still enforcing declarations on declared keys.
	MemoryPolicyBoundedDynamic
)

// String returns the canonical name of the memory policy.
func (policy MemoryPolicy) String() string {
	switch policy {
	case MemoryPolicyStrict:
		return "strict"
	case MemoryPolicyBoundedDynamic:
		return "bounded_dynamic"
	default:
		return "unknown"
	}
}

// MemoryValueType names the host-enforced type of one script memory key.
type MemoryValueType string

const (
	// MemoryValueTypeBool stores a boolean value.
	MemoryValueTypeBool MemoryValueType = "bool"
	// MemoryValueTypeInt32 stores a signed 32-bit integer value.
	MemoryValueTypeInt32 MemoryValueType = "int32"
	// MemoryValueTypeInt64 stores a signed 64-bit integer value.
	MemoryValueTypeInt64 MemoryValueType = "int64"
	// MemoryValueTypeFloat64 stores a finite 64-bit floating-point value.
	MemoryValueTypeFloat64 MemoryValueType = "float64"
	// MemoryValueTypeString stores a bounded UTF-8 string containing no NUL bytes.
	MemoryValueTypeString MemoryValueType = "string"
)

// BuiltinMemoryValueTypes returns every built-in script memory value type in
// canonical order.
func BuiltinMemoryValueTypes() []MemoryValueType {
	return []MemoryValueType{
		MemoryValueTypeBool,
		MemoryValueTypeInt32,
		MemoryValueTypeInt64,
		MemoryValueTypeFloat64,
		MemoryValueTypeString,
	}
}

// IsBuiltin reports whether valueType is one of the built-in memory value types.
func (valueType MemoryValueType) IsBuiltin() bool {
	switch valueType {
	case MemoryValueTypeBool,
		MemoryValueTypeInt32,
		MemoryValueTypeInt64,
		MemoryValueTypeFloat64,
		MemoryValueTypeString:
		return true
	default:
		return false
	}
}

// MemoryTypeCodec plugs a domain-specific validated memory value type (such as
// an opaque live entity reference) into a LuaBridge and its memory schemas.
type MemoryTypeCodec[B, E any] interface {
	// Type returns the unique MemoryValueType identifier (for example "entity_ref").
	Type() MemoryValueType
	// AllowsStaticDefault reports whether JSON/Go key declarations may carry a
	// static default value for this type.
	AllowsStaticDefault() bool
	// Description documents the type in machine-readable API metadata.
	Description() string
	// ValidateDefault validates a static default when AllowsStaticDefault is true.
	ValidateDefault(value *MemoryValue) error
	// ToLua converts a stored MemoryValue into a Lua value during a session.
	// Returning (_, false) yields nil to Lua (for example, when a stored entity
	// reference is no longer live or visible).
	ToLua(session *LuaSession[B, E], value MemoryValue) (luascript.Value, bool)
	// FromLua validates and converts a Lua argument into a stored MemoryValue.
	// Returning (_, false) rejects the write and returns false to Lua.
	FromLua(session *LuaSession[B, E], value luascript.Value) (MemoryValue, bool)
}

// LuaTypeNamer is implemented by a MemoryTypeCodec that knows the Lua type its
// values present as, such as "string" for an opaque reference the host encodes
// as text.
//
// A codec's Type() is a wire name in the same namespace as the built-in memory
// types, not a Lua type, so generated definitions cannot name it. A codec that
// implements this interface keeps the whole memory accessor union precise; a
// codec that does not renders the union as any, which an editor accepts
// without checking what is passed.
type LuaTypeNamer interface {
	// LuaType returns the Lua type expression the codec's values present as.
	LuaType() string
}

// memoryTypeSpec is the type-erased compile-time view of a custom MemoryTypeCodec
// used by memory schema validation without tying schemas to generic parameters.
type memoryTypeSpec struct {
	valueType           MemoryValueType
	allowsStaticDefault bool
	description         string
	validateDefault     func(value *MemoryValue) error
	normalizeDefault    func(value *MemoryValue) (*MemoryValue, error)
}

// MemoryValue holds one typed value stored in host-owned script memory or
// declared as a static default.
type MemoryValue struct {
	Type         MemoryValueType
	BoolValue    bool
	Int64Value   int64
	Float64Value float64
	StringValue  string
	CustomValue  any
}

// BoolMemoryValue constructs a typed bool memory value.
func BoolMemoryValue(value bool) *MemoryValue {
	return &MemoryValue{Type: MemoryValueTypeBool, BoolValue: value}
}

// Int32MemoryValue constructs a typed int32 memory value.
func Int32MemoryValue(value int32) *MemoryValue {
	return &MemoryValue{Type: MemoryValueTypeInt32, Int64Value: int64(value)}
}

// Int64MemoryValue constructs a typed int64 memory value.
func Int64MemoryValue(value int64) *MemoryValue {
	return &MemoryValue{Type: MemoryValueTypeInt64, Int64Value: value}
}

// Float64MemoryValue constructs a typed float64 memory value.
func Float64MemoryValue(value float64) *MemoryValue {
	return &MemoryValue{Type: MemoryValueTypeFloat64, Float64Value: value}
}

// StringMemoryValue constructs a typed string memory value.
func StringMemoryValue(value string) *MemoryValue {
	return &MemoryValue{Type: MemoryValueTypeString, StringValue: value}
}

// CustomMemoryValue constructs a host-defined typed memory value.
func CustomMemoryValue(valueType MemoryValueType, value any) *MemoryValue {
	return &MemoryValue{Type: valueType, CustomValue: value}
}

// Int32 returns the stored integer value as int32 when Type is MemoryValueTypeInt32.
func (value MemoryValue) Int32() (int32, bool) {
	if value.Type != MemoryValueTypeInt32 {
		return 0, false
	}
	return int32(value.Int64Value), true
}

// Clone returns a copy of value, or nil when value is nil.
func (value *MemoryValue) Clone() *MemoryValue {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

// MarshalJSON serializes built-in memory values as plain JSON primitives.
func (value MemoryValue) MarshalJSON() ([]byte, error) {
	switch value.Type {
	case MemoryValueTypeBool:
		return json.Marshal(value.BoolValue)
	case MemoryValueTypeInt32:
		return json.Marshal(int32(value.Int64Value))
	case MemoryValueTypeInt64:
		return json.Marshal(value.Int64Value)
	case MemoryValueTypeFloat64:
		if math.IsNaN(value.Float64Value) || math.IsInf(value.Float64Value, 0) {
			return nil, fmt.Errorf("bt: non-finite float64 memory value cannot be serialized to JSON")
		}
		return json.Marshal(value.Float64Value)
	case MemoryValueTypeString:
		return json.Marshal(value.StringValue)
	default:
		return nil, fmt.Errorf("bt: memory value type %q cannot be serialized as a static JSON value", value.Type)
	}
}

// UnmarshalJSON decodes a plain JSON primitive (bool, number, or string) into a
// MemoryValue. Integer numbers decode as MemoryValueTypeInt64 and can be
// narrowed to int32 during schema compilation when the declaration type is int32.
func (value *MemoryValue) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	var raw any
	if err := decoder.Decode(&raw); err != nil {
		return err
	}
	switch typed := raw.(type) {
	case bool:
		*value = MemoryValue{Type: MemoryValueTypeBool, BoolValue: typed}
		return nil
	case json.Number:
		text := typed.String()
		if !strings.ContainsAny(text, ".eE") {
			parsedInt, err := typed.Int64()
			if err != nil {
				return fmt.Errorf("bt: default integer %s is not representable as int64", text)
			}
			*value = MemoryValue{Type: MemoryValueTypeInt64, Int64Value: parsedInt}
			return nil
		}
		parsedFloat, err := typed.Float64()
		if err != nil || math.IsNaN(parsedFloat) || math.IsInf(parsedFloat, 0) {
			return fmt.Errorf("bt: default number %s is not a finite float64", text)
		}
		*value = MemoryValue{Type: MemoryValueTypeFloat64, Float64Value: parsedFloat}
		return nil
	case string:
		*value = MemoryValue{Type: MemoryValueTypeString, StringValue: typed}
		return nil
	default:
		return fmt.Errorf("bt: unsupported memory default JSON kind %T", raw)
	}
}

// MemoryKeyDeclaration declares one host-owned typed memory key for either a
// Lua leaf's per-node state (ctx.state) or a tree's shared blackboard memory.
//
// Its fields carry doc tags so a generated tree-editor schema publishes the
// same descriptions the Go source states, as TreeDocument's do.
type MemoryKeyDeclaration struct {
	Name    string          `json:"name" doc:"Key name a leaf reads and writes. Under the strict memory policy, a key absent from this list faults the leaf."`
	Type    MemoryValueType `json:"type" doc:"Declared value type. A write of any other type is refused without mutating."`
	Default *MemoryValue    `json:"default,omitempty" doc:"Value the key reads as before anything is written. Absent means the key reads as nil."`
}

func cloneMemoryKeyDeclarations(declarations []MemoryKeyDeclaration) []MemoryKeyDeclaration {
	if len(declarations) == 0 {
		return nil
	}
	cloned := make([]MemoryKeyDeclaration, len(declarations))
	for index := range declarations {
		cloned[index] = MemoryKeyDeclaration{
			Name:    declarations[index].Name,
			Type:    declarations[index].Type,
			Default: declarations[index].Default.Clone(),
		}
	}
	return cloned
}

// compiledMemorySchema is the immutable validated schema for one memory scope
// (either a Lua leaf's state_keys or a tree's shared_blackboard_keys).
type compiledMemorySchema struct {
	keys        map[string]MemoryKeyDeclaration
	orderedKeys []string
	maxKeys     int
	// declaredDefaults keeps the JSON form of defaults a codec normalized, so
	// published declarations still serialize and recompile.
	declaredDefaults map[string]*MemoryValue
}

func (schema *compiledMemorySchema) declaredDefault(key string) *MemoryValue {
	if declared, normalized := schema.declaredDefaults[key]; normalized {
		return declared.Clone()
	}
	return schema.keys[key].Default.Clone()
}

func compileMemorySchema(
	scope string,
	source string,
	declarations []MemoryKeyDeclaration,
	maxKeys int,
	customTypes map[MemoryValueType]memoryTypeSpec,
) (*compiledMemorySchema, error) {
	if maxKeys <= 0 {
		maxKeys = MaxSharedBlackboardKeysPerTree
	}
	if len(declarations) > maxKeys {
		return nil, &MemoryDeclarationError{
			Scope:  scope,
			Source: source,
			Reason: fmt.Sprintf("declares %d keys, maximum allowed is %d", len(declarations), maxKeys),
		}
	}
	keys := make(map[string]MemoryKeyDeclaration, len(declarations))
	orderedKeys := make([]string, 0, len(declarations))
	var declaredDefaults map[string]*MemoryValue
	for _, declaration := range declarations {
		if !memoryKeyNameRegex.MatchString(declaration.Name) {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    declaration.Name,
				Reason: fmt.Sprintf("name must match %s", MemoryKeyNamePattern),
			}
		}
		if _, duplicate := keys[declaration.Name]; duplicate {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    declaration.Name,
				Reason: "duplicate memory key name",
			}
		}
		customSpec, isCustom := customTypes[declaration.Type]
		if !declaration.Type.IsBuiltin() && !isCustom {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    declaration.Name,
				Reason: fmt.Sprintf("unsupported memory value type %q", declaration.Type),
			}
		}
		var normalizedDefault *MemoryValue
		if declaration.Default != nil {
			resolved, err := validateAndNormalizeStaticDefault(
				scope,
				source,
				declaration.Name,
				declaration.Type,
				declaration.Default,
				customSpec,
				isCustom,
			)
			if err != nil {
				return nil, err
			}
			normalizedDefault = resolved
			if customSpec.normalizeDefault != nil {
				if declaredDefaults == nil {
					declaredDefaults = make(map[string]*MemoryValue)
				}
				declaredDefaults[declaration.Name] = declaration.Default.Clone()
			}
		}
		keys[declaration.Name] = MemoryKeyDeclaration{
			Name:    declaration.Name,
			Type:    declaration.Type,
			Default: normalizedDefault,
		}
		orderedKeys = append(orderedKeys, declaration.Name)
	}
	slices.Sort(orderedKeys)
	return &compiledMemorySchema{
		keys:             keys,
		orderedKeys:      orderedKeys,
		maxKeys:          maxKeys,
		declaredDefaults: declaredDefaults,
	}, nil
}

func validateAndNormalizeStaticDefault(
	scope string,
	source string,
	keyName string,
	declaredType MemoryValueType,
	defaultValue *MemoryValue,
	customSpec memoryTypeSpec,
	isCustom bool,
) (*MemoryValue, error) {
	if isCustom {
		if !customSpec.allowsStaticDefault {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: fmt.Sprintf("%s memory keys cannot declare a static default value", declaredType),
			}
		}
		normalized := defaultValue.Clone()
		var err error
		if customSpec.normalizeDefault != nil {
			normalized, err = customSpec.normalizeDefault(defaultValue)
		} else if customSpec.validateDefault != nil {
			err = customSpec.validateDefault(defaultValue)
		}
		if err != nil {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: err.Error(),
			}
		}
		return normalized, nil
	}

	switch declaredType {
	case MemoryValueTypeBool:
		if defaultValue.Type != MemoryValueTypeBool {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: fmt.Sprintf("default value type %q does not match declared type %q", defaultValue.Type, declaredType),
			}
		}
		return BoolMemoryValue(defaultValue.BoolValue), nil
	case MemoryValueTypeInt32:
		if defaultValue.Type != MemoryValueTypeInt32 && defaultValue.Type != MemoryValueTypeInt64 {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: fmt.Sprintf("default value type %q does not match declared type %q", defaultValue.Type, declaredType),
			}
		}
		if defaultValue.Int64Value < math.MinInt32 || defaultValue.Int64Value > math.MaxInt32 {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: fmt.Sprintf("default integer %d is outside the int32 range", defaultValue.Int64Value),
			}
		}
		return Int32MemoryValue(int32(defaultValue.Int64Value)), nil
	case MemoryValueTypeInt64:
		if defaultValue.Type != MemoryValueTypeInt64 && defaultValue.Type != MemoryValueTypeInt32 {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: fmt.Sprintf("default value type %q does not match declared type %q", defaultValue.Type, declaredType),
			}
		}
		return Int64MemoryValue(defaultValue.Int64Value), nil
	case MemoryValueTypeFloat64:
		switch defaultValue.Type {
		case MemoryValueTypeFloat64:
			if math.IsNaN(defaultValue.Float64Value) || math.IsInf(defaultValue.Float64Value, 0) {
				return nil, &MemoryDeclarationError{
					Scope:  scope,
					Source: source,
					Key:    keyName,
					Reason: "default float64 must be finite",
				}
			}
			return Float64MemoryValue(defaultValue.Float64Value), nil
		case MemoryValueTypeInt32, MemoryValueTypeInt64:
			return Float64MemoryValue(float64(defaultValue.Int64Value)), nil
		default:
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: fmt.Sprintf("default value type %q does not match declared type %q", defaultValue.Type, declaredType),
			}
		}
	case MemoryValueTypeString:
		if defaultValue.Type != MemoryValueTypeString {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: fmt.Sprintf("default value type %q does not match declared type %q", defaultValue.Type, declaredType),
			}
		}
		if err := validateMemoryString(defaultValue.StringValue, MaxMemoryStringBytes); err != nil {
			return nil, &MemoryDeclarationError{
				Scope:  scope,
				Source: source,
				Key:    keyName,
				Reason: err.Error(),
			}
		}
		return StringMemoryValue(defaultValue.StringValue), nil
	default:
		return nil, &MemoryDeclarationError{
			Scope:  scope,
			Source: source,
			Key:    keyName,
			Reason: fmt.Sprintf("unsupported memory value type %q", declaredType),
		}
	}
}

func validateMemoryString(value string, maxBytes int) error {
	if maxBytes <= 0 {
		maxBytes = MaxMemoryStringBytes
	}
	if len(value) > maxBytes {
		return fmt.Errorf("string length %d bytes exceeds maximum %d bytes", len(value), maxBytes)
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("string must be valid UTF-8")
	}
	if strings.ContainsRune(value, 0) {
		return fmt.Errorf("string must not contain NUL bytes")
	}
	return nil
}

func (schema *compiledMemorySchema) newInitializedScope(treeIdentity string) *MemoryScope {
	scope := &MemoryScope{
		schema:       schema,
		treeIdentity: treeIdentity,
	}
	if schema == nil || len(schema.orderedKeys) == 0 {
		return scope
	}
	for _, key := range schema.orderedKeys {
		declaration := schema.keys[key]
		if declaration.Default != nil {
			if scope.values == nil {
				scope.values = make(map[string]MemoryValue, len(schema.orderedKeys))
			}
			scope.values[key] = *declaration.Default
		}
	}
	return scope
}

// MemoryScope stores the committed host-owned typed memory values for one scope
// (either an entity's shared blackboard memory or one Lua leaf node instance's
// private state).
type MemoryScope struct {
	schema       *compiledMemorySchema
	treeIdentity string
	values       map[string]MemoryValue
}

// NewMemoryScope constructs an initialized MemoryScope from validated
// declarations and their static defaults.
func NewMemoryScope(declarations []MemoryKeyDeclaration, treeIdentity string) (*MemoryScope, error) {
	schema, err := compileMemorySchema("scope", treeIdentity, declarations, MaxSharedBlackboardKeysPerTree, nil)
	if err != nil {
		return nil, err
	}
	return schema.newInitializedScope(treeIdentity), nil
}

// Get returns a copy of the committed value for key, or false when unset.
func (scope *MemoryScope) Get(key string) (MemoryValue, bool) {
	if scope == nil || len(scope.values) == 0 {
		return MemoryValue{}, false
	}
	value, ok := scope.values[key]
	return value, ok
}

// Set writes a value directly into the committed scope from host Go code.
//
// Set is a no-op when scope is nil (such as an uninitialized scope returned by
// Blackboard.Shared or Blackboard.NodeState). Host Go code writing to a
// Blackboard should use Blackboard.SetSharedValue or
// Blackboard.SetNodeStateValue instead.
func (scope *MemoryScope) Set(key string, value MemoryValue) {
	if scope == nil {
		return
	}
	if scope.values == nil {
		scope.values = make(map[string]MemoryValue)
	}
	scope.values[key] = value
}

// Clear removes key from the committed scope.
func (scope *MemoryScope) Clear(key string) {
	if scope == nil || len(scope.values) == 0 {
		return
	}
	delete(scope.values, key)
}

// Len returns the number of currently set keys in the scope.
func (scope *MemoryScope) Len() int {
	if scope == nil {
		return 0
	}
	return len(scope.values)
}

// Snapshot returns a copy of all currently set committed values, or nil when
// the scope is nil or empty.
func (scope *MemoryScope) Snapshot() map[string]MemoryValue {
	if scope == nil || len(scope.values) == 0 {
		return nil
	}
	copied := make(map[string]MemoryValue, len(scope.values))
	maps.Copy(copied, scope.values)
	return copied
}

// stagedMemoryScope buffers reads and mutations for one memory scope during a
// single Lua invocation so faults roll back completely without mutating the
// committed Blackboard state.
type stagedMemoryScope struct {
	schema       *compiledMemorySchema
	treeIdentity string
	policy       MemoryPolicy
	maxKeys      int
	committed    *MemoryScope
	writes       map[string]MemoryValue
	clears       map[string]struct{}
	initialized  bool
	dirty        bool
}

func newStagedMemoryScope(
	schema *compiledMemorySchema,
	treeIdentity string,
	committed *MemoryScope,
	policy MemoryPolicy,
	maxKeys int,
) *stagedMemoryScope {
	var scope stagedMemoryScope
	scope.init(schema, treeIdentity, committed, policy, maxKeys)
	return &scope
}

func (staged *stagedMemoryScope) init(
	schema *compiledMemorySchema,
	treeIdentity string,
	committed *MemoryScope,
	policy MemoryPolicy,
	maxKeys int,
) {
	if maxKeys <= 0 {
		maxKeys = MaxSharedBlackboardKeysPerTree
	}
	if schema != nil && schema.maxKeys > 0 {
		maxKeys = schema.maxKeys
	}
	// Preserve host-seeded MemoryScope values when committed has no schema/identity
	// yet (for example, Go code called bt.Set(blackboard, key, val) before the
	// first Lua leaf ticked). Reset only when an already-bound scope belongs to a
	// different compiled tree or schema.
	needsInit := false
	switch {
	case committed == nil:
		needsInit = true
	case committed.schema == nil && committed.treeIdentity == "":
		needsInit = false
	case committed.schema != schema || committed.treeIdentity != treeIdentity:
		needsInit = true
		committed = nil
	}
	staged.schema = schema
	staged.treeIdentity = treeIdentity
	staged.policy = policy
	staged.maxKeys = maxKeys
	staged.committed = committed
	staged.initialized = !needsInit
	staged.dirty = false
	if len(staged.writes) > 0 {
		clear(staged.writes)
	}
	if len(staged.clears) > 0 {
		clear(staged.clears)
	}
}

func (staged *stagedMemoryScope) resetRefs() {
	staged.schema = nil
	staged.treeIdentity = ""
	staged.committed = nil
	staged.initialized = false
	staged.dirty = false
	if len(staged.writes) > 0 {
		clear(staged.writes)
	}
	if len(staged.clears) > 0 {
		clear(staged.clears)
	}
}

func (staged *stagedMemoryScope) declaration(key string) (MemoryKeyDeclaration, bool) {
	if staged == nil || staged.schema == nil {
		return MemoryKeyDeclaration{}, false
	}
	declaration, ok := staged.schema.keys[key]
	return declaration, ok
}

func (staged *stagedMemoryScope) read(key string) (MemoryValue, bool, error) {
	declaration, declared := staged.declaration(key)
	if !declared && staged.policy == MemoryPolicyStrict {
		return MemoryValue{}, false, fmt.Errorf("undeclared memory key %q", key)
	}
	if _, cleared := staged.clears[key]; cleared {
		return MemoryValue{}, false, nil
	}
	if written, hasWrite := staged.writes[key]; hasWrite {
		return written, true, nil
	}
	if staged.initialized && staged.committed != nil {
		if value, present := staged.committed.values[key]; present {
			return value, true, nil
		}
	}
	if declared && declaration.Default != nil {
		return *declaration.Default, true, nil
	}
	return MemoryValue{}, false, nil
}

func (staged *stagedMemoryScope) projectedKeyCountWith(candidateKey string) int {
	keys := make(map[string]struct{})
	if staged.initialized && staged.committed != nil {
		for existingKey := range staged.committed.values {
			keys[existingKey] = struct{}{}
		}
	} else if staged.schema != nil {
		for _, declaredKey := range staged.schema.orderedKeys {
			if staged.schema.keys[declaredKey].Default != nil {
				keys[declaredKey] = struct{}{}
			}
		}
	}
	for clearedKey := range staged.clears {
		delete(keys, clearedKey)
	}
	for writtenKey := range staged.writes {
		keys[writtenKey] = struct{}{}
	}
	keys[candidateKey] = struct{}{}
	return len(keys)
}

func (staged *stagedMemoryScope) write(key string, value MemoryValue) bool {
	if _, declared := staged.declaration(key); !declared {
		if staged.policy != MemoryPolicyBoundedDynamic {
			return false
		}
		if !memoryKeyNameRegex.MatchString(key) {
			return false
		}
		if staged.projectedKeyCountWith(key) > staged.maxKeys {
			return false
		}
	}
	if staged.writes == nil {
		staged.writes = make(map[string]MemoryValue)
	}
	delete(staged.clears, key)
	staged.writes[key] = value
	staged.dirty = true
	return true
}

func (staged *stagedMemoryScope) clearKey(key string) bool {
	if _, declared := staged.declaration(key); !declared {
		if staged.policy != MemoryPolicyBoundedDynamic {
			return false
		}
		if !memoryKeyNameRegex.MatchString(key) {
			return false
		}
	}
	if staged.clears == nil {
		staged.clears = make(map[string]struct{})
	}
	delete(staged.writes, key)
	staged.clears[key] = struct{}{}
	staged.dirty = true
	return true
}

func (staged *stagedMemoryScope) commit() *MemoryScope {
	if staged == nil {
		return nil
	}
	target := staged.committed
	if !staged.initialized || target == nil {
		target = staged.schema.newInitializedScope(staged.treeIdentity)
	} else if target.schema == nil && target.treeIdentity == "" {
		// Bind a host-seeded scope to this tree's schema and populate any
		// missing static defaults without clobbering host-seeded keys.
		target.schema = staged.schema
		target.treeIdentity = staged.treeIdentity
		if staged.schema != nil {
			for _, key := range staged.schema.orderedKeys {
				declaration := staged.schema.keys[key]
				if declaration.Default != nil {
					if _, exists := target.values[key]; !exists {
						if target.values == nil {
							target.values = make(map[string]MemoryValue, len(staged.schema.orderedKeys))
						}
						target.values[key] = *declaration.Default
					}
				}
			}
		}
	}
	if !staged.dirty {
		return target
	}
	for key := range staged.clears {
		delete(target.values, key)
	}
	for key, value := range staged.writes {
		if target.values == nil {
			target.values = make(map[string]MemoryValue, len(staged.writes))
		}
		target.values[key] = value
	}
	return target
}
