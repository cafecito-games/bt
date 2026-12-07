// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import "github.com/cafecito-games/bt/pkg/bt"

// EntityParams are the build-time parameters one entity's tree is instantiated
// with. A tree document reaches them through `bind`, which replaces a literal
// parameter with a resolved one, and through `include_when`, which omits a
// whole subtree the entity has no use for.
type EntityParams struct {
	// Vigilance is the threat level this entity reacts above.
	Vigilance int32
	// PatrolLength is how many steps this entity's circuit holds.
	PatrolLength int32
	// Callsign names the entity in the orders it issues.
	Callsign string
	// Veteran entities compile their extra branches; recruits omit them.
	Veteran bool
}

// NewBridge wires the generated registration onto a bridge whose environment is
// the host world, so each leaf invocation resolves its groups from session state
// rather than from a global.
func NewBridge() (*bt.LuaBridge[Town, *World], error) {
	bridge, err := bt.NewLuaBridge[Town, *World]()
	if err != nil {
		return nil, err
	}
	if err := bridge.RegisterMemoryType(stanceCodec{}); err != nil {
		return nil, err
	}
	RegisterFields(bridge, NewFields)
	RegisterQueries(bridge, NewQueries)
	RegisterActions(bridge, NewActions)
	RegisterTownFields(bridge, NewTownFields)
	RegisterTownMethods(bridge, NewTownMethods)

	// The engine owns ctx.emit: the name rules, the payload conversion, and the
	// commit semantics. Using WithEventViewSink reads staged event payloads
	// synchronously without allocating a map[string]any per emission, and an
	// event arrives here while the tick is still running, so this appends and
	// does nothing else.
	bridge.WithEventViewSink(func(world *World, event bt.EventView) {
		if world == nil {
			return
		}
		recorded := RecordedEvent{Name: event.Name}
		if tickVal, ok := event.Payload.Get("tick"); ok {
			recorded.Tick, _ = tickVal.AsInt()
		}
		if sightingsVal, ok := event.Payload.Get("sightings"); ok {
			recorded.Sightings, _ = sightingsVal.AsInt()
		}
		world.Events = append(world.Events, recorded)
	})
	return bridge, nil
}

// NewRegistry builds the registry this example compiles trees against. One
// function owns the wiring so the engine, the generated definitions, and the
// tests all describe the same surface.
func NewRegistry() (*bt.Registry[Town, *World, EntityParams], error) {
	bridge, err := NewBridge()
	if err != nil {
		return nil, err
	}
	registry := bt.NewRegistry[Town, *World, EntityParams]().SetLuaBridge(bridge)
	if err := RegisterSurfaceEnums(registry); err != nil {
		return nil, err
	}
	if err := registerNodes(registry); err != nil {
		return nil, err
	}
	if err := registerBindings(registry); err != nil {
		return nil, err
	}
	return registry, nil
}

// registerNodes declares the native node vocabulary tree documents may name.
func registerNodes(registry *bt.Registry[Town, *World, EntityParams]) error {
	for name, prototype := range map[string]Node{
		"Patrol":        &PatrolNode{},
		"ThreatAbove":   &ThreatAboveNode{},
		"HoldPosition":  &HoldPositionNode{},
		"CountHostiles": &CountHostilesNode{},
	} {
		if err := registry.RegisterNodeNamed(name, prototype); err != nil {
			return err
		}
	}
	return nil
}

// registerBindings declares how a tree document resolves a node parameter or an
// optional subtree from the entity's own build-time parameters.
func registerBindings(registry *bt.Registry[Town, *World, EntityParams]) error {
	if err := registry.RegisterInt32Binding("vigilance", func(params EntityParams) int32 {
		return params.Vigilance
	}); err != nil {
		return err
	}
	if err := registry.RegisterInt32Binding("patrolLength", func(params EntityParams) int32 {
		return params.PatrolLength
	}); err != nil {
		return err
	}
	return registry.RegisterIncludePredicate("veteran", func(params EntityParams) bool {
		return params.Veteran
	})
}
