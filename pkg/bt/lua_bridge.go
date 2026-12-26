// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

var (
	luaNilResult   = []luascript.Value{luascript.Nil()}
	luaTrueResult  = []luascript.Value{luascript.Bool(true)}
	luaFalseResult = []luascript.Value{luascript.Bool(false)}
)

// HostCall provides 0-based argument inspection and explicit resource charging
// to Query, Action, and BlackboardMethod callbacks registered on a LuaBridge.
// A HostCall is valid only for the duration of the callback.
type HostCall struct {
	raw    *luascript.HostCall
	offset int
}

// Args returns a detached copy of all user-supplied arguments passed from Lua.
func (call *HostCall) Args() []luascript.Value {
	if call == nil || call.raw == nil {
		return nil
	}
	rawArgs := call.raw.Args()
	if len(rawArgs) <= call.offset {
		return nil
	}
	return slices.Clone(rawArgs[call.offset:])
}

// Arg returns the user-supplied argument at zero-based index, or Nil() if out of range.
func (call *HostCall) Arg(index int) luascript.Value {
	if call == nil || call.raw == nil || index < 0 {
		return luascript.Nil()
	}
	return call.raw.Arg(call.offset + index)
}

// TableArg returns a read-only zero-copy view over the Lua table at zero-based
// argument index, or a zero TableView and false if the argument is missing,
// not a Lua table, or the HostCall is no longer active.
func (call *HostCall) TableArg(index int) (luascript.TableView, bool) {
	if call == nil || call.raw == nil || index < 0 {
		return luascript.TableView{}, false
	}
	return call.raw.TableArg(call.offset + index)
}

// ArgInt extracts an integer argument at zero-based index.
func (call *HostCall) ArgInt(index int) (int64, error) {
	value := call.Arg(index)
	parsed, ok := value.AsInt()
	if !ok {
		return 0, fmt.Errorf("argument #%d: expected integer, got %s", index+1, value.Kind())
	}
	return parsed, nil
}

// ArgFloat extracts a numeric argument (widening integers) at zero-based index.
func (call *HostCall) ArgFloat(index int) (float64, error) {
	value := call.Arg(index)
	parsed, ok := value.AsFloat()
	if !ok {
		return 0, fmt.Errorf("argument #%d: expected number, got %s", index+1, value.Kind())
	}
	return parsed, nil
}

// ArgString extracts a string argument at zero-based index.
func (call *HostCall) ArgString(index int) (string, error) {
	value := call.Arg(index)
	parsed, ok := value.AsString()
	if !ok {
		return "", fmt.Errorf("argument #%d: expected string, got %s", index+1, value.Kind())
	}
	return parsed, nil
}

// ArgBool extracts a boolean argument at zero-based index.
func (call *HostCall) ArgBool(index int) (bool, error) {
	value := call.Arg(index)
	parsed, ok := value.AsBool()
	if !ok {
		return false, fmt.Errorf("argument #%d: expected boolean, got %s", index+1, value.Kind())
	}
	return parsed, nil
}

// ArgHandle extracts a KindHandle argument at zero-based index.
func (call *HostCall) ArgHandle(index int, expectedType string) (any, error) {
	value := call.Arg(index)
	handle, ok := value.AsHandle()
	if !ok {
		if expectedType != "" {
			return nil, fmt.Errorf("argument #%d: expected %s handle, got %s", index+1, expectedType, value.Kind())
		}
		return nil, fmt.Errorf("argument #%d: expected handle, got %s", index+1, value.Kind())
	}
	if expectedType != "" && handle.Type != expectedType {
		return nil, fmt.Errorf("argument #%d: expected %s handle, got %s handle", index+1, expectedType, handle.Type)
	}
	return handle.Value, nil
}

// ChargeExecution charges metered execution units for host-side work.
func (call *HostCall) ChargeExecution(units uint64) {
	if call == nil || call.raw == nil {
		return
	}
	call.raw.ChargeExecution(units)
}

// ChargeMemory charges metered guest memory bytes for host-side allocations.
func (call *HostCall) ChargeMemory(bytes uint64) {
	if call == nil || call.raw == nil {
		return
	}
	call.raw.ChargeMemory(bytes)
}

// Context returns the context.Context associated with the active VM call.
func (call *HostCall) Context() context.Context {
	if call == nil || call.raw == nil {
		return context.Background()
	}
	return call.raw.Context()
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
	vm                *luascript.VM
	stagedBlackboard  *B
	env               E
	tickNumber        int64
	blackboardDirty   bool
	cachedGroupsDirty bool
	customData        any
	intents           intentBuffer[E]
	eventArena        eventPayloadArena
	cachedGroups      []any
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

// NewHandle wraps value as a pooled KindHandle backed by the active VM's
// per-call handle pool. The returned handle is valid only for the duration of
// this leaf invocation.
func (session *LuaSession[B, E]) NewHandle(handleType *luascript.HandleType, value any) luascript.Value {
	if handleType == nil {
		return luascript.Nil()
	}
	if session != nil && session.vm != nil {
		return session.vm.NewHandle(handleType, value)
	}
	return handleType.New(value)
}

// Group returns the cached surface group for slot on session, calling resolve
// once per leaf invocation when the slot is still empty.
func (session *LuaSession[B, E]) Group[G any](slot int, resolve func(*LuaSession[B, E]) G) G {
	if session != nil && slot >= 0 && slot < len(session.cachedGroups) {
		if cached, ok := session.cachedGroups[slot].(G); ok {
			return cached
		}
		value := resolve(session)
		session.cachedGroups[slot] = value
		session.cachedGroupsDirty = true
		return value
	}
	return resolve(session)
}

// SessionGroup is the function form of LuaSession.Group.
func SessionGroup[B, E, G any](
	session *LuaSession[B, E],
	slot int,
	resolve func(*LuaSession[B, E]) G,
) G {
	return session.Group(slot, resolve)
}

// StageIntent buffers a side-effect callback against E. Staged intents run in
// order only when the Lua leaf returns Running or Success; they are discarded
// on Failure or any fault.
func (session *LuaSession[B, E]) StageIntent(apply func(env E)) {
	if session == nil || apply == nil {
		return
	}
	session.intents.stageFunc(apply)
}

func (session *LuaSession[B, E]) commitIntents() {
	session.intents.commit(session.env)
}

// reservedContextNames are the ctx member names the engine owns: the fields it
// projects itself plus emit, the action the engine-owned events channel owns.
// A host registering one of them would shadow engine behavior the generated
// definitions still document.
var reservedContextNames = map[string]struct{}{
	"tick":            {},
	"blackboard":      {},
	"state":           {},
	luaEmitActionName: {},
}

type luaFieldBinding[B, E any] struct {
	doc     LuaFieldDoc
	resolve func(session *LuaSession[B, E]) luascript.Value
	probe   luascript.Value
}

type luaQueryBinding[B, E any] struct {
	doc   LuaFunctionDoc
	fn    func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error)
	probe luascript.Value
}

type luaActionBinding[B, E any] struct {
	doc   LuaActionDoc
	fn    func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error)
	probe luascript.Value
}

type luaBlackboardMethodBinding[B, E any] struct {
	doc     LuaFunctionDoc
	mutates bool
	fn      func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error)
	probe   luascript.Value
}

func (binding luaBlackboardMethodBinding[B, E]) isSnapshotEligible() bool {
	return !binding.mutates && len(binding.doc.Parameters) == 0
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

	blackboardDescription string
	nextGroupSlot         int
}

// NewLuaBridge constructs a LuaBridge for host blackboard B and environment E,
// compiling B's `bt:"..."` struct tags once for fast lazy Lua projection.
func NewLuaBridge[B, E any]() (*LuaBridge[B, E], error) {
	hostSchema, err := compileHostBlackboardSchema[B]()
	if err != nil {
		return nil, err
	}
	return &LuaBridge[B, E]{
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
	}, nil
}

func nextMemberIndex(sortedNames []string, previousKey luascript.Value) (int, bool) {
	if previousKey.IsNil() {
		return 0, true
	}
	previousName, ok := previousKey.AsString()
	if !ok {
		return 0, false
	}
	index, found := slices.BinarySearch(sortedNames, previousName)
	if found {
		index++
	}
	return index, true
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

// WithBlackboardDescription documents ctx.blackboard in generated API metadata
// and editor definitions. It has no effect on evaluation.
func (bridge *LuaBridge[B, E]) WithBlackboardDescription(description string) *LuaBridge[B, E] {
	bridge.blackboardDescription = description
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

// AllocGroupSlot reserves a per-session cache slot for a generated surface
// group resolver on bridge.
func (bridge *LuaBridge[B, E]) AllocGroupSlot() int {
	if bridge == nil {
		return -1
	}
	slot := bridge.nextGroupSlot
	bridge.nextGroupSlot++
	return slot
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
	if _, reserved := reservedContextNames[name]; reserved {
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
	fn func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error),
) *LuaBridge[B, E] {
	if name == "" || fn == nil {
		panic("bt: LuaBridge.Query requires non-empty name and non-nil function")
	}
	if _, reserved := reservedContextNames[name]; reserved {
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
	fn func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error),
) *LuaBridge[B, E] {
	if name == "" || fn == nil {
		panic("bt: LuaBridge.Action requires non-empty name and non-nil function")
	}
	if _, reserved := reservedContextNames[name]; reserved {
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
// Read-only methods with no declared parameters (mutates == false and
// len(doc.Parameters) == 0) are also included in ctx.blackboard.read() snapshots.
func (bridge *LuaBridge[B, E]) BlackboardMethod(
	name string,
	mutates bool,
	doc LuaFunctionDoc,
	probeResult luascript.Value,
	fn func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error),
) *LuaBridge[B, E] {
	if name == "" || fn == nil {
		panic("bt: LuaBridge.BlackboardMethod requires non-empty name and non-nil function")
	}
	if _, reserved := reservedBlackboardFieldNames[name]; reserved {
		panic(fmt.Sprintf("bt: LuaBridge.BlackboardMethod name %q is reserved", name))
	}
	// A blackboard method is called as ctx.blackboard.<name>, so its documented
	// name must say so. Left empty it is filled in; spelled differently it
	// would document a path that does not exist.
	if doc.Name != "" && doc.Name != "blackboard."+name {
		panic(fmt.Sprintf(
			"bt: LuaBridge.BlackboardMethod %q has documented name %q; use %q or leave it empty",
			name, doc.Name, "blackboard."+name,
		))
	}
	bridge.blackboardMethods[name] = luaBlackboardMethodBinding[B, E]{
		doc:     doc,
		mutates: mutates,
		fn:      fn,
		probe:   probeResult,
	}
	return bridge
}

func (bridge *LuaBridge[B, E]) snapshotBlackboardMethodNames() []string {
	var names []string
	for name, binding := range bridge.blackboardMethods {
		if binding.isSnapshotEligible() {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (bridge *LuaBridge[B, E]) hasSnapshotBlackboardMethods() bool {
	for _, binding := range bridge.blackboardMethods {
		if binding.isSnapshotEligible() {
			return true
		}
	}
	return false
}

func (bridge *LuaBridge[B, E]) hasHostBlackboardFields() bool {
	return len(bridge.hostSchema.orderedNames) > 0 ||
		len(bridge.blackboardFields) > 0 ||
		bridge.hasSnapshotBlackboardMethods()
}

func (bridge *LuaBridge[B, E]) memoryTypeSpecs() map[MemoryValueType]memoryTypeSpec {
	if len(bridge.customMemoryTypes) == 0 {
		return nil
	}
	specs := make(map[MemoryValueType]memoryTypeSpec, len(bridge.customMemoryTypes))
	for valueType, codec := range bridge.customMemoryTypes {
		spec := memoryTypeSpec{
			valueType:           valueType,
			allowsStaticDefault: codec.AllowsStaticDefault(),
			description:         codec.Description(),
			validateDefault:     codec.ValidateDefault,
		}
		if normalizer, normalizes := codec.(memoryDefaultNormalizer); normalizes {
			spec.normalizeDefault = normalizer.normalizeDefault
		}
		specs[valueType] = spec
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

// memoryValueUnion is the Lua-visible type expression for any value a script
// memory scope accepts or returns.
func (bridge *LuaBridge[B, E]) memoryValueUnion() string {
	types := []string{"bool", "int32", "int64", "float64", "string"}
	for _, customType := range bridge.orderedCustomMemoryTypes() {
		types = append(types, string(customType))
	}
	return strings.Join(append(types, "nil"), "|")
}

// memoryScopeDocs documents the get/set/clear trio the trampoline always
// installs on a script memory scope such as ctx.state.
func (bridge *LuaBridge[B, E]) memoryScopeDocs(prefix string, scopeLabel string, notes ...string) []LuaFunctionDoc {
	note := ""
	if len(notes) == 1 {
		note = " " + notes[0]
	}
	valueUnion := bridge.memoryValueUnion()
	undeclared := "faults under the strict memory policy when the key is undeclared"
	if bridge.memoryPolicy == MemoryPolicyBoundedDynamic {
		undeclared = "accepts bounded undeclared keys under the bounded_dynamic memory policy"
	}
	return []LuaFunctionDoc{
		{
			Name:        prefix + ".get",
			Parameters:  []LuaFunctionParamDoc{{Name: "key", Type: "string", Description: "Declared memory key name."}},
			Returns:     valueUnion,
			Description: fmt.Sprintf("Reads the staged or committed value of key in %s; %s, and returns nil when the key is unset.%s", scopeLabel, undeclared, note),
		},
		{
			Name: prefix + ".set",
			Parameters: []LuaFunctionParamDoc{
				{Name: "key", Type: "string", Description: "Declared memory key name."},
				{Name: "value", Type: valueUnion, Description: "Validated value to stage, or nil to clear the key."},
			},
			Returns:     "bool",
			Description: fmt.Sprintf("Stages a validated write into %s, or clears the key when value is nil; returns false without mutating on an undeclared key, a type mismatch, or an oversized string.%s", scopeLabel, note),
		},
		{
			Name:        prefix + ".clear",
			Parameters:  []LuaFunctionParamDoc{{Name: "key", Type: "string", Description: "Declared memory key name."}},
			Returns:     "bool",
			Description: fmt.Sprintf("Stages clearing key in %s; returns false on an undeclared key.%s", scopeLabel, note),
		},
	}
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
	valueUnion := bridge.memoryValueUnion()
	if bridge.hasHostBlackboardFields() {
		docs = append(docs, LuaFunctionDoc{
			Name:        "blackboard.read",
			Returns:     "table",
			Description: "Returns a fresh frozen table of every host blackboard field and read-only zero-argument blackboard method, reflecting writes staged earlier in this invocation.",
		})
		if bridge.hostSchema.hasWritable {
			docs = append(docs, LuaFunctionDoc{
				Name: "blackboard.set",
				Parameters: []LuaFunctionParamDoc{
					{Name: "name", Type: "string", Description: "Name of a non-readonly bt-tagged host blackboard field."},
					{Name: "value", Type: valueUnion, Description: "Validated value to stage."},
				},
				Returns:     "bool",
				Description: "Stages a validated write to a host blackboard field; returns false without mutating on an unknown or readonly field, a type mismatch, or an oversized string.",
			})
		}
	} else {
		// With no bt-tagged host blackboard fields there is nothing else for
		// ctx.blackboard to carry, so the scope's own methods sit directly on
		// it as a shortcut for ctx.blackboard.custom. Saying so is what keeps
		// the two spellings from reading as an accident.
		docs = append(docs, bridge.memoryScopeDocs(
			"blackboard",
			"tree-shared script memory",
			"This host declares no blackboard fields, so this is a shortcut for ctx.blackboard.custom.",
		)...)
	}
	docs = append(docs, bridge.memoryScopeDocs("blackboard.custom", "tree-shared script memory")...)
	docs = append(docs, bridge.memoryScopeDocs("state", "this node instance's private script memory")...)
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

// compiledLuaBridge is the immutable compile-time snapshot of a LuaBridge used
// by compiled Lua leaves. Its handle types and pre-sorted member lists are
// shared across concurrent LuaRuntimes, while each LuaRuntime pins its own
// dot-callable method bindings in a boundLuaBridge.
type compiledLuaBridge[B, E any] struct {
	bridge                        *LuaBridge[B, E]
	hasHostFields                 bool
	hasWritableHostFields         bool
	hasBlackboardHandle           bool
	contextMemberNames            []string
	blackboardFieldNames          []string
	blackboardSnapshotMethodNames []string
	blackboardMemberNames         []string
	contextHandleType             *luascript.HandleType
	blackboardHandleType          *luascript.HandleType
}

// boundLuaBridge holds the per-LuaRuntime pinned dot-callable functions and
// frozen memory scope tables for one compiledLuaBridge. Because a LuaRuntime
// runs one leaf invocation at a time, pinned callbacks dispatch through active
// without allocating per-call Lua closures.
type boundLuaBridge[B, E any] struct {
	active            *luaInvocation[B, E]
	invocation        luaInvocation[B, E]
	contextHandle     *luascript.PinnedHandle
	blackboardHandle  *luascript.PinnedHandle
	contextMethods    map[string]luascript.Value
	blackboardMethods map[string]luascript.Value
	sharedScope       luascript.Value
	stateScope        luascript.Value
	staticBlackboard  luascript.Value
}

func (bridge *LuaBridge[B, E]) compile() (*compiledLuaBridge[B, E], error) {
	hasHostFields := bridge.hasHostBlackboardFields()
	hasWritableHostFields := bridge.hostSchema.hasWritable
	hasBlackboardHandle := hasHostFields || len(bridge.blackboardMethods) > 0

	contextMemberSet := make(map[string]struct{}, 3+len(bridge.contextFields)+len(bridge.queries)+len(bridge.actions))
	contextMemberSet["blackboard"] = struct{}{}
	contextMemberSet["state"] = struct{}{}
	contextMemberSet["tick"] = struct{}{}
	for name := range bridge.contextFields {
		contextMemberSet[name] = struct{}{}
	}
	for name := range bridge.queries {
		contextMemberSet[name] = struct{}{}
	}
	for name := range bridge.actions {
		contextMemberSet[name] = struct{}{}
	}
	contextMemberNames := sortedKeys(contextMemberSet)

	blackboardFieldNames := bridge.allBlackboardDataFieldNames()
	blackboardSnapshotMethodNames := bridge.snapshotBlackboardMethodNames()
	blackboardMemberSet := make(map[string]struct{}, 4+len(bridge.blackboardMethods)+len(blackboardFieldNames))
	blackboardMemberSet["custom"] = struct{}{}
	if hasHostFields {
		blackboardMemberSet["read"] = struct{}{}
		if hasWritableHostFields {
			blackboardMemberSet["set"] = struct{}{}
		}
	} else {
		blackboardMemberSet["get"] = struct{}{}
		blackboardMemberSet["set"] = struct{}{}
		blackboardMemberSet["clear"] = struct{}{}
	}
	for name := range bridge.blackboardMethods {
		blackboardMemberSet[name] = struct{}{}
	}
	for _, name := range blackboardFieldNames {
		blackboardMemberSet[name] = struct{}{}
	}
	blackboardMemberNames := sortedKeys(blackboardMemberSet)

	compiled := &compiledLuaBridge[B, E]{
		bridge:                        bridge,
		hasHostFields:                 hasHostFields,
		hasWritableHostFields:         hasWritableHostFields,
		hasBlackboardHandle:           hasBlackboardHandle,
		contextMemberNames:            contextMemberNames,
		blackboardFieldNames:          blackboardFieldNames,
		blackboardSnapshotMethodNames: blackboardSnapshotMethodNames,
		blackboardMemberNames:         blackboardMemberNames,
	}

	contextHandleType, err := luascript.NewHandleType("BehaviorContext", luascript.HandleTypeOptions{
		Index: func(call *luascript.HostCall, field string) (luascript.Value, error) {
			invocation, ok := call.Receiver().(*luaInvocation[B, E])
			if !ok || invocation == nil {
				return luascript.Nil(), fmt.Errorf("bt: BehaviorContext received %T receiver", call.Receiver())
			}
			return invocation.contextMember(field), nil
		},
		Iterate: func(call *luascript.HostCall, previousKey luascript.Value) (luascript.Value, luascript.Value, error) {
			invocation, ok := call.Receiver().(*luaInvocation[B, E])
			if !ok || invocation == nil {
				return luascript.Nil(), luascript.Nil(), fmt.Errorf("bt: BehaviorContext received %T receiver", call.Receiver())
			}
			index, valid := nextMemberIndex(compiled.contextMemberNames, previousKey)
			if !valid {
				return luascript.Nil(), luascript.Nil(), nil
			}
			for ; index < len(compiled.contextMemberNames); index++ {
				name := compiled.contextMemberNames[index]
				value := invocation.contextMember(name)
				if !value.IsNil() {
					return luascript.String(name), value, nil
				}
			}
			return luascript.Nil(), luascript.Nil(), nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("bt: creating context handle type: %w", err)
	}
	compiled.contextHandleType = contextHandleType

	if hasBlackboardHandle {
		blackboardHandleType, bbErr := luascript.NewHandleType("BehaviorBlackboard", luascript.HandleTypeOptions{
			Index: func(call *luascript.HostCall, field string) (luascript.Value, error) {
				invocation, ok := call.Receiver().(*luaInvocation[B, E])
				if !ok || invocation == nil {
					return luascript.Nil(), fmt.Errorf("bt: BehaviorBlackboard received %T receiver", call.Receiver())
				}
				return invocation.blackboardMember(field), nil
			},
			Iterate: func(call *luascript.HostCall, previousKey luascript.Value) (luascript.Value, luascript.Value, error) {
				invocation, ok := call.Receiver().(*luaInvocation[B, E])
				if !ok || invocation == nil {
					return luascript.Nil(), luascript.Nil(), fmt.Errorf("bt: BehaviorBlackboard received %T receiver", call.Receiver())
				}
				index, valid := nextMemberIndex(compiled.blackboardMemberNames, previousKey)
				if !valid {
					return luascript.Nil(), luascript.Nil(), nil
				}
				for ; index < len(compiled.blackboardMemberNames); index++ {
					name := compiled.blackboardMemberNames[index]
					value := invocation.blackboardMember(name)
					if !value.IsNil() {
						return luascript.String(name), value, nil
					}
				}
				return luascript.Nil(), luascript.Nil(), nil
			},
		})
		if bbErr != nil {
			return nil, fmt.Errorf("bt: creating blackboard handle type: %w", bbErr)
		}
		compiled.blackboardHandleType = blackboardHandleType
	}

	return compiled, nil
}

func pinOnVM(instance *luascript.VM, value luascript.Value) luascript.Value {
	if instance == nil || value.IsNil() {
		return value
	}
	pinned, err := instance.Pin(value)
	if err != nil {
		return value
	}
	return pinned
}

func (compiled *compiledLuaBridge[B, E]) bindToRuntime(runtime *LuaRuntime) *boundLuaBridge[B, E] {
	if runtime.lastBoundKey == compiled {
		if bound, ok := runtime.lastBoundValue.(*boundLuaBridge[B, E]); ok {
			return bound
		}
	}
	return compiled.bindToRuntimeSlow(runtime)
}

func (compiled *compiledLuaBridge[B, E]) bindToRuntimeSlow(runtime *LuaRuntime) *boundLuaBridge[B, E] {
	if runtime.boundBridges != nil {
		if existing, ok := runtime.boundBridges[compiled]; ok {
			if bound, typed := existing.(*boundLuaBridge[B, E]); typed {
				runtime.lastBoundKey = compiled
				runtime.lastBoundValue = bound
				return bound
			}
		}
	}

	canCache := len(runtime.boundBridges) < maxBoundBridgesPerRuntime
	var pinVM *luascript.VM
	if canCache {
		pinVM = runtime.vm
	}
	bound := compiled.newBoundBridge(runtime.vm, pinVM)
	if canCache {
		if bound.contextHandle == nil {
			runtime.pinHandleType(compiled.contextHandleType)
		}
		if compiled.blackboardHandleType != nil && bound.blackboardHandle == nil {
			runtime.pinHandleType(compiled.blackboardHandleType)
		}
		if runtime.boundBridges == nil {
			runtime.boundBridges = make(map[any]any, 4)
		}
		runtime.boundBridges[compiled] = bound
		runtime.lastBoundKey = compiled
		runtime.lastBoundValue = bound
	}
	return bound
}

func (compiled *compiledLuaBridge[B, E]) newBoundBridge(instance *luascript.VM, pinVM *luascript.VM) *boundLuaBridge[B, E] {
	bridge := compiled.bridge
	bound := &boundLuaBridge[B, E]{}
	bound.invocation.bridge = bridge
	bound.invocation.compiled = compiled
	bound.invocation.bound = bound
	bound.invocation.session.vm = instance
	bound.invocation.session.stagedBlackboard = &bound.invocation.stagedData
	if pinVM != nil {
		if pinnedCtx, err := pinVM.NewPinnedHandle(compiled.contextHandleType); err == nil {
			bound.contextHandle = pinnedCtx
			bound.invocation.callArgs[0] = pinnedCtx.Value()
		}
		if compiled.blackboardHandleType != nil {
			if pinnedBB, err := pinVM.NewPinnedHandle(compiled.blackboardHandleType); err == nil {
				bound.blackboardHandle = pinnedBB
			}
		}
	}

	activeInvocation := func(functionName string) (*luaInvocation[B, E], error) {
		invocation := bound.active
		if invocation == nil {
			return nil, fmt.Errorf("bt: %s called outside active Lua invocation", functionName)
		}
		return invocation, nil
	}

	makeMemoryGet := func(prefix string, selectScope func(*luaInvocation[B, E]) *stagedMemoryScope) luascript.Value {
		functionName := prefix + ".get"
		return pinOnVM(pinVM, luascript.Func(functionName, func(call *luascript.HostCall) ([]luascript.Value, error) {
			invocation, err := activeInvocation(functionName)
			if err != nil {
				return nil, err
			}
			if err := invocation.accountHostCall(call); err != nil {
				return nil, err
			}
			key, argErr := call.ArgString(0)
			if argErr != nil {
				return nil, fmt.Errorf("%s: expected string key", functionName)
			}
			value, present, readErr := selectScope(invocation).read(key)
			if readErr != nil {
				return nil, fmt.Errorf("%s: %w", functionName, readErr)
			}
			if !present {
				return luaNilResult, nil
			}
			if value.Type.IsBuiltin() {
				return invocation.returnSingle(builtinMemoryValueToLua(value)), nil
			}
			if codec, isCustom := bridge.customMemoryTypes[value.Type]; isCustom {
				luaValue, valid := codec.ToLua(&invocation.session, value)
				if !valid {
					return luaNilResult, nil
				}
				return invocation.returnSingle(luaValue), nil
			}
			return luaNilResult, nil
		}))
	}

	makeMemorySet := func(prefix string, selectScope func(*luaInvocation[B, E]) *stagedMemoryScope) luascript.Value {
		functionName := prefix + ".set"
		return pinOnVM(pinVM, luascript.Func(functionName, func(call *luascript.HostCall) ([]luascript.Value, error) {
			invocation, err := activeInvocation(functionName)
			if err != nil {
				return nil, err
			}
			if err := invocation.accountHostCall(call); err != nil {
				return nil, err
			}
			key, argErr := call.ArgString(0)
			if argErr != nil {
				return luaFalseResult, nil
			}
			scope := selectScope(invocation)
			declaration, declared := scope.declaration(key)
			rawValue := call.Arg(1)
			if rawValue.IsNil() {
				return luaBoolResult(scope.clearKey(key)), nil
			}
			if !declared {
				if scope.policy != MemoryPolicyBoundedDynamic {
					return luaFalseResult, nil
				}
				dynamicValue, ok := decodeDynamicLuaMemoryValue(rawValue)
				if !ok {
					return luaFalseResult, nil
				}
				return luaBoolResult(scope.write(key, dynamicValue)), nil
			}
			encoded, ok := bridge.decodeDeclaredLuaMemoryValue(&invocation.session, declaration.Type, rawValue)
			if !ok {
				return luaFalseResult, nil
			}
			return luaBoolResult(scope.write(key, encoded)), nil
		}))
	}

	makeMemoryClear := func(prefix string, selectScope func(*luaInvocation[B, E]) *stagedMemoryScope) luascript.Value {
		functionName := prefix + ".clear"
		return pinOnVM(pinVM, luascript.Func(functionName, func(call *luascript.HostCall) ([]luascript.Value, error) {
			invocation, err := activeInvocation(functionName)
			if err != nil {
				return nil, err
			}
			if err := invocation.accountHostCall(call); err != nil {
				return nil, err
			}
			key, argErr := call.ArgString(0)
			if argErr != nil {
				return luaFalseResult, nil
			}
			return luaBoolResult(selectScope(invocation).clearKey(key)), nil
		}))
	}

	selectShared := func(invocation *luaInvocation[B, E]) *stagedMemoryScope { return invocation.sharedScope() }
	selectState := func(invocation *luaInvocation[B, E]) *stagedMemoryScope { return invocation.stateScope() }

	sharedGet := makeMemoryGet("blackboard.custom", selectShared)
	sharedSet := makeMemorySet("blackboard.custom", selectShared)
	sharedClear := makeMemoryClear("blackboard.custom", selectShared)
	bound.sharedScope = pinOnVM(pinVM, luascript.FrozenTable(map[string]luascript.Value{
		"get":   sharedGet,
		"set":   sharedSet,
		"clear": sharedClear,
	}))

	stateGet := makeMemoryGet("state", selectState)
	stateSet := makeMemorySet("state", selectState)
	stateClear := makeMemoryClear("state", selectState)
	bound.stateScope = pinOnVM(pinVM, luascript.FrozenTable(map[string]luascript.Value{
		"get":   stateGet,
		"set":   stateSet,
		"clear": stateClear,
	}))

	if !compiled.hasBlackboardHandle {
		blackboardGet := makeMemoryGet("blackboard", selectShared)
		bound.staticBlackboard = pinOnVM(pinVM, luascript.FrozenTable(map[string]luascript.Value{
			"custom": bound.sharedScope,
			"get":    blackboardGet,
			"set":    sharedSet,
			"clear":  sharedClear,
		}))
	} else {
		blackboardMethods := make(map[string]luascript.Value, 3+len(bridge.blackboardMethods))
		if compiled.hasHostFields {
			blackboardMethods["read"] = pinOnVM(pinVM, luascript.Func("blackboard.read", func(call *luascript.HostCall) ([]luascript.Value, error) {
				invocation, err := activeInvocation("blackboard.read")
				if err != nil {
					return nil, err
				}
				if err := invocation.accountHostCall(call); err != nil {
					return nil, err
				}
				snapshot, err := invocation.buildBlackboardSnapshot(call)
				if err != nil {
					return nil, err
				}
				return invocation.returnSingle(snapshot), nil
			}))
			if compiled.hasWritableHostFields {
				blackboardMethods["set"] = pinOnVM(pinVM, luascript.Func("blackboard.set", func(call *luascript.HostCall) ([]luascript.Value, error) {
					invocation, err := activeInvocation("blackboard.set")
					if err != nil {
						return nil, err
					}
					if err := invocation.accountHostCall(call); err != nil {
						return nil, err
					}
					fieldName, argErr := call.ArgString(0)
					if argErr != nil {
						return luaFalseResult, nil
					}
					hostField, exists := bridge.hostSchema.fields[fieldName]
					if !exists || hostField.readonly || hostField.write == nil {
						return luaFalseResult, nil
					}
					if !hostField.write(invocation.session.stagedBlackboard, call.Arg(1)) {
						return luaFalseResult, nil
					}
					invocation.session.blackboardDirty = true
					invocation.clearBlackboardCache()
					return luaTrueResult, nil
				}))
			}
		} else {
			blackboardMethods["get"] = makeMemoryGet("blackboard", selectShared)
			blackboardMethods["set"] = sharedSet
			blackboardMethods["clear"] = sharedClear
		}
		for _, name := range sortedKeys(bridge.blackboardMethods) {
			binding := bridge.blackboardMethods[name]
			methodFn := binding.fn
			mutates := binding.mutates
			functionName := "blackboard." + name
			blackboardMethods[name] = pinOnVM(pinVM, luascript.Func(functionName, func(call *luascript.HostCall) ([]luascript.Value, error) {
				invocation, err := activeInvocation(functionName)
				if err != nil {
					return nil, err
				}
				if err := invocation.accountHostCall(call); err != nil {
					return nil, err
				}
				if mutates {
					invocation.clearBlackboardCache()
				}
				invocation.hostCall = HostCall{raw: call, offset: 0}
				value, callErr := methodFn(&invocation.session, &invocation.hostCall)
				invocation.hostCall = HostCall{}
				if callErr != nil {
					return nil, callErr
				}
				return invocation.returnSingle(value), nil
			}))
		}
		bound.blackboardMethods = blackboardMethods
	}

	if len(bridge.queries) > 0 || len(bridge.actions) > 0 {
		contextMethods := make(map[string]luascript.Value, len(bridge.queries)+len(bridge.actions))
		for _, name := range sortedKeys(bridge.queries) {
			queryFn := bridge.queries[name].fn
			functionName := "ctx." + name
			contextMethods[name] = pinOnVM(pinVM, luascript.Func(functionName, func(call *luascript.HostCall) ([]luascript.Value, error) {
				invocation, err := activeInvocation(functionName)
				if err != nil {
					return nil, err
				}
				if err := invocation.accountHostCall(call); err != nil {
					return nil, err
				}
				invocation.hostCall = HostCall{raw: call, offset: 0}
				value, callErr := queryFn(&invocation.session, &invocation.hostCall)
				invocation.hostCall = HostCall{}
				if callErr != nil {
					return nil, callErr
				}
				return invocation.returnSingle(value), nil
			}))
		}
		for _, name := range sortedKeys(bridge.actions) {
			actionFn := bridge.actions[name].fn
			functionName := "ctx." + name
			contextMethods[name] = pinOnVM(pinVM, luascript.Func(functionName, func(call *luascript.HostCall) ([]luascript.Value, error) {
				invocation, err := activeInvocation(functionName)
				if err != nil {
					return nil, err
				}
				if err := invocation.accountHostCall(call); err != nil {
					return nil, err
				}
				invocation.clearBlackboardCache()
				invocation.hostCall = HostCall{raw: call, offset: 0}
				value, callErr := actionFn(&invocation.session, &invocation.hostCall)
				invocation.hostCall = HostCall{}
				if callErr != nil {
					return nil, callErr
				}
				return invocation.returnSingle(value), nil
			}))
		}
		bound.contextMethods = contextMethods
	}

	return bound
}

func luaBoolResult(value bool) []luascript.Value {
	if value {
		return luaTrueResult
	}
	return luaFalseResult
}

type luaInvocation[B, E any] struct {
	bridge            *LuaBridge[B, E]
	compiled          *compiledLuaBridge[B, E]
	bound             *boundLuaBridge[B, E]
	node              *luaLeafNode[B, E]
	blackboard        *Blackboard[B]
	stagedData        B
	session           LuaSession[B, E]
	contextCache      map[string]luascript.Value
	blackboardCache   map[string]luascript.Value
	blackboardHandle  luascript.Value
	stagedShared      stagedMemoryScope
	stagedState       stagedMemoryScope
	treeReplaced      bool
	sharedInitialized bool
	stateInitialized  bool
	callArgs1IsEmpty  bool
	callArgs          [2]luascript.Value
	resultBuffer      [2]luascript.Value
	singleResult      [1]luascript.Value
	hostCall          HostCall
	hostCalls         int
	maxHostCalls      int
	fatalFaultReason  LuaFaultReason
	fatalFaultDetail  string
}

func (invocation *luaInvocation[B, E]) sharedScope() *stagedMemoryScope {
	if !invocation.sharedInitialized {
		var committedShared *MemoryScope
		if !invocation.treeReplaced {
			committedShared = invocation.blackboard.shared
		}
		invocation.stagedShared.init(
			invocation.node.treeSharedSchema,
			invocation.node.source,
			committedShared,
			invocation.bridge.memoryPolicy,
			invocation.bridge.maxSharedKeys,
		)
		invocation.sharedInitialized = true
	}
	return &invocation.stagedShared
}

func (invocation *luaInvocation[B, E]) stateScope() *stagedMemoryScope {
	if !invocation.stateInitialized {
		var committedNodeState *MemoryScope
		if !invocation.treeReplaced && invocation.blackboard.nodeState != nil {
			committedNodeState = invocation.blackboard.nodeState[invocation.node.nodePath]
		}
		invocation.stagedState.init(
			invocation.node.leaf.stateSchema,
			invocation.node.source,
			committedNodeState,
			invocation.bridge.memoryPolicy,
			invocation.bridge.maxStateKeys,
		)
		invocation.stateInitialized = true
	}
	return &invocation.stagedState
}

func (invocation *luaInvocation[B, E]) returnSingle(value luascript.Value) []luascript.Value {
	invocation.singleResult[0] = value
	return invocation.singleResult[:1]
}

func (invocation *luaInvocation[B, E]) clearBlackboardCache() {
	if len(invocation.blackboardCache) > 0 {
		clear(invocation.blackboardCache)
	}
}

func (invocation *luaInvocation[B, E]) cleanup(boundBridge *boundLuaBridge[B, E]) {
	boundBridge.active = nil
	if boundBridge.contextHandle != nil {
		boundBridge.contextHandle.Clear()
	}
	if boundBridge.blackboardHandle != nil {
		boundBridge.blackboardHandle.Clear()
	}
	invocation.node = nil
	invocation.blackboard = nil
	var zeroData B
	invocation.stagedData = zeroData
	var zeroEnv E
	invocation.session.env = zeroEnv
	if invocation.session.blackboardDirty {
		invocation.session.blackboardDirty = false
	}
	if invocation.session.customData != nil {
		invocation.session.customData = nil
	}
	if len(invocation.session.intents.entries) > 0 {
		invocation.session.intents.reset()
	}
	if len(invocation.session.eventArena.values) > 0 || len(invocation.session.eventArena.fields) > 0 {
		invocation.session.eventArena.reset()
	}
	if invocation.session.cachedGroupsDirty {
		clear(invocation.session.cachedGroups)
		invocation.session.cachedGroupsDirty = false
	}
	if len(invocation.contextCache) > 0 {
		clear(invocation.contextCache)
	}
	if len(invocation.blackboardCache) > 0 {
		clear(invocation.blackboardCache)
	}
	if !invocation.blackboardHandle.IsNil() {
		invocation.blackboardHandle = luascript.Value{}
	}
	if invocation.sharedInitialized {
		invocation.stagedShared.resetRefs()
		invocation.sharedInitialized = false
	}
	if invocation.stateInitialized {
		invocation.stagedState.resetRefs()
		invocation.stateInitialized = false
	}
	if boundBridge.contextHandle == nil {
		invocation.callArgs[0] = luascript.Value{}
	}
	if !invocation.callArgs1IsEmpty {
		invocation.callArgs[1] = luascript.Value{}
	}
	if !invocation.resultBuffer[0].IsNil() {
		invocation.resultBuffer[0] = luascript.Value{}
	}
	if !invocation.resultBuffer[1].IsNil() {
		invocation.resultBuffer[1] = luascript.Value{}
	}
	if !invocation.singleResult[0].IsNil() {
		invocation.singleResult[0] = luascript.Value{}
	}
	if invocation.hostCall.raw != nil {
		invocation.hostCall = HostCall{}
	}
	if invocation.hostCalls != 0 {
		invocation.hostCalls = 0
	}
	if invocation.fatalFaultReason != "" {
		invocation.fatalFaultReason = ""
		invocation.fatalFaultDetail = ""
	}
}

func (invocation *luaInvocation[B, E]) accountHostCall(call *luascript.HostCall) error {
	if invocation.hostCalls >= invocation.maxHostCalls {
		if invocation.fatalFaultReason == "" {
			invocation.fatalFaultReason = LuaFaultHostCallLimitExceeded
			invocation.fatalFaultDetail = errLuaHostCallLimitExceeded.Error()
		}
		return errLuaHostCallLimitExceeded
	}
	invocation.hostCalls++
	if invocation.bridge.hostCallExecutionUnits > 0 {
		call.ChargeExecution(invocation.bridge.hostCallExecutionUnits)
	}
	return nil
}

func (invocation *luaInvocation[B, E]) blackboardValue() luascript.Value {
	if !invocation.compiled.hasBlackboardHandle {
		return invocation.bound.staticBlackboard
	}
	if invocation.bound.blackboardHandle != nil && invocation.bound.blackboardHandle.Active() {
		return invocation.bound.blackboardHandle.Value()
	}
	if !invocation.blackboardHandle.IsNil() {
		return invocation.blackboardHandle
	}
	handle := invocation.session.vm.NewHandle(invocation.compiled.blackboardHandleType, invocation)
	invocation.blackboardHandle = handle
	return handle
}

func (invocation *luaInvocation[B, E]) contextMember(name string) luascript.Value {
	switch name {
	case "tick":
		return luascript.Int(invocation.session.tickNumber)
	case "blackboard":
		return invocation.blackboardValue()
	case "state":
		return invocation.bound.stateScope
	}
	if method, ok := invocation.bound.contextMethods[name]; ok {
		return method
	}
	return invocation.contextField(name)
}

func (invocation *luaInvocation[B, E]) contextField(name string) luascript.Value {
	if cached, ok := invocation.contextCache[name]; ok {
		return cached
	}
	binding, exists := invocation.bridge.contextFields[name]
	if !exists {
		return luascript.Nil()
	}
	resolved := binding.resolve(&invocation.session)
	if invocation.contextCache == nil {
		invocation.contextCache = make(map[string]luascript.Value, 8)
	}
	invocation.contextCache[name] = resolved
	return resolved
}

func (invocation *luaInvocation[B, E]) blackboardMember(name string) luascript.Value {
	if name == "custom" {
		return invocation.bound.sharedScope
	}
	if method, ok := invocation.bound.blackboardMethods[name]; ok {
		return method
	}
	return invocation.blackboardField(name)
}

// blackboardField reads live staged fields from session.stagedBlackboard (or
// memoized computed BlackboardField resolvers invalidated on mutating calls).
func (invocation *luaInvocation[B, E]) blackboardField(name string) luascript.Value {
	if computed, isComputed := invocation.bridge.blackboardFields[name]; isComputed {
		if cached, ok := invocation.blackboardCache[name]; ok {
			return cached
		}
		resolved := computed.resolve(&invocation.session)
		if invocation.blackboardCache == nil {
			invocation.blackboardCache = make(map[string]luascript.Value, 4)
		}
		invocation.blackboardCache[name] = resolved
		return resolved
	}
	if hostField, isHost := invocation.bridge.hostSchema.fields[name]; isHost {
		return hostField.read(invocation.session.stagedBlackboard)
	}
	return luascript.Nil()
}

func (invocation *luaInvocation[B, E]) buildBlackboardSnapshot(call *luascript.HostCall) (luascript.Value, error) {
	bridge := invocation.bridge
	fieldNames := invocation.compiled.blackboardFieldNames
	methodNames := invocation.compiled.blackboardSnapshotMethodNames
	fields := make(map[string]luascript.Value, len(fieldNames)+len(methodNames))
	for _, name := range fieldNames {
		if binding, isMethod := bridge.blackboardMethods[name]; isMethod && binding.isSnapshotEligible() {
			continue
		}
		fields[name] = invocation.blackboardField(name)
	}
	if len(methodNames) > 0 {
		previousHostCall := invocation.hostCall
		offset := 0
		if call != nil {
			offset = len(call.Args())
		}
		for _, name := range methodNames {
			binding := bridge.blackboardMethods[name]
			invocation.hostCall = HostCall{raw: call, offset: offset}
			value, err := binding.fn(&invocation.session, &invocation.hostCall)
			invocation.hostCall = previousHostCall
			if err != nil {
				return luascript.Nil(), err
			}
			fields[name] = value
		}
	}
	return luascript.FrozenTable(fields), nil
}

func (compiled *compiledLuaBridge[B, E]) buildProbeContext(stateSchema *compiledMemorySchema) luascript.Value {
	bridge := compiled.bridge
	chargeUnits := bridge.hostCallExecutionUnits
	noopBool := luascript.Func("probe_noop", func(call *luascript.HostCall) ([]luascript.Value, error) {
		call.ChargeExecution(chargeUnits)
		return luaFalseResult, nil
	})
	probeState := newStagedMemoryScope(stateSchema, "<probe>", nil, bridge.memoryPolicy, bridge.maxStateKeys)
	probeMemoryGet := func(functionName string, scope *stagedMemoryScope) luascript.Value {
		return luascript.Func(functionName, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			key, err := call.ArgString(0)
			if err != nil || scope == nil {
				return luaNilResult, nil
			}
			value, present, readErr := scope.read(key)
			if readErr != nil || !present {
				return luaNilResult, nil
			}
			return []luascript.Value{builtinMemoryValueToLua(value)}, nil
		})
	}

	probeSharedScope := luascript.FrozenTable(map[string]luascript.Value{
		"get":   probeMemoryGet("blackboard.custom.get", nil),
		"set":   noopBool,
		"clear": noopBool,
	})
	probeStateScope := luascript.FrozenTable(map[string]luascript.Value{
		"get":   probeMemoryGet("state.get", probeState),
		"set":   noopBool,
		"clear": noopBool,
	})

	probeBlackboardMap := make(map[string]luascript.Value, 4+len(compiled.blackboardFieldNames)+len(bridge.blackboardMethods))
	probeSnapshotMap := make(map[string]luascript.Value, len(compiled.blackboardFieldNames)+len(compiled.blackboardSnapshotMethodNames))
	if compiled.hasHostFields {
		for _, name := range compiled.blackboardFieldNames {
			if computed, isComputed := bridge.blackboardFields[name]; isComputed {
				probeSnapshotMap[name] = computed.probe
				probeBlackboardMap[name] = computed.probe
				continue
			}
			if hostField, isHost := bridge.hostSchema.fields[name]; isHost {
				probeSnapshotMap[name] = hostField.probe
				probeBlackboardMap[name] = hostField.probe
			}
		}
		for _, name := range compiled.blackboardSnapshotMethodNames {
			probeSnapshotMap[name] = bridge.blackboardMethods[name].probe
		}
		probeSnapshot := luascript.FrozenTable(probeSnapshotMap)
		probeBlackboardMap["read"] = luascript.Func("blackboard.read", func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeSnapshot}, nil
		})
		if compiled.hasWritableHostFields {
			probeBlackboardMap["set"] = noopBool
		}
	} else {
		probeBlackboardMap["get"] = probeMemoryGet("blackboard.get", nil)
		probeBlackboardMap["set"] = noopBool
		probeBlackboardMap["clear"] = noopBool
	}
	probeBlackboardMap["custom"] = probeSharedScope
	for _, name := range sortedKeys(bridge.blackboardMethods) {
		probeReturn := bridge.blackboardMethods[name].probe
		probeBlackboardMap[name] = luascript.Func("blackboard."+name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeReturn}, nil
		})
	}

	probeContextMap := make(map[string]luascript.Value, 3+len(bridge.contextFields)+len(bridge.queries)+len(bridge.actions))
	probeContextMap["tick"] = luascript.Int(0)
	for _, name := range bridge.orderedContextFieldNames() {
		probeContextMap[name] = bridge.contextFields[name].probe
	}
	probeContextMap["blackboard"] = luascript.FrozenTable(probeBlackboardMap)
	probeContextMap["state"] = probeStateScope
	for _, name := range sortedKeys(bridge.queries) {
		probeReturn := bridge.queries[name].probe
		probeContextMap[name] = luascript.Func("ctx."+name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeReturn}, nil
		})
	}
	for _, name := range sortedKeys(bridge.actions) {
		probeReturn := bridge.actions[name].probe
		probeContextMap[name] = luascript.Func("ctx."+name, func(call *luascript.HostCall) ([]luascript.Value, error) {
			call.ChargeExecution(chargeUnits)
			return []luascript.Value{probeReturn}, nil
		})
	}
	return luascript.FrozenTable(probeContextMap)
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
	runtime *LuaRuntime,
	boundBridge *boundLuaBridge[B, E],
	tick *Tick[B, E],
	maxHostCalls int,
	trackUsage bool,
) (Status, luascript.Usage, LuaFaultReason, string) {
	instance := runtime.vm
	compiledBridge := node.leaf.compiledBridge
	bridge := node.leaf.bridge
	blackboard := tick.Blackboard
	invocation := &boundBridge.invocation

	var customCommit func(destination *B)
	if bridge.hostSchema.customStager {
		if stager, ok := any(&blackboard.Data).(Stager[B]); ok {
			invocation.stagedData, customCommit = stager.Stage()
		} else if stager, ok := any(blackboard.Data).(Stager[B]); ok {
			invocation.stagedData, customCommit = stager.Stage()
		} else {
			invocation.stagedData = blackboard.Data
		}
	} else {
		invocation.stagedData = blackboard.Data
	}

	invocation.session.env = tick.Env
	invocation.session.tickNumber = tick.Number
	if bridge.nextGroupSlot > len(invocation.session.cachedGroups) {
		if cap(invocation.session.cachedGroups) < bridge.nextGroupSlot {
			invocation.session.cachedGroups = make([]any, bridge.nextGroupSlot)
		} else {
			invocation.session.cachedGroups = invocation.session.cachedGroups[:bridge.nextGroupSlot]
		}
	}
	invocation.maxHostCalls = maxHostCalls

	if bridge.sessionHooks.OnBegin != nil {
		bridge.sessionHooks.OnBegin(&invocation.session)
	}

	treeReplaced := blackboard.shared != nil &&
		(blackboard.shared.schema != nil || blackboard.shared.treeIdentity != "") &&
		(blackboard.shared.schema != node.treeSharedSchema || blackboard.shared.treeIdentity != node.source)

	invocation.node = node
	invocation.blackboard = blackboard
	invocation.treeReplaced = treeReplaced

	boundBridge.active = invocation
	defer invocation.cleanup(boundBridge)

	if boundBridge.contextHandle != nil {
		if boundBridge.contextHandle.Rebind(invocation) != nil {
			boundBridge.contextHandle = nil
			invocation.callArgs[0] = instance.NewHandle(compiledBridge.contextHandleType, invocation)
		}
	} else {
		invocation.callArgs[0] = instance.NewHandle(compiledBridge.contextHandleType, invocation)
	}
	if boundBridge.blackboardHandle != nil {
		_ = boundBridge.blackboardHandle.Rebind(invocation)
	}

	var (
		returned luascript.Value
		usage    luascript.Usage
		callErr  error
	)
	if trackUsage {
		var result luascript.EvalResult
		result, callErr = instance.Call(
			node.leaf.chunk,
			luascript.CallOptions{ResultBuffer: invocation.resultBuffer[:0]},
			invocation.callArgs[:]...,
		)
		usage = result.Usage
		returned = result.First()
	} else {
		returned, callErr = instance.Call1(
			node.leaf.chunk,
			luascript.CallOptions{},
			invocation.callArgs[:]...,
		)
	}
	if callErr != nil {
		if bridge.sessionHooks.OnRollback != nil {
			bridge.sessionHooks.OnRollback(&invocation.session)
		}
		reason := classifyLuaError(callErr)
		detail := callErr.Error()
		if invocation.fatalFaultReason != "" && reason == LuaFaultRuntimeError {
			reason = invocation.fatalFaultReason
			detail = invocation.fatalFaultDetail
		}
		return Failure, usage, reason, detail
	}
	if invocation.fatalFaultReason != "" {
		if bridge.sessionHooks.OnRollback != nil {
			bridge.sessionHooks.OnRollback(&invocation.session)
		}
		return Failure, usage, invocation.fatalFaultReason, invocation.fatalFaultDetail
	}

	statusText, isString := returned.AsString()
	if !isString {
		if bridge.sessionHooks.OnRollback != nil {
			bridge.sessionHooks.OnRollback(&invocation.session)
		}
		gotKind := returned.Kind().String()
		if unsupportedType, isUnsupported := returned.UnsupportedType(); isUnsupported && unsupportedType != "" {
			gotKind = unsupportedType
		}
		return Failure, usage, LuaFaultInvalidStatus, fmt.Sprintf("expected status string, got %s", gotKind)
	}

	status, validStatus := ParseStatus(statusText)
	if !validStatus {
		if bridge.sessionHooks.OnRollback != nil {
			bridge.sessionHooks.OnRollback(&invocation.session)
		}
		return Failure, usage, LuaFaultInvalidStatus, fmt.Sprintf("invalid status %q", statusText)
	}

	if invocation.session.blackboardDirty {
		if customCommit != nil {
			customCommit(&blackboard.Data)
		} else {
			blackboard.Data = invocation.stagedData
		}
	}
	if treeReplaced {
		blackboard.shared = nil
		blackboard.nodeState = nil
		blackboard.shared = invocation.sharedScope().commit()
	} else if (invocation.sharedInitialized && invocation.stagedShared.dirty) ||
		(node.hasSharedSchema && (blackboard.shared == nil || blackboard.shared.schema != node.treeSharedSchema || blackboard.shared.treeIdentity != node.source)) {
		blackboard.shared = invocation.sharedScope().commit()
	}
	if invocation.stateInitialized || node.hasStateSchema || blackboard.nodeState != nil {
		var committedNodeState *MemoryScope
		if !treeReplaced && blackboard.nodeState != nil {
			committedNodeState = blackboard.nodeState[node.nodePath]
		}
		if (invocation.stateInitialized && invocation.stagedState.dirty) ||
			(node.hasStateSchema && committedNodeState == nil) ||
			(committedNodeState != nil && (committedNodeState.schema != node.leaf.stateSchema || committedNodeState.treeIdentity != node.source)) {
			if blackboard.nodeState == nil {
				blackboard.nodeState = make(map[string]*MemoryScope)
			}
			blackboard.nodeState[node.nodePath] = invocation.stateScope().commit()
		}
	}

	if len(invocation.session.intents.entries) > 0 && (status == Running || status == Success) {
		invocation.session.commitIntents()
	}
	if bridge.sessionHooks.OnCommit != nil {
		bridge.sessionHooks.OnCommit(&invocation.session, status)
	}
	return status, usage, "", ""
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
