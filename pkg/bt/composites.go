// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

// Sequence runs children left-to-right.
// Returns Failure on the first child that returns Failure.
// Returns Running if a child returns Running.
// Returns Success only if all children succeed.
//
// This is the reactive (stateless) variant: evaluation always restarts from
// index 0 each tick so earlier conditions can interrupt a running child when
// the world changes.
type Sequence[B, E any] struct {
	Children []Node[B, E]
}

// Tick evaluates each child in order.
func (sequence *Sequence[B, E]) Tick(tick *Tick[B, E]) Status {
	for _, child := range sequence.Children {
		switch child.Tick(tick) {
		case Failure:
			return Failure
		case Running:
			return Running
		case Success:
		}
	}
	return Success
}

// Selector runs children left-to-right.
// Returns Success on the first child that returns Success.
// Returns Running if a child returns Running.
// Returns Failure only if all children fail.
//
// This is the reactive (stateless) variant: evaluation always restarts from
// index 0 each tick.
type Selector[B, E any] struct {
	Children []Node[B, E]
}

// Tick evaluates each child in order.
func (selector *Selector[B, E]) Tick(tick *Tick[B, E]) Status {
	for _, child := range selector.Children {
		switch child.Tick(tick) {
		case Success:
			return Success
		case Running:
			return Running
		case Failure:
		}
	}
	return Failure
}

// Succeeder wraps a single child and maps Failure to Success, letting an
// optional action sit inside a Sequence without aborting it. Running passes
// through unchanged.
type Succeeder[B, E any] struct {
	Child Node[B, E]
}

// Tick runs the child and reports Success unless the child is still Running.
func (succeeder *Succeeder[B, E]) Tick(tick *Tick[B, E]) Status {
	if succeeder.Child.Tick(tick) == Running {
		return Running
	}
	return Success
}

// Not wraps a single child and inverts Success and Failure. Running passes
// through unchanged.
type Not[B, E any] struct {
	Child Node[B, E]
}

// Tick runs the child once, swaps Success and Failure, and passes Running through.
func (inverter *Not[B, E]) Tick(tick *Tick[B, E]) Status {
	switch inverter.Child.Tick(tick) {
	case Success:
		return Failure
	case Failure:
		return Success
	default:
		return Running
	}
}
