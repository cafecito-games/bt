// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package unstagedaction has an action that mutates the host environment
// directly, which would survive a failure return and a fault.
package unstagedaction

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Moves []string
}

// Actions mutate the world.
type Actions struct {
	bt.ActionGroup
	world *World
}

// Flee moves the entity without staging the change.
func (a *Actions) Flee() bool {
	a.world.Moves = append(a.world.Moves, "flee")
	return true
}
