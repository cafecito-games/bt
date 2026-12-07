// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

const (
	// DefaultLuaMaxSourceBytes caps one Lua leaf's UTF-8 source size (16 KiB).
	DefaultLuaMaxSourceBytes = luascript.DefaultMaxSourceBytes

	// DefaultLuaMaxExecutionUnits caps metered VM execution units per leaf call.
	DefaultLuaMaxExecutionUnits uint64 = luascript.DefaultMaxExecutionUnits

	// DefaultLuaMaxMemoryBytes caps metered guest allocations per leaf call (128 KiB).
	DefaultLuaMaxMemoryBytes uint64 = luascript.DefaultMaxMemoryBytes

	// DefaultLuaMaxParams caps the number of declared parameters on one Lua leaf.
	DefaultLuaMaxParams = 32

	// DefaultLuaMaxParamStringBytes caps the UTF-8 byte length of any string
	// literal passed to a Lua leaf parameter.
	DefaultLuaMaxParamStringBytes = 64

	// DefaultLuaMaxHostCalls caps total host query, memory, and action calls in
	// one Lua leaf invocation.
	DefaultLuaMaxHostCalls = 32

	// DefaultLuaHostCallExecutionUnits is the default execution cost charged
	// before each host query, memory operation, or action runs.
	DefaultLuaHostCallExecutionUnits uint64 = 25

	// DefaultLuaTickExecutionBudget caps aggregate metered execution units across
	// all Lua leaf calls within a single simulation tick.
	DefaultLuaTickExecutionBudget uint64 = 500_000

	// DefaultLuaTickMemoryBudget caps aggregate metered guest memory bytes across
	// all Lua leaf calls within a single simulation tick (16 MiB).
	DefaultLuaTickMemoryBudget uint64 = 16 * 1024 * 1024

	// DefaultLuaMaxRetainedFaults caps how many recent Lua fault records are kept
	// in memory on a LuaRuntime.
	DefaultLuaMaxRetainedFaults = 64

	luaMaxParamNameLength  = 64
	luaMaxFaultDetailBytes = 256
	luaProbeHeadroomUnits  = 512

	maxPinnedValuesPerRuntime      = 256
	maxPinnedHandleTypesPerRuntime = 64
	maxBoundBridgesPerRuntime      = 64
)

var (
	errLuaHostCallLimitExceeded = errors.New("bt: lua leaf exceeded host call limit")
	emptyLuaArgsValue           = luascript.FrozenTable(nil)
)

// LuaLimits configures per-call and aggregate per-tick resource bounds for Lua
// behavior tree leaf execution.
type LuaLimits struct {
	MaxSourceBytes           int    `json:"max_source_bytes"`
	MaxExecutionUnitsPerCall uint64 `json:"max_execution_units_per_call"`
	MaxMemoryBytesPerCall    uint64 `json:"max_memory_bytes_per_call"`
	MaxHostCallsPerCall      int    `json:"max_host_calls_per_call"`
	TickExecutionUnitBudget  uint64 `json:"tick_execution_unit_budget"`
	TickMemoryByteBudget     uint64 `json:"tick_memory_byte_budget"`
	MaxRetainedFaults        int    `json:"max_retained_faults"`
}

// DefaultLuaLimits returns the default resource bounds for Lua leaf execution.
func DefaultLuaLimits() LuaLimits {
	return LuaLimits{
		MaxSourceBytes:           DefaultLuaMaxSourceBytes,
		MaxExecutionUnitsPerCall: DefaultLuaMaxExecutionUnits,
		MaxMemoryBytesPerCall:    DefaultLuaMaxMemoryBytes,
		MaxHostCallsPerCall:      DefaultLuaMaxHostCalls,
		TickExecutionUnitBudget:  DefaultLuaTickExecutionBudget,
		TickMemoryByteBudget:     DefaultLuaTickMemoryBudget,
		MaxRetainedFaults:        DefaultLuaMaxRetainedFaults,
	}
}

// Validate checks that every configured limit is strictly positive (except
// MaxRetainedFaults, which may be zero to disable retention).
func (limits LuaLimits) Validate() error {
	if limits.MaxSourceBytes <= 0 {
		return fmt.Errorf("bt: lua MaxSourceBytes must be positive, got %d", limits.MaxSourceBytes)
	}
	if limits.MaxExecutionUnitsPerCall == 0 {
		return errors.New("bt: lua MaxExecutionUnitsPerCall must be positive")
	}
	if limits.MaxMemoryBytesPerCall == 0 {
		return errors.New("bt: lua MaxMemoryBytesPerCall must be positive")
	}
	if limits.MaxHostCallsPerCall <= 0 {
		return fmt.Errorf("bt: lua MaxHostCallsPerCall must be positive, got %d", limits.MaxHostCallsPerCall)
	}
	if limits.TickExecutionUnitBudget == 0 {
		return errors.New("bt: lua TickExecutionUnitBudget must be positive")
	}
	if limits.TickMemoryByteBudget == 0 {
		return errors.New("bt: lua TickMemoryByteBudget must be positive")
	}
	if limits.MaxRetainedFaults < 0 {
		return fmt.Errorf("bt: lua MaxRetainedFaults must not be negative, got %d", limits.MaxRetainedFaults)
	}
	return nil
}

// LuaFaultReason classifies why a Lua leaf invocation faulted and fell back to Failure.
type LuaFaultReason string

const (
	// LuaFaultTickBudgetExhausted indicates the aggregate per-tick budget ran out.
	LuaFaultTickBudgetExhausted LuaFaultReason = "tick_budget_exhausted"
	// LuaFaultExecutionLimitExceeded indicates a single call exceeded MaxExecutionUnitsPerCall.
	LuaFaultExecutionLimitExceeded LuaFaultReason = "execution_limit_exceeded"
	// LuaFaultMemoryLimitExceeded indicates a single call exceeded MaxMemoryBytesPerCall.
	LuaFaultMemoryLimitExceeded LuaFaultReason = "memory_limit_exceeded"
	// LuaFaultHostCallLimitExceeded indicates a single call exceeded MaxHostCallsPerCall.
	LuaFaultHostCallLimitExceeded LuaFaultReason = "host_call_limit_exceeded"
	// LuaFaultNotCallable indicates the chunk did not evaluate to a Lua function.
	LuaFaultNotCallable LuaFaultReason = "not_callable"
	// LuaFaultRuntimeError indicates an uncaught Lua runtime error.
	LuaFaultRuntimeError LuaFaultReason = "runtime_error"
	// LuaFaultInvalidStatus indicates the leaf returned a value other than "running", "success", or "failure".
	LuaFaultInvalidStatus LuaFaultReason = "invalid_status"
)

// LuaFaultReasons returns every defined LuaFaultReason in canonical order.
func LuaFaultReasons() []LuaFaultReason {
	return []LuaFaultReason{
		LuaFaultTickBudgetExhausted,
		LuaFaultExecutionLimitExceeded,
		LuaFaultMemoryLimitExceeded,
		LuaFaultHostCallLimitExceeded,
		LuaFaultNotCallable,
		LuaFaultRuntimeError,
		LuaFaultInvalidStatus,
	}
}

// LuaFault records one bounded diagnostic for a faulted Lua leaf call.
type LuaFault struct {
	Tick           int64          `json:"tick"`
	Owner          uint64         `json:"owner,omitempty"`
	TreeSource     string         `json:"tree_source"`
	NodePath       string         `json:"node_path"`
	NodeLabel      string         `json:"node_label,omitempty"`
	LeafType       string         `json:"leaf_type"`
	Reason         LuaFaultReason `json:"reason"`
	Detail         string         `json:"detail"`
	ExecutionUnits uint64         `json:"execution_units"`
	MemoryBytes    uint64         `json:"memory_bytes"`
}

// LuaMetrics tracks deterministic execution and fault counters across ticks.
type LuaMetrics struct {
	TotalCalls          uint64 `json:"total_calls"`
	RunningCalls        uint64 `json:"running_calls"`
	SuccessCalls        uint64 `json:"success_calls"`
	FailureCalls        uint64 `json:"failure_calls"`
	FaultCalls          uint64 `json:"fault_calls"`
	ExecutionLimitTrips uint64 `json:"execution_limit_trips"`
	MemoryLimitTrips    uint64 `json:"memory_limit_trips"`
	TickBudgetTrips     uint64 `json:"tick_budget_trips"`
	HostCallLimitTrips  uint64 `json:"host_call_limit_trips"`
	RuntimeErrorTrips   uint64 `json:"runtime_error_trips"`
	InvalidStatusTrips  uint64 `json:"invalid_status_trips"`
	TotalExecutionUnits uint64 `json:"total_execution_units"`
	TotalMemoryBytes    uint64 `json:"total_memory_bytes"`
}

// LuaRuntime owns a reusable sandboxed Lua VM, deterministic aggregate per-tick
// resource budgets, cumulative metrics, and bounded fault diagnostics.
//
// A LuaRuntime is single-threaded and belongs to one simulation tick loop;
// concurrent simulations each own their own instance.
type LuaRuntime struct {
	limits                 LuaLimits
	vm                     *luascript.VM
	pinnedValues           map[luascript.Value]luascript.PinnedValue
	pinnedEmptyArgs        luascript.PinnedValue
	lastPinnedKey          luascript.Value
	lastPinnedValue        luascript.PinnedValue
	pinnedHandleTypes      map[*luascript.HandleType]struct{}
	boundBridges           map[any]any
	lastBoundKey           any
	lastBoundValue         any
	currentTick            int64
	tickInitialized        bool
	tickExecutionUnitsUsed uint64
	tickMemoryBytesUsed    uint64
	metrics                LuaMetrics
	faults                 []LuaFault
}

// NewLuaRuntime constructs a LuaRuntime with validated limits and a reusable VM.
// A zero LuaLimits value uses DefaultLuaLimits.
func NewLuaRuntime(limits LuaLimits) (*LuaRuntime, error) {
	if limits == (LuaLimits{}) {
		limits = DefaultLuaLimits()
	}
	if err := limits.Validate(); err != nil {
		return nil, err
	}
	instance, err := luascript.NewVM(luascript.VMOptions{
		Limits: luascript.Limits{
			MaxSourceBytes:    limits.MaxSourceBytes,
			MaxExecutionUnits: limits.MaxExecutionUnitsPerCall,
			MaxMemoryBytes:    limits.MaxMemoryBytesPerCall,
		},
		UncheckedBytecode: true,
	})
	if err != nil {
		return nil, fmt.Errorf("bt: creating lua runtime VM: %w", err)
	}
	return &LuaRuntime{
		limits: limits,
		vm:     instance,
	}, nil
}

// Limits returns the runtime's configured resource bounds.
func (runtime *LuaRuntime) Limits() LuaLimits {
	return runtime.limits
}

// BeginTick resets the aggregate per-tick execution and memory budgets for tick.
func (runtime *LuaRuntime) BeginTick(tick int64) {
	runtime.currentTick = tick
	runtime.tickInitialized = true
	runtime.tickExecutionUnitsUsed = 0
	runtime.tickMemoryBytesUsed = 0
}

// TickExecutionUnitsUsed reports metered execution units consumed so far this tick.
func (runtime *LuaRuntime) TickExecutionUnitsUsed() uint64 {
	return runtime.tickExecutionUnitsUsed
}

// TickMemoryBytesUsed reports metered memory bytes consumed so far this tick.
func (runtime *LuaRuntime) TickMemoryBytesUsed() uint64 {
	return runtime.tickMemoryBytesUsed
}

// Metrics returns a snapshot of cumulative execution and fault counters.
func (runtime *LuaRuntime) Metrics() LuaMetrics {
	return runtime.metrics
}

// Faults returns a copy of retained bounded fault records in chronological order.
func (runtime *LuaRuntime) Faults() []LuaFault {
	return slices.Clone(runtime.faults)
}

// ResetFaults clears retained fault records while preserving cumulative metrics.
func (runtime *LuaRuntime) ResetFaults() {
	runtime.faults = runtime.faults[:0]
}

func (runtime *LuaRuntime) recordFault(fault LuaFault) {
	runtime.metrics.FaultCalls++
	switch fault.Reason {
	case LuaFaultTickBudgetExhausted:
		runtime.metrics.TickBudgetTrips++
	case LuaFaultExecutionLimitExceeded:
		runtime.metrics.ExecutionLimitTrips++
	case LuaFaultMemoryLimitExceeded:
		runtime.metrics.MemoryLimitTrips++
	case LuaFaultHostCallLimitExceeded:
		runtime.metrics.HostCallLimitTrips++
	case LuaFaultInvalidStatus:
		runtime.metrics.InvalidStatusTrips++
	default:
		runtime.metrics.RuntimeErrorTrips++
	}
	if runtime.limits.MaxRetainedFaults <= 0 {
		return
	}
	if len(fault.Detail) > luaMaxFaultDetailBytes {
		fault.Detail = fault.Detail[:luaMaxFaultDetailBytes]
	}
	if len(runtime.faults) >= runtime.limits.MaxRetainedFaults {
		copy(runtime.faults, runtime.faults[1:])
		runtime.faults[len(runtime.faults)-1] = fault
		return
	}
	runtime.faults = append(runtime.faults, fault)
}

var fallbackLuaRuntimePool = sync.Pool{
	New: func() any {
		runtime, err := NewLuaRuntime(DefaultLuaLimits())
		if err != nil {
			panic("bt: creating fallback lua runtime: " + err.Error())
		}
		return runtime
	},
}

type luaParamValue struct {
	kind         ParamKind
	int64Value   int64
	float64Value float64
	boolValue    bool
	stringValue  string
}

func (value luaParamValue) toLuaValue() luascript.Value {
	switch value.kind {
	case ParamKindInt32, ParamKindInt64:
		return luascript.Int(value.int64Value)
	case ParamKindFloat32, ParamKindFloat64:
		return luascript.Float(value.float64Value)
	case ParamKindBool:
		return luascript.Bool(value.boolValue)
	case ParamKindString:
		return luascript.String(value.stringValue)
	default:
		return luascript.Nil()
	}
}

func (value luaParamValue) render() string {
	switch value.kind {
	case ParamKindInt32, ParamKindInt64:
		return strconv.FormatInt(value.int64Value, 10)
	case ParamKindFloat32:
		return strconv.FormatFloat(value.float64Value, 'g', -1, 32)
	case ParamKindFloat64:
		return strconv.FormatFloat(value.float64Value, 'g', -1, 64)
	case ParamKindBool:
		return strconv.FormatBool(value.boolValue)
	case ParamKindString:
		return strconv.Quote(value.stringValue)
	default:
		return "<unsupported kind>"
	}
}

type luaLeafNode[B, E any] struct {
	leaf             *compiledLuaLeaf[B, E]
	treeSharedSchema *compiledMemorySchema
	hasSharedSchema  bool
	hasStateSchema   bool
	source           string
	nodePath         string
	label            string
	paramKeys        []string
	paramValues      []luaParamValue
	argsValue        luascript.Value
}

func (node *luaLeafNode[B, E]) renderLabel() string {
	if len(node.paramKeys) == 0 {
		return node.leaf.descriptor.Type
	}
	parts := make([]string, len(node.paramKeys))
	for index, key := range node.paramKeys {
		parts[index] = key + "=" + node.paramValues[index].render()
	}
	return node.leaf.descriptor.Type + "(" + strings.Join(parts, ", ") + ")"
}

// Tick executes the bounded Lua leaf with transactional staging and rollback.
func (node *luaLeafNode[B, E]) Tick(tick *Tick[B, E]) Status {
	if tick == nil || tick.Blackboard == nil {
		return Failure
	}
	if tick.Lua != nil {
		return node.tickWithRuntime(tick, tick.Lua)
	}
	return node.tickWithFallbackVM(tick)
}

// Pin converts an immutable luascript.Value once and caches it on this
// runtime's VM so subsequent ticks reuse the pinned structure. Call only when
// the runtime is idle between ticks.
func (runtime *LuaRuntime) Pin(value luascript.Value) (luascript.PinnedValue, error) {
	if runtime == nil || runtime.vm == nil {
		return luascript.Nil(), errors.New("bt: nil LuaRuntime")
	}
	if value == emptyLuaArgsValue && !runtime.pinnedEmptyArgs.IsNil() {
		return runtime.pinnedEmptyArgs, nil
	}
	if !runtime.lastPinnedValue.IsNil() && runtime.lastPinnedKey == value {
		return runtime.lastPinnedValue, nil
	}
	if pinned, exists := runtime.pinnedValues[value]; exists {
		runtime.lastPinnedKey = value
		runtime.lastPinnedValue = pinned
		return pinned, nil
	}
	pinned, err := runtime.vm.Pin(value)
	if err != nil {
		return luascript.Nil(), err
	}
	if value == emptyLuaArgsValue {
		runtime.pinnedEmptyArgs = pinned
	}
	if len(runtime.pinnedValues) < maxPinnedValuesPerRuntime {
		if runtime.pinnedValues == nil {
			runtime.pinnedValues = make(map[luascript.Value]luascript.PinnedValue, 16)
		}
		runtime.pinnedValues[value] = pinned
		runtime.lastPinnedKey = value
		runtime.lastPinnedValue = pinned
	}
	return pinned, nil
}

// PinHandleType caches handleType's metatable and method table on this
// runtime's VM so subsequent ticks skip rebuilding them. Call only when the
// runtime is idle between ticks.
func (runtime *LuaRuntime) PinHandleType(handleType *luascript.HandleType) error {
	if runtime == nil || runtime.vm == nil {
		return errors.New("bt: nil LuaRuntime")
	}
	if handleType == nil {
		return errors.New("bt: nil HandleType")
	}
	if _, exists := runtime.pinnedHandleTypes[handleType]; exists {
		return nil
	}
	if _, err := runtime.vm.Pin(handleType.New(nil)); err != nil {
		return err
	}
	if len(runtime.pinnedHandleTypes) < maxPinnedHandleTypesPerRuntime {
		if runtime.pinnedHandleTypes == nil {
			runtime.pinnedHandleTypes = make(map[*luascript.HandleType]struct{}, 4)
		}
		runtime.pinnedHandleTypes[handleType] = struct{}{}
	}
	return nil
}

func (runtime *LuaRuntime) pinEmptyArgs() luascript.Value {
	if !runtime.pinnedEmptyArgs.IsNil() {
		return runtime.pinnedEmptyArgs
	}
	return runtime.pinEmptyArgsSlow()
}

func (runtime *LuaRuntime) pinEmptyArgsSlow() luascript.Value {
	pinned, err := runtime.vm.Pin(emptyLuaArgsValue)
	if err != nil {
		return emptyLuaArgsValue
	}
	runtime.pinnedEmptyArgs = pinned
	return pinned
}

func (runtime *LuaRuntime) pinValue(value luascript.Value) luascript.Value {
	if !runtime.lastPinnedValue.IsNil() && runtime.lastPinnedKey == value {
		return runtime.lastPinnedValue
	}
	return runtime.pinValueSlow(value)
}

func (runtime *LuaRuntime) pinValueSlow(value luascript.Value) luascript.Value {
	if value.IsNil() {
		return value
	}
	if value == emptyLuaArgsValue {
		return runtime.pinEmptyArgs()
	}
	if pinned, exists := runtime.pinnedValues[value]; exists {
		runtime.lastPinnedKey = value
		runtime.lastPinnedValue = pinned
		return pinned
	}
	if len(runtime.pinnedValues) >= maxPinnedValuesPerRuntime {
		return value
	}
	pinned, err := runtime.vm.Pin(value)
	if err != nil {
		return value
	}
	if runtime.pinnedValues == nil {
		runtime.pinnedValues = make(map[luascript.Value]luascript.PinnedValue, 16)
	}
	runtime.pinnedValues[value] = pinned
	runtime.lastPinnedKey = value
	runtime.lastPinnedValue = pinned
	return pinned
}

func (runtime *LuaRuntime) pinHandleType(handleType *luascript.HandleType) {
	if handleType == nil {
		return
	}
	if _, exists := runtime.pinnedHandleTypes[handleType]; exists {
		return
	}
	if len(runtime.pinnedHandleTypes) >= maxPinnedHandleTypesPerRuntime {
		return
	}
	if _, err := runtime.vm.Pin(handleType.New(nil)); err != nil {
		return
	}
	if runtime.pinnedHandleTypes == nil {
		runtime.pinnedHandleTypes = make(map[*luascript.HandleType]struct{}, 4)
	}
	runtime.pinnedHandleTypes[handleType] = struct{}{}
}

func (node *luaLeafNode[B, E]) tickWithFallbackVM(tick *Tick[B, E]) Status {
	runtime, ok := fallbackLuaRuntimePool.Get().(*LuaRuntime)
	if !ok {
		return Failure
	}
	defer fallbackLuaRuntimePool.Put(runtime)

	limits := DefaultLuaLimits()
	boundBridge := node.leaf.compiledBridge.bindToRuntime(runtime)
	if len(node.paramKeys) == 0 {
		if !boundBridge.invocation.callArgs1IsEmpty {
			boundBridge.invocation.callArgs[1] = runtime.pinEmptyArgs()
			boundBridge.invocation.callArgs1IsEmpty = !runtime.pinnedEmptyArgs.IsNil()
		}
	} else {
		boundBridge.invocation.callArgs[1] = runtime.pinValue(node.argsValue)
		boundBridge.invocation.callArgs1IsEmpty = false
	}
	if err := runtime.vm.Reset(luascript.Limits{
		MaxSourceBytes:    limits.MaxSourceBytes,
		MaxExecutionUnits: limits.MaxExecutionUnitsPerCall,
		MaxMemoryBytes:    limits.MaxMemoryBytesPerCall,
	}); err != nil {
		if !boundBridge.invocation.callArgs1IsEmpty {
			boundBridge.invocation.callArgs[1] = luascript.Value{}
		}
		return Failure
	}
	status, _, _, _ := node.executeInVM(
		runtime,
		boundBridge,
		tick,
		limits.MaxHostCallsPerCall,
		false,
	)
	return status
}

func (node *luaLeafNode[B, E]) tickWithRuntime(tick *Tick[B, E], runtime *LuaRuntime) Status {
	if !runtime.tickInitialized || runtime.currentTick != tick.Number {
		runtime.BeginTick(tick.Number)
	}

	if runtime.tickExecutionUnitsUsed >= runtime.limits.TickExecutionUnitBudget ||
		runtime.tickMemoryBytesUsed >= runtime.limits.TickMemoryByteBudget {
		runtime.metrics.TotalCalls++
		runtime.metrics.FailureCalls++
		runtime.recordFault(LuaFault{
			Tick:       tick.Number,
			Owner:      tick.Owner,
			TreeSource: node.source,
			NodePath:   node.nodePath,
			NodeLabel:  node.label,
			LeafType:   node.leaf.descriptor.Type,
			Reason:     LuaFaultTickBudgetExhausted,
			Detail:     "aggregate per-tick Lua budget exhausted before call",
		})
		return Failure
	}

	remainingExec := runtime.limits.TickExecutionUnitBudget - runtime.tickExecutionUnitsUsed
	effectiveExec := runtime.limits.MaxExecutionUnitsPerCall
	cappedByTickExec := remainingExec < effectiveExec
	if cappedByTickExec {
		effectiveExec = remainingExec
	}

	remainingMemory := runtime.limits.TickMemoryByteBudget - runtime.tickMemoryBytesUsed
	effectiveMemory := runtime.limits.MaxMemoryBytesPerCall
	cappedByTickMemory := remainingMemory < effectiveMemory
	if cappedByTickMemory {
		effectiveMemory = remainingMemory
	}

	// Pin immutable bridge tables and handle slots on this VM before Reset
	// applies per-call limits so subsequent ticks reuse the pinned structures.
	boundBridge := node.leaf.compiledBridge.bindToRuntime(runtime)
	if len(node.paramKeys) == 0 {
		if !boundBridge.invocation.callArgs1IsEmpty {
			boundBridge.invocation.callArgs[1] = runtime.pinEmptyArgs()
			boundBridge.invocation.callArgs1IsEmpty = !runtime.pinnedEmptyArgs.IsNil()
		}
	} else {
		boundBridge.invocation.callArgs[1] = runtime.pinValue(node.argsValue)
		boundBridge.invocation.callArgs1IsEmpty = false
	}

	if err := runtime.vm.Reset(luascript.Limits{
		MaxSourceBytes:    runtime.limits.MaxSourceBytes,
		MaxExecutionUnits: effectiveExec,
		MaxMemoryBytes:    effectiveMemory,
	}); err != nil {
		if !boundBridge.invocation.callArgs1IsEmpty {
			boundBridge.invocation.callArgs[1] = luascript.Value{}
		}
		runtime.metrics.TotalCalls++
		runtime.metrics.FailureCalls++
		runtime.recordFault(LuaFault{
			Tick:       tick.Number,
			Owner:      tick.Owner,
			TreeSource: node.source,
			NodePath:   node.nodePath,
			NodeLabel:  node.label,
			LeafType:   node.leaf.descriptor.Type,
			Reason:     LuaFaultRuntimeError,
			Detail:     err.Error(),
		})
		return Failure
	}

	status, usage, faultReason, faultDetail := node.executeInVM(
		runtime,
		boundBridge,
		tick,
		runtime.limits.MaxHostCallsPerCall,
		true,
	)

	runtime.metrics.TotalCalls++
	runtime.tickExecutionUnitsUsed = saturatingAddUint64(runtime.tickExecutionUnitsUsed, usage.ExecutionUnits)
	runtime.tickMemoryBytesUsed = saturatingAddUint64(runtime.tickMemoryBytesUsed, usage.MemoryBytes)
	runtime.metrics.TotalExecutionUnits = saturatingAddUint64(runtime.metrics.TotalExecutionUnits, usage.ExecutionUnits)
	runtime.metrics.TotalMemoryBytes = saturatingAddUint64(runtime.metrics.TotalMemoryBytes, usage.MemoryBytes)

	if faultReason != "" {
		if faultReason == LuaFaultExecutionLimitExceeded && cappedByTickExec {
			faultReason = LuaFaultTickBudgetExhausted
			runtime.tickExecutionUnitsUsed = max(runtime.tickExecutionUnitsUsed, runtime.limits.TickExecutionUnitBudget)
		} else if faultReason == LuaFaultMemoryLimitExceeded && cappedByTickMemory {
			faultReason = LuaFaultTickBudgetExhausted
			runtime.tickMemoryBytesUsed = max(runtime.tickMemoryBytesUsed, runtime.limits.TickMemoryByteBudget)
		}
		runtime.metrics.FailureCalls++
		runtime.recordFault(LuaFault{
			Tick:           tick.Number,
			Owner:          tick.Owner,
			TreeSource:     node.source,
			NodePath:       node.nodePath,
			NodeLabel:      node.label,
			LeafType:       node.leaf.descriptor.Type,
			Reason:         faultReason,
			Detail:         faultDetail,
			ExecutionUnits: usage.ExecutionUnits,
			MemoryBytes:    usage.MemoryBytes,
		})
		return Failure
	}

	switch status {
	case Running:
		runtime.metrics.RunningCalls++
	case Success:
		runtime.metrics.SuccessCalls++
	default:
		runtime.metrics.FailureCalls++
	}
	return status
}

func classifyLuaError(err error) LuaFaultReason {
	switch {
	case errors.Is(err, luascript.ErrExecutionLimitExceeded):
		return LuaFaultExecutionLimitExceeded
	case errors.Is(err, luascript.ErrMemoryLimitExceeded):
		return LuaFaultMemoryLimitExceeded
	case errors.Is(err, luascript.ErrNotCallable):
		return LuaFaultNotCallable
	case errors.Is(err, errLuaHostCallLimitExceeded):
		return LuaFaultHostCallLimitExceeded
	default:
		if strings.Contains(err.Error(), errLuaHostCallLimitExceeded.Error()) {
			return LuaFaultHostCallLimitExceeded
		}
		return LuaFaultRuntimeError
	}
}

func saturatingAddUint64(left, right uint64) uint64 {
	if math.MaxUint64-left < right {
		return math.MaxUint64
	}
	return left + right
}
