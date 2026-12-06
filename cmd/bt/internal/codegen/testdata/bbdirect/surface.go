// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package bbdirect writes the host blackboard through the handle but also
// holds it, leaving a route that never marks the blackboard dirty.
package bbdirect

import "github.com/cafecito-games/bt/pkg/bt"

// Squad is the host blackboard.
type Squad struct {
	Alerts int32
}

// SquadMethods update the blackboard.
type SquadMethods struct {
	bt.BlackboardMethodGroup
	squad *Squad
}

// RaiseAlert records an alarm.
func (m *SquadMethods) RaiseAlert(board bt.BlackboardWriter[Squad]) int32 {
	board.Update(func(squad *Squad) { squad.Alerts++ })
	return m.squad.Alerts
}
