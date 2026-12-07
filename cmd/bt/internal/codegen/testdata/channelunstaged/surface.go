// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package channelunstaged claims a channel from an action that has no way to
// stage onto it.
package channelunstaged

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Steps []string
}

// Actions mutate the world.
type Actions struct {
	bt.ActionGroup
	world *World
}

// Chase moves the entity without staging the change.
//
//bt:channel movement
func (actions *Actions) Chase() bool {
	actions.world.Steps = append(actions.world.Steps, "chase")
	return true
}
