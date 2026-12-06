// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

const (
	luaHandleFieldNamesKey = "__field_names"
	luaWrappedLeafPrefix   = "local function __bt_leaf_module(...)\n"
	luaWrappedLeafSuffix   = "\nend\n"

	// luaHostBridgeTrampoline runs in trusted host-compiled Lua around every
	// untrusted leaf module. It enforces frozen read-only proxies for ctx,
	// ctx.blackboard, ctx.blackboard.custom, and ctx.state, validates memory
	// argument types before crossing into Go, invalidates the blackboard proxy
	// memo cache on any mutating call so live staged updates are immediately
	// visible, and checks that the leaf returns a status string.
	luaHostBridgeTrampoline = `
return function(__data, __blackboard_data, __config, __raw, __args, __probe_only)
	local _type = type
	local _error = error
	local _setmetatable = setmetatable
	local _next = next
	local _table_sort = table.sort

	local _leaf = __bt_leaf_module()
	local _leaf_type = _type(_leaf)
	if _leaf_type ~= "function" then
		return nil, "not_callable:" .. _leaf_type
	end
	if __probe_only then
		return "ok"
	end

	local _charge = __raw.charge_host_call
	local function _frozen_error()
		_error("cannot modify frozen table")
	end

	local _absent_field = {}

	local function _make_frozen_proxy(methods, backing_data)
		local cache
		if backing_data ~= nil then
			cache = {}
		end

		local function _invalidate()
			if cache ~= nil then
				cache = {}
			end
		end

		local function _lookup(_, key)
			if cache == nil then
				return methods[key]
			end
			local cached = cache[key]
			if cached ~= nil then
				if cached == _absent_field then
					return nil
				end
				return cached
			end
			if _type(key) ~= "string" then
				return nil
			end
			local method = methods[key]
			if method ~= nil then
				cache[key] = method
				return method
			end
			if key == "__field_names" then
				return nil
			end
			local value = backing_data[key]
			if value == nil then
				cache[key] = _absent_field
			else
				cache[key] = value
			end
			return value
		end

		local function _iterate()
			local keys = {}
			local seen = {}
			local count = 0
			for key in _next, methods do
				count = count + 1
				keys[count] = key
				seen[key] = true
			end
			if backing_data ~= nil then
				local data_keys = backing_data.__field_names
				for index = 1, #data_keys do
					local key = data_keys[index]
					if not seen[key] then
						seen[key] = true
						count = count + 1
						keys[count] = key
					end
				end
			end
			_table_sort(keys)
			local index = 0
			return function()
				while true do
					index = index + 1
					local key = keys[index]
					if key == nil then
						return nil
					end
					local value = _lookup(nil, key)
					if value ~= nil then
						return key, value
					end
				end
			end
		end

		local proxy = _setmetatable({}, {
			__index = _lookup,
			__newindex = _frozen_error,
			__pairs = _iterate,
			__metatable = "frozen",
		})
		return proxy, _invalidate
	end

	local function _wrap_memory_get(raw_callback, label)
		return function(key)
			if _type(key) ~= "string" then
				_charge()
				_error(label .. ": expected string key")
			end
			return raw_callback(key)
		end
	end

	local function _wrap_memory_set(raw_callback, on_mutate)
		return function(key, value)
			if _type(key) ~= "string" then
				_charge()
				return false
			end
			local value_type = _type(value)
			if value_type ~= "nil" and value_type ~= "boolean" and value_type ~= "number" and value_type ~= "string" then
				_charge()
				return false
			end
			local ok = raw_callback(key, value)
			if ok and on_mutate ~= nil then
				on_mutate()
			end
			return ok
		end
	end

	local function _wrap_memory_clear(raw_callback, on_mutate)
		return function(key)
			if _type(key) ~= "string" then
				_charge()
				return false
			end
			local ok = raw_callback(key)
			if ok and on_mutate ~= nil then
				on_mutate()
			end
			return ok
		end
	end

	local function _make_memory_proxy(get_callback, set_callback, clear_callback, label)
		local methods = {
			get = _wrap_memory_get(get_callback, label .. ".get"),
			set = _wrap_memory_set(set_callback, nil),
			clear = _wrap_memory_clear(clear_callback, nil),
		}
		local proxy = _make_frozen_proxy(methods, nil)
		return proxy
	end

	local _shared_memory = _make_memory_proxy(__raw.shared_get, __raw.shared_set, __raw.shared_clear, "blackboard.custom")
	local _state_memory = _make_memory_proxy(__raw.state_get, __raw.state_set, __raw.state_clear, "state")

	local _invalidate_blackboard = nil
	local function _invalidate_bb()
		if _invalidate_blackboard ~= nil then
			_invalidate_blackboard()
		end
	end

	local _blackboard_methods = {
		custom = _shared_memory,
	}

	if __config.has_host_fields then
		_blackboard_methods.read = function()
			return __raw.host_bb_read()
		end
		if __config.has_writable_host_fields then
			_blackboard_methods.set = _wrap_memory_set(__raw.host_bb_set, _invalidate_bb)
		end
	else
		_blackboard_methods.get = _wrap_memory_get(__raw.shared_get, "blackboard.get")
		_blackboard_methods.set = _wrap_memory_set(__raw.shared_set, nil)
		_blackboard_methods.clear = _wrap_memory_clear(__raw.shared_clear, nil)
	end

	local _bb_methods = __config.bb_method_names
	for index = 1, #_bb_methods do
		local name = _bb_methods[index]
		local raw_fn = __raw["bm_" .. name]
		_blackboard_methods[name] = function(...)
			return raw_fn(...)
		end
	end

	local _bb_mutators = __config.bb_mutator_names
	for index = 1, #_bb_mutators do
		local name = _bb_mutators[index]
		local raw_fn = __raw["bm_" .. name]
		_blackboard_methods[name] = function(...)
			_invalidate_bb()
			return raw_fn(...)
		end
	end

	local _blackboard
	_blackboard, _invalidate_blackboard = _make_frozen_proxy(_blackboard_methods, __blackboard_data)

	local _context_methods = {
		blackboard = _blackboard,
		state = _state_memory,
	}

	local _queries = __config.query_names
	for index = 1, #_queries do
		local name = _queries[index]
		local raw_fn = __raw["q_" .. name]
		_context_methods[name] = function(...)
			return raw_fn(...)
		end
	end

	local _actions = __config.action_names
	for index = 1, #_actions do
		local name = _actions[index]
		local raw_fn = __raw["a_" .. name]
		_context_methods[name] = function(...)
			_invalidate_bb()
			return raw_fn(...)
		end
	end

	local _context = _make_frozen_proxy(_context_methods, __data)

	local _status = _leaf(_context, __args)
	local _status_type = _type(_status)
	if _status_type ~= "string" then
		return nil, _status_type
	end
	return _status
end
`
)

func wrapLuaLeafSource(source []byte) []byte {
	wrapped := make([]byte, 0, len(luaWrappedLeafPrefix)+len(source)+len(luaWrappedLeafSuffix)+len(luaHostBridgeTrampoline))
	wrapped = append(wrapped, luaWrappedLeafPrefix...)
	wrapped = append(wrapped, source...)
	wrapped = append(wrapped, luaWrappedLeafSuffix...)
	wrapped = append(wrapped, luaHostBridgeTrampoline...)
	return wrapped
}

// LuaSessionHooks lets a host initialize per-invocation session state and react
// to transactional commit or rollback after a Lua leaf finishes.
type LuaSessionHooks[B, E any] struct {
	// OnBegin runs once before the Lua chunk executes.
	OnBegin func(session *LuaSession[B, E])
	// OnCommit runs when the leaf returns a valid status ("running", "success",
	// or "failure") after staged blackboard and script memory are committed.
	OnCommit func(session *LuaSession[B, E], status Status)
	// OnRollback runs when the leaf faults and all staged changes are discarded.
	OnRollback func(session *LuaSession[B, E])
}

// LuaSession holds the transactional staging state for one Lua leaf invocation.
type LuaSession[B, E any] struct {
	stagedBlackboard *B
	env              E
	tickNumber       int64
	blackboardDirty  bool
	customData       any
	stagedIntents    []func(env E)
}

// Blackboard returns a pointer to the staged copy of the host blackboard struct B.
// Call MarkBlackboardDirty after mutating fields on it so changes commit when
// the Lua leaf returns cleanly (and roll back automatically on fault).
func (session *LuaSession[B, E]) Blackboard() *B {
	return session.stagedBlackboard
}

// MarkBlackboardDirty marks the staged host blackboard struct as modified so
// it will be committed back to the live Blackboard upon clean return.
func (session *LuaSession[B, E]) MarkBlackboardDirty() {
	session.blackboardDirty = true
}

// Env returns the per-tick host environment passed in Tick.Env.
func (session *LuaSession[B, E]) Env() E {
	return session.env
}

// TickNumber returns the current authoritative tick number from Tick.Number.
func (session *LuaSession[B, E]) TickNumber() int64 {
	return session.tickNumber
}

// Data returns optional host-defined per-invocation state attached via SetData.
func (session *LuaSession[B, E]) Data() any {
	return session.customData
}

// SetData attaches host-defined per-invocation state (such as a lazy perception
// snapshot or domain intent buffer) to this session.
func (session *LuaSession[B, E]) SetData(data any) {
	session.customData = data
}

// StageIntent buffers a side-effect callback against E. Staged intents run in
// order only when the Lua leaf returns Running or Success; they are discarded
// on Failure or any fault.
func (session *LuaSession[B, E]) StageIntent(apply func(env E)) {
	if apply == nil {
		return
	}
	session.stagedIntents = append(session.stagedIntents, apply)
}

func (session *LuaSession[B, E]) commitIntents() {
	for _, apply := range session.stagedIntents {
		apply(session.env)
	}
}

type luaFieldBinding[B, E any] struct {
	doc     LuaFieldDoc
	resolve func(session *LuaSession[B, E]) luascript.Value
	probe   luascript.Value
}

type luaQueryBinding[B, E any] struct {
	doc   LuaFunctionDoc
	fn    func(session *LuaSession[B, E], call *luascript.HostCall) (luascript.Value, error)
	probe luascript.Value
}

type luaActionBinding[B, E any] struct {
	doc   LuaActionDoc
	fn    func(session *LuaSession[B, E], call *luascript.HostCall) (luascript.Value, error)
	probe luascript.Value
}

type luaBlackboardMethodBinding[B, E any] struct {
	doc     LuaFunctionDoc
	mutates bool
	fn      func(session *LuaSession[B, E], call *luascript.HostCall) (luascript.Value, error)
	probe   luascript.Value
}

// LuaBridge configures how host state B, host environment E, custom memory
// types, queries, and actions are projected into sandboxed Lua leaves.
type LuaBridge[B, E any] struct {
	hostSchema             *hostBlackboardSchema[B]
	memoryPolicy           MemoryPolicy
	maxSharedKeys          int
	maxStateKeys           int
	hostCallExecutionUnits uint64
	sessionHooks           LuaSessionHooks[B, E]

	contextFields     map[string]luaFieldBinding[B, E]
	blackboardFields  map[string]luaFieldBinding[B, E]
	queries           map[string]luaQueryBinding[B, E]
	actions           map[string]luaActionBinding[B, E]
	blackboardMethods map[string]luaBlackboardMethodBinding[B, E]
	customMemoryTypes map[MemoryValueType]MemoryTypeCodec[B, E]

	contextHandleType    *luascript.HandleType
	blackboardHandleType *luascript.HandleType
}

// NewLuaBridge constructs a LuaBridge for host blackboard B and environment E,
// compiling B's `bt:"..."` struct tags once for fast lazy Lua projection.
func NewLuaBridge[B, E any]() (*LuaBridge[B, E], error) {
	hostSchema, err := compileHostBlackboardSchema[B]()
	if err != nil {
		return nil, err
	}
	bridge := &LuaBridge[B, E]{
		hostSchema:             hostSchema,
		memoryPolicy:           MemoryPolicyStrict,
		maxSharedKeys:          MaxSharedBlackboardKeysPerTree,
		maxStateKeys:           MaxLuaStateKeysPerLeaf,
		hostCallExecutionUnits: DefaultLuaHostCallExecutionUnits,
		contextFields:          make(map[string]luaFieldBinding[B, E]),
		blackboardFields:       make(map[string]luaFieldBinding[B, E]),
		queries:                make(map[string]luaQueryBinding[B, E]),
		actions:                make(map[string]luaActionBinding[B, E]),
		blackboardMethods:      make(map[string]luaBlackboardMethodBinding[B, E]),
		customMemoryTypes:      make(map[MemoryValueType]MemoryTypeCodec[B, E]),
	}
	contextHandleType, err := luascript.NewHandleType("BehaviorContext", luascript.HandleTypeOptions{
		Index: func(call *luascript.HostCall, field string) (luascript.Value, error) {
			invocation, ok := call.Receiver().(*luaInvocation[B, E])
			if !ok {
				return luascript.Nil(), fmt.Errorf("bt: BehaviorContext received %T receiver", call.Receiver())
			}
			return invocation.contextField(field), nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("bt: creating context handle type: %w", err)
	}
	blackboardHandleType, err := luascript.NewHandleType("BehaviorBlackboard", luascript.HandleTypeOptions{
		Index: func(call *luascript.HostCall, field string) (luascript.Value, error) {
			invocation, ok := call.Receiver().(*luaInvocation[B, E])
			if !ok {
				return luascript.Nil(), fmt.Errorf("bt: BehaviorBlackboard received %T receiver", call.Receiver())
			}
			return invocation.blackboardField(field), nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("bt: creating blackboard handle type: %w", err)
	}
	bridge.contextHandleType = contextHandleType
	bridge.blackboardHandleType = blackboardHandleType
	return bridge, nil
}

// MustNewLuaBridge calls NewLuaBridge and panics on error.
func MustNewLuaBridge[B, E any]() *LuaBridge[B, E] {
	bridge, err := NewLuaBridge[B, E]()
	if err != nil {
		panic(err.Error())
	}
	return bridge
}

// WithMemoryPolicy sets the script memory policy (default MemoryPolicyStrict).
func (bridge *LuaBridge[B, E]) WithMemoryPolicy(policy MemoryPolicy) *LuaBridge[B, E] {
	bridge.memoryPolicy = policy
	return bridge
}

// WithMaxSharedKeys sets the maximum number of shared blackboard keys per tree.
func (bridge *LuaBridge[B, E]) WithMaxSharedKeys(maxKeys int) *LuaBridge[B, E] {
	if maxKeys > 0 {
		bridge.maxSharedKeys = maxKeys
	}
	return bridge
}

// WithMaxStateKeys sets the maximum number of per-node state keys per Lua leaf.
func (bridge *LuaBridge[B, E]) WithMaxStateKeys(maxKeys int) *LuaBridge[B, E] {
	if maxKeys > 0 {
		bridge.maxStateKeys = maxKeys
	}
	return bridge
}

// WithHostCallExecutionUnits sets the execution unit cost charged per host call.
func (bridge *LuaBridge[B, E]) WithHostCallExecutionUnits(units uint64) *LuaBridge[B, E] {
	bridge.hostCallExecutionUnits = units
	return bridge
}

// WithSessionHooks registers optional lifecycle callbacks around each Lua leaf call.
func (bridge *LuaBridge[B, E]) WithSessionHooks(hooks LuaSessionHooks[B, E]) *LuaBridge[B, E] {
	bridge.sessionHooks = hooks
	return bridge
}

// RegisterMemoryType registers a custom domain-specific MemoryTypeCodec (for
// example, an opaque live entity reference type).
func (bridge *LuaBridge[B, E]) RegisterMemoryType(codec MemoryTypeCodec[B, E]) error {
	if codec == nil {
		return fmt.Errorf("bt: memory type codec must not be nil")
	}
	valueType := codec.Type()
	if valueType == "" {
		return fmt.Errorf("bt: memory type codec name must not be empty")
	}
	if valueType.IsBuiltin() {
		return fmt.Errorf("bt: memory type %q collides with a built-in type", valueType)
	}
	if _, exists := bridge.customMemoryTypes[valueType]; exists {
		return fmt.Errorf("bt: memory type %q is already registered", valueType)
	}
	bridge.customMemoryTypes[valueType] = codec
	return nil
}

// Field registers a lazily resolved read-only field on ctx.<name>.
func (bridge *LuaBridge[B, E]) Field(
	name string,
	doc LuaFieldDoc,
	probe luascript.Value,
	resolve func(session *LuaSession[B, E]) luascript.Value,
) *LuaBridge[B, E] {
	if name == "" || resolve == nil {
		panic("bt: LuaBridge.Field requires non-empty name and non-nil resolver")
	}
	if name == "tick" || name == "blackboard" || name == "state" || name == luaHandleFieldNamesKey {
		panic(fmt.Sprintf("bt: LuaBridge.Field name %q is reserved", name))
	}
	bridge.contextFields[name] = luaFieldBinding[B, E]{
		doc:     doc,
		resolve: resolve,
		probe:   probe,
	}
	return bridge
}

// BlackboardField registers a lazily resolved computed read-only field on
// ctx.blackboard.<name>.
func (bridge *LuaBridge[B, E]) BlackboardField(
	name string,
	doc LuaFieldDoc,
	probe luascript.Value,
	resolve func(session *LuaSession[B, E]) luascript.Value,
) *LuaBridge[B, E] {
	if name == "" || resolve == nil {
		panic("bt: LuaBridge.BlackboardField requires non-empty name and non-nil resolver")
	}
	if _, reserved := reservedBlackboardFieldNames[name]; reserved {
		panic(fmt.Sprintf("bt: LuaBridge.BlackboardField name %q is reserved", name))
	}
	bridge.blackboardFields[name] = luaFieldBinding[B, E]{
		doc:     doc,
		resolve: resolve,
		probe:   probe,
	}
	return bridge
}

// Query registers a charged, read-only host function on ctx.<name>(...).
func (bridge *LuaBridge[B, E]) Query(
	name string,
	doc LuaFunctionDoc,
	probeResult luascript.Value,
	fn func(session *LuaSession[B, E], call *luascript.HostCall) (luascript.Value, error),
) *LuaBridge[B, E] {
	if name == "" || fn == nil {
		panic("bt: LuaBridge.Query requires non-empty name and non-nil function")
	}
	if name == "blackboard" || name == "state" || name == "tick" {
		panic(fmt.Sprintf("bt: LuaBridge.Query name %q is reserved", name))
	}
	bridge.queries[name] = luaQueryBinding[B, E]{
		doc:   doc,
		fn:    fn,
		probe: probeResult,
	}
	return bridge
}

// Action registers a charged, mutating host action on ctx.<name>(...). Calling
// an action invalidates the Lua-side blackboard memo cache so subsequent reads
// of ctx.blackboard.<field> reflect staged updates immediately.
func (bridge *LuaBridge[B, E]) Action(
	name string,
	doc LuaActionDoc,
	probeResult luascript.Value,
	fn func(session *LuaSession[B, E], call *luascript.HostCall) (luascript.Value, error),
) *LuaBridge[B, E] {
	if name == "" || fn == nil {
		panic("bt: LuaBridge.Action requires non-empty name and non-nil function")
	}
	if name == "blackboard" || name == "state" || name == "tick" {
		panic(fmt.Sprintf("bt: LuaBridge.Action name %q is reserved", name))
	}
	bridge.actions[name] = luaActionBinding[B, E]{
		doc:   doc,
		fn:    fn,
		probe: probeResult,
	}
	return bridge
}

// BlackboardMethod registers a custom charged method on ctx.blackboard.<name>(...).
// When mutates is true, invoking it invalidates the Lua-side blackboard memo cache.
func (bridge *LuaBridge[B, E]) BlackboardMethod(
	name string,
	mutates bool,
	doc LuaFunctionDoc,
	probeResult luascript.Value,
	fn func(session *LuaSession[B, E], call *luascript.HostCall) (luascript.Value, error),
) *LuaBridge[B, E] {
	if name == "" || fn == nil {
		panic("bt: LuaBridge.BlackboardMethod requires non-empty name and non-nil function")
	}
	if _, reserved := reservedBlackboardFieldNames[name]; reserved {
		panic(fmt.Sprintf("bt: LuaBridge.BlackboardMethod name %q is reserved", name))
	}
	bridge.blackboardMethods[name] = luaBlackboardMethodBinding[B, E]{
		doc:     doc,
		mutates: mutates,
		fn:      fn,
		probe:   probeResult,
	}
	return bridge
}

func (bridge *LuaBridge[B, E]) hasHostBlackboardFields() bool {
	return len(bridge.hostSchema.orderedNames) > 0 || len(bridge.blackboardFields) > 0
}

func (bridge *LuaBridge[B, E]) memoryTypeSpecs() map[MemoryValueType]memoryTypeSpec {
	if len(bridge.customMemoryTypes) == 0 {
		return nil
	}
	specs := make(map[MemoryValueType]memoryTypeSpec, len(bridge.customMemoryTypes))
	for valueType, codec := range bridge.customMemoryTypes {
		specs[valueType] = memoryTypeSpec{
			valueType:           valueType,
			allowsStaticDefault: codec.AllowsStaticDefault(),
			description:         codec.Description(),
			validateDefault:     codec.ValidateDefault,
		}
	}
	return specs
}

func (bridge *LuaBridge[B, E]) orderedCustomMemoryTypes() []MemoryValueType {
	types := make([]MemoryValueType, 0, len(bridge.customMemoryTypes))
	for valueType := range bridge.customMemoryTypes {
		types = append(types, valueType)
	}
	slices.Sort(types)
	return types
}

func (bridge *LuaBridge[B, E]) orderedContextFieldNames() []string {
	return sortedKeys(bridge.contextFields)
}

func (bridge *LuaBridge[B, E]) allContextDataFieldNames() []string {
	names := make([]string, 0, 1+len(bridge.contextFields))
	names = append(names, "tick")
	for name := range bridge.contextFields {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (bridge *LuaBridge[B, E]) allBlackboardDataFieldNames() []string {
	seen := make(map[string]struct{}, len(bridge.hostSchema.orderedNames)+len(bridge.blackboardFields))
	names := make([]string, 0, len(bridge.hostSchema.orderedNames)+len(bridge.blackboardFields))
	for _, name := range bridge.hostSchema.orderedNames {
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for name := range bridge.blackboardFields {
		if _, exists := seen[name]; !exists {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (bridge *LuaBridge[B, E]) blackboardFieldDocs() []LuaFieldDoc {
	names := bridge.allBlackboardDataFieldNames()
	if len(names) == 0 {
		return nil
	}
	docs := make([]LuaFieldDoc, 0, len(names))
	for _, name := range names {
		if computed, isComputed := bridge.blackboardFields[name]; isComputed {
			doc := computed.doc
			if doc.Name == "" {
				doc.Name = name
			}
			doc.Readonly = true
			docs = append(docs, doc)
			continue
		}
		if hostField, isHost := bridge.hostSchema.fields[name]; isHost {
			docs = append(docs, LuaFieldDoc{
				Name:     hostField.name,
				Type:     hostField.typeName,
				Readonly: hostField.readonly,
			})
		}
	}
	return docs
}

func (bridge *LuaBridge[B, E]) queryDocs() []LuaFunctionDoc {
	names := sortedKeys(bridge.queries)
	docs := make([]LuaFunctionDoc, 0, len(names)+len(bridge.blackboardMethods))
	for _, name := range names {
		doc := bridge.queries[name].doc
		if doc.Name == "" {
			doc.Name = name
		}
		docs = append(docs, doc)
	}
	for _, name := range sortedKeys(bridge.blackboardMethods) {
		doc := bridge.blackboardMethods[name].doc
		if doc.Name == "" {
			doc.Name = "blackboard." + name
		}
		docs = append(docs, doc)
	}
	return docs
}

func (bridge *LuaBridge[B, E]) actionDocs() []LuaActionDoc {
	names := sortedKeys(bridge.actions)
	if len(names) == 0 {
		return nil
	}
	docs := make([]LuaActionDoc, 0, len(names))
	for _, name := range names {
		doc := bridge.actions[name].doc
		if doc.Name == "" {
			doc.Name = name
		}
		docs = append(docs, doc)
	}
	return docs
}

func (bridge *LuaBridge[B, E]) buildTrampolineConfig() luascript.Value {
	queryNames := sortedKeys(bridge.queries)
	actionNames := sortedKeys(bridge.actions)
	var bbMethods, bbMutators []string
	for _, name := range sortedKeys(bridge.blackboardMethods) {
		if bridge.blackboardMethods[name].mutates {
			bbMutators = append(bbMutators, name)
		} else {
			bbMethods = append(bbMethods, name)
		}
	}
	return luascript.FrozenTable(map[string]luascript.Value{
		"has_host_fields":          luascript.Bool(bridge.hasHostBlackboardFields()),
		"has_writable_host_fields": luascript.Bool(bridge.hostSchema.hasWritable),
		"query_names":              luaFrozenStringList(queryNames),
		"action_names":             luaFrozenStringList(actionNames),
		"bb_method_names":          luaFrozenStringList(bbMethods),
		"bb_mutator_names":         luaFrozenStringList(bbMutators),
	})
}

func luaFrozenStringList(names []string) luascript.Value {
	values := make([]luascript.Value, len(names))
	for index, name := range names {
		values[index] = luascript.String(name)
	}
	return luascript.FrozenList(values)
}

type luaInvocation[B, E any] struct {
	bridge           *LuaBridge[B, E]
	session          *LuaSession[B, E]
	contextFieldList luascript.Value
	bbFieldList      luascript.Value
	contextCache     map[string]luascript.Value
}

func (invocation *luaInvocation[B, E]) contextField(name string) luascript.Value {
	if name == luaHandleFieldNamesKey {
		return invocation.contextFieldList
	}
	if cached, ok := invocation.contextCache[name]; ok {
		return cached
	}
	var resolved luascript.Value
	if name == "tick" {
		resolved = luascript.Int(invocation.session.tickNumber)
	} else if binding, exists := invocation.bridge.contextFields[name]; exists {
		resolved = binding.resolve(invocation.session)
	} else {
		return luascript.Nil()
	}
	if invocation.contextCache == nil {
		invocation.contextCache = make(map[string]luascript.Value, 8)
	}
	invocation.contextCache[name] = resolved
	return resolved
}

// blackboardField reads live staged fields from session.stagedBlackboard (or
// computed BlackboardField resolvers) so cache invalidation after a mutation
// immediately serves updated values.
func (invocation *luaInvocation[B, E]) blackboardField(name string) luascript.Value {
	if name == luaHandleFieldNamesKey {
		return invocation.bbFieldList
	}
	if computed, isComputed := invocation.bridge.blackboardFields[name]; isComputed {
		return computed.resolve(invocation.session)
	}
	if hostField, isHost := invocation.bridge.hostSchema.fields[name]; isHost {
		return hostField.read(invocation.session.stagedBlackboard)
	}
	return luascript.Nil()
}

func (invocation *luaInvocation[B, E]) buildBlackboardSnapshot() luascript.Value {
	names := invocation.bridge.allBlackboardDataFieldNames()
	fields := make(map[string]luascript.Value, len(names))
	for _, name := range names {
		fields[name] = invocation.blackboardField(name)
	}
	return luascript.FrozenTable(fields)
}

func (bridge *LuaBridge[B, E]) buildProbeContext(
	stateSchema *compiledMemorySchema,
) (luascript.Value, luascript.Value, luascript.Value, luascript.Value) {
	probeDataMap := map[string]luascript.Value{
		"tick": luascript.Int(0),
	}
	for _, name := range bridge.orderedContextFieldNames() {
		probeDataMap[name] = bridge.contextFields[name].probe
	}
	probeDataMap[luaHandleFieldNamesKey] = luaFrozenStringList(bridge.allContextDataFieldNames())

	probeBlackboardData := luascript.Nil()
	probeBBSnapshotMap := map[string]luascript.Value{}
	if bridge.hasHostBlackboardFields() {
		for _, name := range bridge.allBlackboardDataFieldNames() {
			if computed, isComputed := bridge.blackboardFields[name]; isComputed {
				probeBBSnapshotMap[name] = computed.probe
				continue
			}
			if hostField, isHost := bridge.hostSchema.fields[name]; isHost {
				probeBBSnapshotMap[name] = hostField.probe
			}
		}
		probeBBTableMap := make(map[string]luascript.Value, len(probeBBSnapshotMap)+1)
		maps.Copy(probeBBTableMap, probeBBSnapshotMap)
		probeBBTableMap[luaHandleFieldNamesKey] = luaFrozenStringList(bridge.allBlackboardDataFieldNames())
		probeBlackboardData = luascript.FrozenTable(probeBBTableMap)
	}
	probeBBSnapshot := luascript.FrozenTable(probeBBSnapshotMap)

	chargeUnits := bridge.hostCallExecutionUnits
	noopBool := func(name string) luascript.Value {
		return luascript.Func(name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{luascript.Bool(false)}, nil
		})
	}
	probeState := newStagedMemoryScope(stateSchema, "<probe>", nil, bridge.memoryPolicy, bridge.maxStateKeys)
	probeMemoryGet := func(prefix string, scope *stagedMemoryScope) luascript.Value {
		return luascript.Func(prefix+".get", func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			key, err := call.ArgString(0)
			if err != nil || scope == nil {
				return []luascript.Value{luascript.Nil()}, nil
			}
			value, present, readErr := scope.read(key)
			if readErr != nil || !present {
				return []luascript.Value{luascript.Nil()}, nil
			}
			return []luascript.Value{builtinMemoryValueToLua(value)}, nil
		})
	}

	rawCallbacks := map[string]luascript.Value{
		"charge_host_call": luascript.Func("charge_host_call", func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return nil, nil
		}),
		"shared_get":   probeMemoryGet("blackboard.custom", nil),
		"shared_set":   noopBool("blackboard.custom.set"),
		"shared_clear": noopBool("blackboard.custom.clear"),
		"state_get":    probeMemoryGet("state", probeState),
		"state_set":    noopBool("state.set"),
		"state_clear":  noopBool("state.clear"),
	}
	if bridge.hasHostBlackboardFields() {
		rawCallbacks["host_bb_read"] = luascript.Func("blackboard.read", func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeBBSnapshot}, nil
		})
		if bridge.hostSchema.hasWritable {
			rawCallbacks["host_bb_set"] = noopBool("blackboard.set")
		}
	}
	for _, name := range sortedKeys(bridge.queries) {
		probeReturn := bridge.queries[name].probe
		rawCallbacks["q_"+name] = luascript.Func(name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeReturn}, nil
		})
	}
	for _, name := range sortedKeys(bridge.actions) {
		probeReturn := bridge.actions[name].probe
		rawCallbacks["a_"+name] = luascript.Func(name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeReturn}, nil
		})
	}
	for _, name := range sortedKeys(bridge.blackboardMethods) {
		probeReturn := bridge.blackboardMethods[name].probe
		rawCallbacks["bm_"+name] = luascript.Func("blackboard."+name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeReturn}, nil
		})
	}

	return luascript.FrozenTable(probeDataMap), probeBlackboardData, bridge.buildTrampolineConfig(), luascript.FrozenTable(rawCallbacks)
}

func builtinMemoryValueToLua(value MemoryValue) luascript.Value {
	switch value.Type {
	case MemoryValueTypeBool:
		return luascript.Bool(value.BoolValue)
	case MemoryValueTypeInt32, MemoryValueTypeInt64:
		return luascript.Int(value.Int64Value)
	case MemoryValueTypeFloat64:
		return luascript.Float(value.Float64Value)
	case MemoryValueTypeString:
		return luascript.String(value.StringValue)
	default:
		return luascript.Nil()
	}
}

func (node *luaLeafNode[B, E]) executeInVM(
	instance *luascript.VM,
	tick *Tick[B, E],
	maxHostCalls int,
	trampolineConfig luascript.Value,
	argsValue luascript.Value,
	contextFieldList luascript.Value,
	bbFieldList luascript.Value,
) (Status, luascript.Usage, LuaFaultReason, string) {
	bridge := node.leaf.bridge
	blackboard := tick.Blackboard

	var stagedData B
	var customCommit func(destination *B)
	if bridge.hostSchema.customStager {
		if stager, ok := any(&blackboard.Data).(Stager[B]); ok {
			stagedData, customCommit = stager.Stage()
		} else if stager, ok := any(blackboard.Data).(Stager[B]); ok {
			stagedData, customCommit = stager.Stage()
		} else {
			stagedData = blackboard.Data
		}
	} else {
		stagedData = blackboard.Data
	}

	session := &LuaSession[B, E]{
		stagedBlackboard: &stagedData,
		env:              tick.Env,
		tickNumber:       tick.Number,
	}
	if bridge.sessionHooks.OnBegin != nil {
		bridge.sessionHooks.OnBegin(session)
	}

	invocation := &luaInvocation[B, E]{
		bridge:           bridge,
		session:          session,
		contextFieldList: contextFieldList,
		bbFieldList:      bbFieldList,
	}

	treeReplaced := blackboard.shared != nil &&
		(blackboard.shared.schema != nil || blackboard.shared.treeIdentity != "") &&
		(blackboard.shared.schema != node.treeSharedSchema || blackboard.shared.treeIdentity != node.source)

	var committedShared *MemoryScope
	var committedNodeState *MemoryScope
	if !treeReplaced {
		committedShared = blackboard.shared
		if blackboard.nodeState != nil {
			committedNodeState = blackboard.nodeState[node.nodePath]
		}
	}
	stagedShared := newStagedMemoryScope(node.treeSharedSchema, node.source, committedShared, bridge.memoryPolicy, bridge.maxSharedKeys)
	stagedState := newStagedMemoryScope(node.leaf.stateSchema, node.source, committedNodeState, bridge.memoryPolicy, bridge.maxStateKeys)

	hostCalls := 0
	var fatalFaultReason LuaFaultReason
	var fatalFaultDetail string
	recordFatalFault := func(reason LuaFaultReason, detail string) {
		if fatalFaultReason == "" {
			fatalFaultReason = reason
			fatalFaultDetail = detail
		}
	}
	accountHostCall := func(call *luascript.HostCall) error {
		if hostCalls >= maxHostCalls {
			recordFatalFault(LuaFaultHostCallLimitExceeded, errLuaHostCallLimitExceeded.Error())
			return errLuaHostCallLimitExceeded
		}
		hostCalls++
		if bridge.hostCallExecutionUnits > 0 {
			call.ChargeExecution(bridge.hostCallExecutionUnits)
		}
		return nil
	}

	makeMemoryCallbacks := func(prefix string, scope *stagedMemoryScope) (luascript.Value, luascript.Value, luascript.Value) {
		getCallback := luascript.Func(prefix+".get", func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			key, argErr := call.ArgString(0)
			if argErr != nil {
				return nil, fmt.Errorf("%s.get: expected string key", prefix)
			}
			value, present, readErr := scope.read(key)
			if readErr != nil {
				return nil, fmt.Errorf("%s.get: %w", prefix, readErr)
			}
			if !present {
				return []luascript.Value{luascript.Nil()}, nil
			}
			if value.Type.IsBuiltin() {
				return []luascript.Value{builtinMemoryValueToLua(value)}, nil
			}
			if codec, isCustom := bridge.customMemoryTypes[value.Type]; isCustom {
				luaVal, valid := codec.ToLua(session, value)
				if !valid {
					return []luascript.Value{luascript.Nil()}, nil
				}
				return []luascript.Value{luaVal}, nil
			}
			return []luascript.Value{luascript.Nil()}, nil
		})

		setCallback := luascript.Func(prefix+".set", func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			key, argErr := call.ArgString(0)
			if argErr != nil {
				return []luascript.Value{luascript.Bool(false)}, nil
			}
			declaration, declared := scope.declaration(key)
			rawValue := call.Arg(1)
			if rawValue.IsNil() {
				return []luascript.Value{luascript.Bool(scope.clearKey(key))}, nil
			}
			if !declared {
				if scope.policy != MemoryPolicyBoundedDynamic {
					return []luascript.Value{luascript.Bool(false)}, nil
				}
				dynamicVal, ok := decodeDynamicLuaMemoryValue(rawValue)
				if !ok {
					return []luascript.Value{luascript.Bool(false)}, nil
				}
				return []luascript.Value{luascript.Bool(scope.write(key, dynamicVal))}, nil
			}
			encoded, ok := bridge.decodeDeclaredLuaMemoryValue(session, declaration.Type, rawValue)
			if !ok {
				return []luascript.Value{luascript.Bool(false)}, nil
			}
			return []luascript.Value{luascript.Bool(scope.write(key, encoded))}, nil
		})

		clearCallback := luascript.Func(prefix+".clear", func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			key, argErr := call.ArgString(0)
			if argErr != nil {
				return []luascript.Value{luascript.Bool(false)}, nil
			}
			return []luascript.Value{luascript.Bool(scope.clearKey(key))}, nil
		})
		return getCallback, setCallback, clearCallback
	}

	sharedGet, sharedSet, sharedClear := makeMemoryCallbacks("blackboard.custom", stagedShared)
	stateGet, stateSet, stateClear := makeMemoryCallbacks("state", stagedState)

	rawCallbacks := map[string]luascript.Value{
		"charge_host_call": luascript.Func("charge_host_call", func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			return nil, nil
		}),
		"shared_get":   sharedGet,
		"shared_set":   sharedSet,
		"shared_clear": sharedClear,
		"state_get":    stateGet,
		"state_set":    stateSet,
		"state_clear":  stateClear,
	}

	if bridge.hasHostBlackboardFields() {
		rawCallbacks["host_bb_read"] = luascript.Func("blackboard.read", func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			return []luascript.Value{invocation.buildBlackboardSnapshot()}, nil
		})
		if bridge.hostSchema.hasWritable {
			rawCallbacks["host_bb_set"] = luascript.Func("blackboard.set", func(call *luascript.HostCall) ([]luascript.Value, error) {
				if err := accountHostCall(call); err != nil {
					return nil, err
				}
				fieldName, argErr := call.ArgString(0)
				if argErr != nil {
					return []luascript.Value{luascript.Bool(false)}, nil
				}
				hostField, exists := bridge.hostSchema.fields[fieldName]
				if !exists || hostField.readonly || hostField.write == nil {
					return []luascript.Value{luascript.Bool(false)}, nil
				}
				if !hostField.write(session.stagedBlackboard, call.Arg(1)) {
					return []luascript.Value{luascript.Bool(false)}, nil
				}
				session.blackboardDirty = true
				return []luascript.Value{luascript.Bool(true)}, nil
			})
		}
	}

	for _, name := range sortedKeys(bridge.queries) {
		queryFn := bridge.queries[name].fn
		rawCallbacks["q_"+name] = luascript.Func(name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			value, err := queryFn(session, call)
			if err != nil {
				return nil, err
			}
			return []luascript.Value{value}, nil
		})
	}
	for _, name := range sortedKeys(bridge.actions) {
		actionFn := bridge.actions[name].fn
		rawCallbacks["a_"+name] = luascript.Func(name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			value, err := actionFn(session, call)
			if err != nil {
				return nil, err
			}
			return []luascript.Value{value}, nil
		})
	}
	for _, name := range sortedKeys(bridge.blackboardMethods) {
		methodFn := bridge.blackboardMethods[name].fn
		rawCallbacks["bm_"+name] = luascript.Func("blackboard."+name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			if err := accountHostCall(call); err != nil {
				return nil, err
			}
			value, err := methodFn(session, call)
			if err != nil {
				return nil, err
			}
			return []luascript.Value{value}, nil
		})
	}

	bbHandle := luascript.Nil()
	if bridge.hasHostBlackboardFields() {
		bbHandle = instance.NewHandle(bridge.blackboardHandleType, invocation)
	}

	rollback := func() {
		if bridge.sessionHooks.OnRollback != nil {
			bridge.sessionHooks.OnRollback(session)
		}
	}

	result, callErr := instance.Call(
		node.leaf.chunk,
		luascript.CallOptions{},
		instance.NewHandle(bridge.contextHandleType, invocation),
		bbHandle,
		trampolineConfig,
		luascript.FrozenTable(rawCallbacks),
		argsValue,
		luascript.Bool(false),
	)
	if callErr != nil {
		rollback()
		reason := classifyLuaError(callErr)
		detail := callErr.Error()
		if fatalFaultReason != "" && reason == LuaFaultRuntimeError {
			reason = fatalFaultReason
			detail = fatalFaultDetail
		}
		return Failure, result.Usage, reason, detail
	}
	if fatalFaultReason != "" {
		rollback()
		return Failure, result.Usage, fatalFaultReason, fatalFaultDetail
	}

	returned := result.First()
	statusText, isString := returned.AsString()
	if !isString {
		rollback()
		gotKind := returned.Kind().String()
		if len(result.Values) > 1 {
			if reportedKind, ok := result.Values[1].AsString(); ok && reportedKind != "" {
				if after, hasPrefix := strings.CutPrefix(reportedKind, "not_callable:"); hasPrefix {
					return Failure, result.Usage, LuaFaultNotCallable, fmt.Sprintf("not callable (got %s)", after)
				}
				gotKind = reportedKind
			}
		}
		return Failure, result.Usage, LuaFaultInvalidStatus, fmt.Sprintf("expected status string, got %s", gotKind)
	}

	status, validStatus := ParseStatus(statusText)
	if !validStatus {
		rollback()
		return Failure, result.Usage, LuaFaultInvalidStatus, fmt.Sprintf("invalid status %q", statusText)
	}

	if session.blackboardDirty {
		if customCommit != nil {
			customCommit(&blackboard.Data)
		} else {
			blackboard.Data = stagedData
		}
	}
	if treeReplaced {
		blackboard.shared = nil
		blackboard.nodeState = nil
	}
	if (node.treeSharedSchema != nil && len(node.treeSharedSchema.orderedKeys) > 0) || stagedShared.dirty || treeReplaced {
		blackboard.shared = stagedShared.commit()
	}
	if (node.leaf.stateSchema != nil && len(node.leaf.stateSchema.orderedKeys) > 0) || stagedState.dirty || committedNodeState != nil {
		if blackboard.nodeState == nil {
			blackboard.nodeState = make(map[string]*MemoryScope)
		}
		blackboard.nodeState[node.nodePath] = stagedState.commit()
	}

	if status == Running || status == Success {
		session.commitIntents()
	}
	if bridge.sessionHooks.OnCommit != nil {
		bridge.sessionHooks.OnCommit(session, status)
	}
	return status, result.Usage, "", ""
}

func (bridge *LuaBridge[B, E]) decodeDeclaredLuaMemoryValue(
	session *LuaSession[B, E],
	declaredType MemoryValueType,
	rawValue luascript.Value,
) (MemoryValue, bool) {
	switch declaredType {
	case MemoryValueTypeBool:
		boolValue, ok := rawValue.AsBool()
		if !ok {
			return MemoryValue{}, false
		}
		return MemoryValue{Type: MemoryValueTypeBool, BoolValue: boolValue}, true
	case MemoryValueTypeInt32:
		intValue, ok := rawValue.AsInt()
		if !ok || intValue < math.MinInt32 || intValue > math.MaxInt32 {
			return MemoryValue{}, false
		}
		return MemoryValue{Type: MemoryValueTypeInt32, Int64Value: intValue}, true
	case MemoryValueTypeInt64:
		intValue, ok := rawValue.AsInt()
		if !ok {
			return MemoryValue{}, false
		}
		return MemoryValue{Type: MemoryValueTypeInt64, Int64Value: intValue}, true
	case MemoryValueTypeFloat64:
		floatValue, ok := rawValue.AsFloat()
		if !ok || math.IsNaN(floatValue) || math.IsInf(floatValue, 0) {
			return MemoryValue{}, false
		}
		return MemoryValue{Type: MemoryValueTypeFloat64, Float64Value: floatValue}, true
	case MemoryValueTypeString:
		stringValue, ok := rawValue.AsString()
		if !ok || validateMemoryString(stringValue, MaxMemoryStringBytes) != nil {
			return MemoryValue{}, false
		}
		return MemoryValue{Type: MemoryValueTypeString, StringValue: stringValue}, true
	default:
		if codec, isCustom := bridge.customMemoryTypes[declaredType]; isCustom {
			return codec.FromLua(session, rawValue)
		}
		return MemoryValue{}, false
	}
}

func decodeDynamicLuaMemoryValue(rawValue luascript.Value) (MemoryValue, bool) {
	switch rawValue.Kind() {
	case luascript.KindBool:
		boolValue, _ := rawValue.AsBool()
		return MemoryValue{Type: MemoryValueTypeBool, BoolValue: boolValue}, true
	case luascript.KindInt:
		intValue, _ := rawValue.AsInt()
		return MemoryValue{Type: MemoryValueTypeInt64, Int64Value: intValue}, true
	case luascript.KindFloat:
		floatValue, _ := rawValue.AsFloat()
		if math.IsNaN(floatValue) || math.IsInf(floatValue, 0) {
			return MemoryValue{}, false
		}
		return MemoryValue{Type: MemoryValueTypeFloat64, Float64Value: floatValue}, true
	case luascript.KindString:
		stringValue, _ := rawValue.AsString()
		if validateMemoryString(stringValue, MaxMemoryStringBytes) != nil {
			return MemoryValue{}, false
		}
		return MemoryValue{Type: MemoryValueTypeString, StringValue: stringValue}, true
	default:
		return MemoryValue{}, false
	}
}
