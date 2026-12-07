// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

// Empty is a zero-sized placeholder type for consumers that do not need a
// custom host blackboard struct, per-tick environment, or build-time parameters.
type Empty struct{}

// Tick carries the state for a single behavior tree evaluation. Callers
// typically allocate a Tick on the stack per entity per simulation step and
// pass its pointer to the root node.
type Tick[B, E any] struct {
	// Number is the authoritative simulation tick number. LuaRuntime uses it
	// to reset per-tick aggregate execution and memory budgets and to tag fault
	// diagnostics.
	Number int64
	// Owner is an opaque host-defined identifier (such as an entity ID) for
	// the subject of this tick. The engine never interprets Owner; it is copied
	// verbatim into any LuaFault raised during this tick.
	Owner uint64
	// Blackboard is the persistent per-entity working memory shared across
	// ticks of this behavior tree instance.
	Blackboard *Blackboard[B]
	// Env carries ephemeral per-tick host world access and output accumulators.
	Env E
	// Lua provides an optional reusable sandboxed Lua VM, deterministic
	// aggregate per-tick budgets, metrics, and bounded fault diagnostics.
	// When nil, Lua leaves fall back to a pooled VM with default per-call limits.
	Lua *LuaRuntime
}

// HostBlackboard returns a pointer to the host's typed blackboard state.
//
// A native Go node is trusted and runs outside the Lua transaction, so this is
// a pointer into live state: a write through it lands immediately and is not
// charged, staged, or rolled back. It is not what a Lua leaf reads --
// ctx.blackboard is a filtered, charged, staged view the LuaBridge builds, and
// LuaSession.Blackboard returns that staged copy instead.
//
// Prefer it to taking a local of tick.Blackboard.Data, which copies B: writes
// through such a copy are lost, and neither the compiler nor go vet says so.
func (tick *Tick[B, E]) HostBlackboard() *B {
	return &tick.Blackboard.Data
}

// Node is the interface implemented by every behavior tree node.
type Node[B, E any] interface {
	Tick(tick *Tick[B, E]) Status
}

// NodeUnwrapper is optionally implemented by behavior-neutral wrapper nodes
// outside package bt so graph inspection helpers such as RenderTree,
// TreeOutline, and ContainsLuaLeaf can see through them.
type NodeUnwrapper[B, E any] interface {
	UnwrapNode() Node[B, E]
}
