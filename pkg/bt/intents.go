// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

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
