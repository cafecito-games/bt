// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import "fmt"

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
	stage func(apply func(env E))
}

// Do stages apply to run against the host environment if, and only if, the
// calling leaf returns Running or Success.
func (intents Intents[E]) Do(apply func(env E)) {
	if intents.stage == nil || apply == nil {
		return
	}
	intents.stage(apply)
}

// SessionIntents returns the staging handle for session. Generated action
// registration passes the result to each action method; hosts rarely call it
// directly.
func SessionIntents[B, E any](session *LuaSession[B, E]) Intents[E] {
	if session == nil {
		return Intents[E]{}
	}
	return Intents[E]{stage: session.StageIntent}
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
// A generated blackboard method receives one as a parameter, and taking one is
// what registers the method as mutating. The zero value does nothing.
type BlackboardWriter[B any] struct {
	blackboard *B
	markDirty  func()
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
	if writer.markDirty != nil {
		writer.markDirty()
	}
}

// SessionBlackboardWriter returns the blackboard handle for session. Generated
// blackboard registration passes the result to each mutating method.
func SessionBlackboardWriter[B, E any](session *LuaSession[B, E]) BlackboardWriter[B] {
	if session == nil {
		return BlackboardWriter[B]{}
	}
	return BlackboardWriter[B]{
		blackboard: session.Blackboard(),
		markDirty:  session.MarkBlackboardDirty,
	}
}

// HandleArg reads an opaque host handle argument and asserts its Go type. It
// exists so generated code can accept a projected record back from Lua without
// the generated file needing its own error formatting.
func HandleArg[T any](call *HostCall, index int, typeName string) (*T, error) {
	if call == nil {
		return nil, fmt.Errorf("bt: argument %d: no host call", index+1)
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
