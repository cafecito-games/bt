// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import "github.com/cafecito-games/bt/pkg/bt"

// Tick is the tick this town's nodes receive.
type Tick = bt.Tick[Town, *World]

// Node is a node compiled against this town's registry.
type Node = bt.Node[Town, *World]

// PatrolNode walks a fixed-length circuit, writing its progress straight into
// the host blackboard. A native node is trusted and runs outside the Lua
// transaction, so it takes a live handle rather than a staged copy.
type PatrolNode struct {
	// Length is how many steps the circuit holds before it wraps.
	Length int32
}

// Tick advances the patrol one step and stays running so the tree keeps
// ticking it.
func (node *PatrolNode) Tick(tick *Tick) bt.Status {
	town := tick.HostBlackboard()
	town.PatrolStep++
	if node.Length > 0 && town.PatrolStep >= node.Length {
		town.PatrolStep = 0
	}
	tick.Env.Orders = append(tick.Env.Orders, "patrol")
	return bt.Running
}

// ThreatAboveNode succeeds while the world's threat exceeds its level, which is
// what lets a reactive composite interrupt a running branch when the world
// changes under it.
type ThreatAboveNode struct {
	// Level is the threat the world must exceed.
	Level int32
}

// Tick reports whether the threat is above the configured level.
func (node *ThreatAboveNode) Tick(tick *Tick) bt.Status {
	if tick.Env.Threat > node.Level {
		return bt.Success
	}
	return bt.Failure
}

// HoldPositionNode is the cheapest possible leaf: it is the control case these
// benchmarks measure the rest against.
type HoldPositionNode struct{}

// Tick records that the entity held, and succeeds.
func (*HoldPositionNode) Tick(tick *Tick) bt.Status {
	tick.Env.Orders = append(tick.Env.Orders, "hold")
	return bt.Success
}

// CountHostilesNode tallies hostile contacts into the host blackboard without
// crossing into Lua, so a tree can do perception work on the native path.
type CountHostilesNode struct{}

// Tick records every hostile contact it sees and succeeds when it saw one.
func (*CountHostilesNode) Tick(tick *Tick) bt.Status {
	var hostile int32
	for index := range tick.Env.Visible {
		if tick.Env.Visible[index].Hostile {
			hostile++
		}
	}
	if hostile == 0 {
		return bt.Failure
	}
	tick.HostBlackboard().Sightings += hostile
	return bt.Success
}
