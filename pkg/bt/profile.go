// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"context"
	"runtime/pprof"
)

// Goroutine label keys set by a tree built with TreeSet.BuildProfiled.
const (
	// ProfileLabelTree holds the tree name.
	ProfileLabelTree = "bt_tree"
	// ProfileLabelNode holds the running leaf's document path.
	ProfileLabelNode = "bt_node"
	// ProfileLabelType holds the running leaf's node type.
	ProfileLabelType = "bt_type"
)

// BuildProfiled instantiates the named tree so that CPU profiles attribute its
// samples to the tree, leaf path and leaf type through the ProfileLabel keys.
// Go also prints the labels in a crash traceback, which names the leaf that
// panicked.
//
// Labels already in ctx are kept, and are what the goroutine carries after each
// tick. Labels the goroutine carries that are not in ctx are lost. A panic
// recovered by the caller leaves the leaf's labels set until the next tick.
//
// Setting labels costs a little per leaf, and CompileReactive declines the
// tree, so keep Build for normal running.
func (set *TreeSet[B, E, P]) BuildProfiled(ctx context.Context, name string, params P) (Node[B, E], error) {
	treeContext := pprof.WithLabels(ctx, pprof.Labels(ProfileLabelTree, name))
	root, err := set.build(name, params, func(compiled *compiledNode[B, E, P], node Node[B, E]) Node[B, E] {
		if compiled.children != nil || compiled.child != nil {
			return node
		}
		return &profiledNode[B, E]{
			running: pprof.WithLabels(treeContext, pprof.Labels(
				ProfileLabelNode, compiled.nodePath,
				ProfileLabelType, compiled.typeName(),
			)),
			after: treeContext,
			child: node,
		}
	})
	if err != nil {
		return nil, err
	}
	return &profiledNode[B, E]{running: treeContext, after: ctx, child: root}, nil
}

// profiledNode holds prebuilt label contexts so that ticking never allocates.
type profiledNode[B, E any] struct {
	running context.Context
	after   context.Context
	child   Node[B, E]
}

// Tick does not defer the reset: a deferred one would run before an unrecovered
// panic prints its traceback, and erase the labels from it.
func (node *profiledNode[B, E]) Tick(tick *Tick[B, E]) Status {
	pprof.SetGoroutineLabels(node.running)
	status := node.child.Tick(tick)
	pprof.SetGoroutineLabels(node.after)
	return status
}

// UnwrapNode returns the wrapped node.
func (node *profiledNode[B, E]) UnwrapNode() Node[B, E] { return node.child }
