// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package actionbbdirect has an action group that writes the blackboard through
// bt.BlackboardWriter while also holding *Squad in a field.
package actionbbdirect

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Orders []string
}

// Squad is the host blackboard.
type Squad struct {
	Alerts int32
}

// Actions writes the blackboard through the handle but keeps *Squad in a field.
type Actions struct {
	bt.ActionGroup
	squad *Squad
}

// Rally stages an order and updates the blackboard.
func (a *Actions) Rally(stage bt.Intents[*World], board bt.BlackboardWriter[Squad]) bool {
	board.Update(func(squad *Squad) { squad.Alerts++ })
	stage.Do(func(world *World) { world.Orders = append(world.Orders, "rally") })
	return a.squad != nil
}
