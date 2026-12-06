// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package bootstrap references generated registration that does not exist
// yet, which is every host's state before its first generation.
package bootstrap

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Alerts int32
}

// Queries read host state.
type Queries struct {
	bt.QueryGroup
	world *World
}

// Alerts reports the alarm count.
func (q *Queries) Alerts() int32 { return q.world.Alerts }

// NewBridge wires the surface up, naming registration this run will generate.
func NewBridge() *bt.LuaBridge[bt.Empty, *World] {
	bridge := bt.MustNewLuaBridge[bt.Empty, *World]()
	RegisterQueries(bridge, func(session *bt.LuaSession[bt.Empty, *World]) *Queries {
		return &Queries{world: session.Env()}
	})
	return bridge
}
