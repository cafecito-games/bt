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
