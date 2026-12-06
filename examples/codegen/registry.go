// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen

import "github.com/cafecito-games/bt/pkg/bt"

// NewBridge wires the generated registration onto a bridge whose environment
// is the host world, so each leaf invocation resolves its groups from session
// state rather than from a global.
func NewBridge() *bt.LuaBridge[Squad, *World] {
	bridge := bt.MustNewLuaBridge[Squad, *World]()
	RegisterFields(bridge, NewFields)
	RegisterQueries(bridge, NewQueries)
	RegisterActions(bridge, NewActions)
	RegisterSquadFields(bridge, NewSquadFields)
	RegisterSquadMethods(bridge, NewSquadMethods)
	return bridge
}

// NewRegistry builds the registry this example compiles trees against. One
// function owns the wiring so the engine, the generated definitions, and the
// tests all describe the same surface.
func NewRegistry() (*bt.Registry[Squad, *World, bt.Empty], error) {
	registry := bt.NewRegistry[Squad, *World, bt.Empty]().SetLuaBridge(NewBridge())
	if err := RegisterSurfaceEnums(registry); err != nil {
		return nil, err
	}
	return registry, nil
}
