// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import "fmt"

const maxRetainedStagedIntents = 32

type intentEntry[E any] struct {
	fn       func(env E)
	queueIdx int
}

type typedIntentQueue[E any] interface {
	commitNext(env E)
	reset()
}

type valueIntentItem[E, T any] struct {
	apply func(env E, value T)
	value T
}

type valueIntentQueue[E, T any] struct {
	items []valueIntentItem[E, T]
	head  int
}

func (queue *valueIntentQueue[E, T]) commitNext(env E) {
	item := queue.items[queue.head]
	queue.head++
	item.apply(env, item.value)
}

func (queue *valueIntentQueue[E, T]) reset() {
	if len(queue.items) > 0 {
		clear(queue.items)
		if cap(queue.items) > maxRetainedStagedIntents {
			queue.items = nil
		} else {
			queue.items = queue.items[:0]
		}
	}
	queue.head = 0
}

type intentBuffer[E any] struct {
	entries         []intentEntry[E]
	typedQueues     []typedIntentQueue[E]
	hasTypedIntents bool
}

func (buf *intentBuffer[E]) stageFunc(apply func(env E)) {
	buf.entries = append(buf.entries, intentEntry[E]{
		fn:       apply,
		queueIdx: -1,
	})
}

func (buf *intentBuffer[E]) stageValue[T any](value T, apply func(env E, value T)) {
	var target *valueIntentQueue[E, T]
	queueIdx := -1
	for index, queue := range buf.typedQueues {
		if typed, ok := queue.(*valueIntentQueue[E, T]); ok {
			target = typed
			queueIdx = index
			break
		}
	}
	if target == nil {
		target = &valueIntentQueue[E, T]{}
		queueIdx = len(buf.typedQueues)
		buf.typedQueues = append(buf.typedQueues, target)
	}
	target.items = append(target.items, valueIntentItem[E, T]{
		apply: apply,
		value: value,
	})
	buf.entries = append(buf.entries, intentEntry[E]{
		queueIdx: queueIdx,
	})
	buf.hasTypedIntents = true
}

func (buf *intentBuffer[E]) commit(env E) {
	for index := range buf.entries {
		entry := buf.entries[index]
		if entry.queueIdx < 0 {
			entry.fn(env)
			continue
		}
		buf.typedQueues[entry.queueIdx].commitNext(env)
	}
}

func (buf *intentBuffer[E]) reset() {
	if len(buf.entries) > 0 {
		clear(buf.entries)
		if cap(buf.entries) > maxRetainedStagedIntents {
			buf.entries = nil
		} else {
			buf.entries = buf.entries[:0]
		}
	}
	if buf.hasTypedIntents {
		for _, queue := range buf.typedQueues {
			queue.reset()
		}
		buf.hasTypedIntents = false
	}
}

// Intents stages deferred mutations of the host environment on behalf of a Lua
// leaf. Mutating the environment directly from a host call would escape the
// engine's commit semantics: the change would survive a leaf that goes on to
// return Failure, and would survive a fault that is supposed to roll
// everything back. Staging defers the mutation until the leaf returns, so it
// commits only on Running or Success.
//
// A generated action group receives one as a parameter. The zero value stages
// nothing, which keeps a group usable in a unit test that only reads.
type Intents[E any] struct {
	buf *intentBuffer[E]
	env E
}

// Do stages apply to run against the host environment if, and only if, the
// calling leaf returns Running or Success.
func (intents Intents[E]) Do(apply func(env E)) {
	if intents.buf == nil || apply == nil {
		return
	}
	intents.buf.stageFunc(apply)
}

// DoWith stages a value-typed mutation to run against the host environment if,
// and only if, the calling leaf returns Running or Success.
//
// Passing action parameters through value with a non-capturing apply function
// avoids per-call closure heap allocations on hot paths while preserving exact
// FIFO commit order alongside Do and full rollback on Failure or fault.
// DoWith is a no-op when intents is the zero value or apply is nil.
func (intents Intents[E]) DoWith[T any](value T, apply func(env E, value T)) {
	if intents.buf == nil || apply == nil {
		return
	}
	intents.buf.stageValue(value, apply)
}

// StageValue is the function form of Intents.DoWith.
func StageValue[E, T any](intents Intents[E], value T, apply func(env E, value T)) {
	intents.DoWith(value, apply)
}

// Read runs inspect against the host environment now, so an action can decide
// whether to stage anything at all. An action that must look at the world --
// whether an ability is off cooldown, whether the target already carries an
// effect -- reads through this rather than holding the environment in its
// group, which would leave a route that mutates without staging.
//
// Nothing enforces that inspect only reads: when E is a pointer, writing
// through it is writing to live state, outside the commit semantics Do exists
// to honor. Mutate in Do.
func (intents Intents[E]) Read(inspect func(env E)) {
	if intents.buf == nil || inspect == nil {
		return
	}
	inspect(intents.env)
}

// SessionIntents returns the staging handle for session. Generated action
// registration passes the result to each action method; hosts rarely call it
// directly.
func SessionIntents[B, E any](session *LuaSession[B, E]) Intents[E] {
	if session == nil {
		return Intents[E]{}
	}
	return Intents[E]{buf: &session.intents, env: session.env}
}

// Budget charges a Lua leaf's quotas for work a host call performs. The bridge
// already charges a fixed cost per call; a method that does materially more
// work than a field read should charge the difference, or a leaf could spend
// unbounded host time inside its per-tick budget.
//
// A generated query or action receives one as a parameter. The zero value
// charges nothing.
type Budget struct {
	call *HostCall
}

// ChargeExecution adds units to the leaf's execution budget, faulting the leaf
// if that exhausts it.
func (budget Budget) ChargeExecution(units uint64) {
	if budget.call == nil {
		return
	}
	budget.call.ChargeExecution(units)
}

// ChargeMemory adds bytes to the leaf's memory budget, faulting the leaf if
// that exhausts it.
func (budget Budget) ChargeMemory(bytes uint64) {
	if budget.call == nil {
		return
	}
	budget.call.ChargeMemory(bytes)
}

// CallBudget returns the charging handle for call. Generated registration
// passes the result to each member that asks for one.
func CallBudget(call *HostCall) Budget {
	return Budget{call: call}
}

// BlackboardWriter reads and updates the host blackboard struct from a Lua
// leaf. Updating it through this handle is what marks the blackboard dirty, so
// the change commits when the leaf returns cleanly and rolls back on a fault.
// Mutating a *B held some other way leaves the engine unaware, and the change
// is silently dropped.
//
// A generated blackboard method or action receives one as a parameter. On a
// blackboard method, taking one is what registers the method as mutating. On an
// action that also stages through bt.Intents, blackboard updates commit on
// Running, Success, and Failure while staged intents commit only on Running or
// Success; a fault rolls both back. The zero value does nothing.
type BlackboardWriter[B any] struct {
	blackboard *B
	dirty      *bool
}

// Read passes the staged blackboard to inspect.
func (writer BlackboardWriter[B]) Read(inspect func(blackboard *B)) {
	if writer.blackboard == nil || inspect == nil {
		return
	}
	inspect(writer.blackboard)
}

// Update applies a change to the staged blackboard and marks it dirty, so the
// change commits when the leaf returns cleanly.
func (writer BlackboardWriter[B]) Update(apply func(blackboard *B)) {
	if writer.blackboard == nil || apply == nil {
		return
	}
	apply(writer.blackboard)
	if writer.dirty != nil {
		*writer.dirty = true
	}
}

// SessionBlackboardWriter returns the blackboard handle for session. Generated
// registration passes the result to each blackboard method or action that takes
// a BlackboardWriter.
func SessionBlackboardWriter[B, E any](session *LuaSession[B, E]) BlackboardWriter[B] {
	if session == nil {
		return BlackboardWriter[B]{}
	}
	return BlackboardWriter[B]{
		blackboard: session.stagedBlackboard,
		dirty:      &session.blackboardDirty,
	}
}

// HandleArg reads an opaque host handle argument and asserts its Go type. It
// exists so generated code can accept a projected record back from Lua without
// the generated file needing its own error formatting.
//
// A nil argument yields a nil record and no error, because a record a host call
// returns is itself nullable: ctx.gap_to(ctx.observe()) has to stay legal when
// observe() finds nothing. Callers that require a value check for nil.
func (call *HostCall) HandleArg[T any](index int, typeName string) (*T, error) {
	if call == nil {
		return nil, fmt.Errorf("bt: argument %d: no host call", index+1)
	}
	if call.Arg(index).IsNil() {
		return nil, nil
	}
	value, err := call.ArgHandle(index, typeName)
	if err != nil {
		return nil, err
	}
	typed, isExpected := value.(*T)
	if !isExpected {
		return nil, fmt.Errorf("bt: argument %d is not a %s", index+1, typeName)
	}
	return typed, nil
}

// HandleArg is the function form of HostCall.HandleArg.
func HandleArg[T any](call *HostCall, index int, typeName string) (*T, error) {
	return call.HandleArg[T](index, typeName)
}

// Handle marks a record parameter a leaf must pass back as a value this host
// produced, instead of authoring it as a table literal.
//
// `bt codegen` reads a plain record parameter as a table the leaf writes, which
// is what a predicate or an options bag is. Wrapping one in Handle asks for the
// stricter form: the argument has to be a record an earlier host call returned,
// so a leaf cannot forge an entity or a permission it was never given.
//
// The zero Handle carries nothing, which is what Lua passing nil yields.
type Handle[T any] struct {
	value *T
}

// NewHandle wraps a decoded handle value. Generated bindings call it; hosts
// rarely need to.
func NewHandle[T any](value *T) Handle[T] {
	return Handle[T]{value: value}
}

// Value returns the record the leaf passed back, or nil when it passed nil.
func (handle Handle[T]) Value() *T {
	return handle.value
}

// Optional marks a trailing parameter a leaf may leave out entirely.
//
// It is not the same as a nullable parameter: a pointer parameter must still be
// passed, and passing nil is a choice the leaf makes. An Optional parameter may
// be absent from the call, which is what LuaLS writes as a trailing "?".
//
// Every Optional parameter must come after every required one, since a Lua call
// can only omit arguments from the end.
type Optional[T any] struct {
	value   T
	present bool
}

// NewOptional wraps a supplied value. Generated bindings call it; hosts rarely
// need to.
func NewOptional[T any](value T) Optional[T] {
	return Optional[T]{value: value, present: true}
}

// Get returns the value and whether the leaf supplied one.
func (optional Optional[T]) Get() (T, bool) {
	return optional.value, optional.present
}

// Or returns the value the leaf supplied, or fallback when it supplied none.
func (optional Optional[T]) Or(fallback T) T {
	if !optional.present {
		return fallback
	}
	return optional.value
}
