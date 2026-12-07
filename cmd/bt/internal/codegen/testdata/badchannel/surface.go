// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package badchannel declares a channel name the Lua surface does not spell.
package badchannel

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Steps []string
}

// Actions stage host mutations.
type Actions struct {
	bt.ActionGroup
}

// Chase stages a step toward the tracked target.
//
//bt:channel Movement
func (actions *Actions) Chase(stage bt.Intents[*World]) bool { return true }
