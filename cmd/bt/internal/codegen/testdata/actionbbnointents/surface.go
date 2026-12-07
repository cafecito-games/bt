// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package actionbbnointents has an action that takes bt.BlackboardWriter
// without bt.Intents, which must still be refused.
package actionbbnointents

import "github.com/cafecito-games/bt/pkg/bt"

// Squad is the host blackboard.
type Squad struct {
	Alerts int32
}

// Actions declares an action that writes the blackboard but cannot stage.
type Actions struct {
	bt.ActionGroup
}

// MarkAlert updates the blackboard without staging any host intent.
func (a *Actions) MarkAlert(board bt.BlackboardWriter[Squad]) bool {
	board.Update(func(squad *Squad) {
		squad.Alerts++
	})
	return true
}
