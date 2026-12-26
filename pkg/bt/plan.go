// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"math"
	"slices"
)

// Instructions use non-negative indices. Negative destinations return the
// encoded status. Running always stops the tick, even inside a decorator.
const (
	stopRunning int16 = -1 - int16(Running)
	stopSuccess int16 = -1 - int16(Success)
	stopFailure int16 = -1 - int16(Failure)
)

type instruction[B, E any] struct {
	leaf             Node[B, E]
	yes, no, invalid int16
}

type program[B, E any] struct {
	code  []instruction[B, E]
	start int16
}

func (p *program[B, E]) Tick(t *Tick[B, E]) Status {
	pc := p.start
	for pc >= 0 {
		op := &p.code[pc]
		switch op.leaf.Tick(t) {
		case Success:
			pc = op.yes
		case Failure:
			pc = op.no
		case Running:
			return Running
		default:
			pc = op.invalid
		}
	}
	return Status(-pc - 1)
}

// CompileReactive snapshots the topology of a built tree for repeated,
// untraced evaluation. On success it returns an opaque executable and true.
// Use Build or BuildTraced for an inspectable graph. The executable shares
// the original leaf instances, including their mutable state. Build separately
// for each entity. Do not mutate the topology or run both versions in parallel.
//
// approve must recognize individual native leaves by concrete type. It must
// reject unknown nodes and custom composites and must not modify the graph.
// To reuse tick inputs the host must additionally audit every approved leaf
// for synchronous use of the tick and everything reachable through it,
// including callbacks, output buffers and borrowed slices.
//
// A nil predicate, rejected leaf, Lua, tracing, NodeUnwrapper, non-structural
// root or tree larger than 32767 nodes returns the original root and false.
// A false result grants no permission to reuse inputs. Reclassify replacements.
func CompileReactive[B, E any](root Node[B, E], approve func(Node[B, E]) bool) (Node[B, E], bool) {
	if approve == nil {
		return root, false
	}
	switch root.(type) {
	case *Sequence[B, E], *Selector[B, E], *Not[B, E], *Succeeder[B, E]:
	default:
		return root, false
	}
	remaining := math.MaxInt16
	size := countApprovedLeaves(root, approve, &remaining)
	if size < 0 {
		return root, false
	}
	p := &program[B, E]{code: make([]instruction[B, E], 0, size)}
	p.start = p.emit(root, stopSuccess, stopFailure, stopRunning)
	return p, true
}

// Bound traversal as well as the size of the instruction array. A negative
// result rejects the whole graph, including branches that rarely execute.
func countApprovedLeaves[B, E any](n Node[B, E], approve func(Node[B, E]) bool, remaining *int) int {
	if *remaining == 0 {
		return -1
	}
	*remaining--
	var children []Node[B, E]
	switch v := n.(type) {
	case *Sequence[B, E]:
		if v == nil {
			return -1
		}
		children = v.Children
	case *Selector[B, E]:
		if v == nil {
			return -1
		}
		children = v.Children
	case *Not[B, E]:
		if v == nil {
			return -1
		}
		return countApprovedLeaves(v.Child, approve, remaining)
	case *Succeeder[B, E]:
		if v == nil {
			return -1
		}
		return countApprovedLeaves(v.Child, approve, remaining)
	case *tracedNode[B, E], *luaLeafNode[B, E], NodeUnwrapper[B, E], *program[B, E]:
		return -1
	default:
		if n != nil && approve(n) {
			return 1
		}
		return -1
	}
	total := 0
	for _, child := range children {
		count := countApprovedLeaves(child, approve, remaining)
		if count < 0 {
			return -1
		}
		total += count
	}
	return total
}

// Emit siblings backwards so the next sibling's entry is already known.
// A sequence continues on success and a selector on failure. Both also
// continue for out-of-range statuses, matching their public Tick methods.
func (p *program[B, E]) emit(n Node[B, E], yes, no, invalid int16) int16 {
	switch v := n.(type) {
	case *Sequence[B, E]:
		for _, child := range slices.Backward(v.Children) {
			yes = p.emit(child, yes, no, yes)
		}
		return yes
	case *Selector[B, E]:
		for _, child := range slices.Backward(v.Children) {
			no = p.emit(child, yes, no, no)
		}
		return no
	case *Not[B, E]:
		return p.emit(v.Child, no, yes, stopRunning)
	case *Succeeder[B, E]:
		return p.emit(v.Child, yes, yes, yes)
	}
	p.code = append(p.code, instruction[B, E]{n, yes, no, invalid})
	return int16(len(p.code) - 1)
}
