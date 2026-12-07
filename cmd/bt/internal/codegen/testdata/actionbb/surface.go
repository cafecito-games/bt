// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package actionbb defines an action group whose methods stage intents and
// update the host blackboard through bt.BlackboardWriter.
package actionbb

import (
	"context"

	"github.com/cafecito-games/bt/pkg/bt"
)

// World is the host environment.
type World struct {
	Orders []string
}

// Squad is the host blackboard.
type Squad struct {
	Alerts    int32
	LeaderRef string
}

// Actions stage host mutations and update the squad blackboard.
type Actions struct {
	bt.ActionGroup
}

// Rally claims leadership on the blackboard and stages a rally order.
//
// leader: entity reference the squad rallies to.
func (a *Actions) Rally(
	ctx context.Context,
	stage bt.Intents[*World],
	board bt.BlackboardWriter[Squad],
	budget bt.Budget,
	leader string,
) bool {
	_ = ctx
	budget.ChargeExecution(10)
	board.Update(func(squad *Squad) {
		squad.Alerts++
		squad.LeaderRef = leader
	})
	stage.Do(func(world *World) {
		world.Orders = append(world.Orders, "rally:"+leader)
	})
	return true
}

// Flee stages a retreat without touching the blackboard.
func (a *Actions) Flee(stage bt.Intents[*World]) bool {
	stage.Do(func(world *World) {
		world.Orders = append(world.Orders, "flee")
	})
	return true
}
