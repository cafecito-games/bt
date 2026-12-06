// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import "errors"

// ErrNilTraceHook reports a traced build requested with a nil TraceHook.
var ErrNilTraceHook = errors.New("bt: BuildTraced requires a non-nil hook")

// TraceHook observes one node's tick after it returns. path is the node's
// document path (for example "root.children[2].children[0]"), status is the
// returned Status, and tick is the live Tick passed to the node.
//
// Hooks must not mutate tick, tick.Blackboard, or tick.Env.
type TraceHook[B, E any] func(path string, status Status, tick *Tick[B, E])

type tracedNode[B, E any] struct {
	path  string
	hook  TraceHook[B, E]
	child Node[B, E]
}

func (node *tracedNode[B, E]) Tick(tick *Tick[B, E]) Status {
	status := node.child.Tick(tick)
	node.hook(node.path, status, tick)
	return status
}
