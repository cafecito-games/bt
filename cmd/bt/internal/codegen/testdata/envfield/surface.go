// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package envfield has an action group that stages correctly but still holds
// the host environment, leaving a route around the staging handle.
package envfield

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Moves []string
}

// Actions stage moves, but keep the world within reach.
type Actions struct {
	bt.ActionGroup
	world *World
}

// Flee stages a retreat.
func (a *Actions) Flee(stage bt.Intents[*World]) bool {
	stage.Do(func(world *World) {
		world.Moves = append(world.Moves, "flee")
	})
	return true
}
