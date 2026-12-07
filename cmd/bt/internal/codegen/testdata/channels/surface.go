// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package channels declares the side-effect channels its actions stage onto,
// including two channels shared by several actions and one action that
// declares none.
package channels

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Steps []string
}

// Actions stage host mutations.
type Actions struct {
	bt.ActionGroup
}

// Wander stages a step in an arbitrary direction.
//
//bt:channel movement
func (actions *Actions) Wander(stage bt.Intents[*World]) bool { return true }

// Chase stages a step toward the tracked target.
//
//bt:channel movement
func (actions *Actions) Chase(stage bt.Intents[*World]) bool { return true }

// Retreat stages a step away from the nearest threat.
//
//bt:channel movement
func (actions *Actions) Retreat(stage bt.Intents[*World]) bool { return true }

// Cast stages the spell the leaf has selected.
//
//bt:channel cast
func (actions *Actions) Cast(stage bt.Intents[*World]) bool { return true }

// Shout stages a taunt, which competes with nothing.
func (actions *Actions) Shout(stage bt.Intents[*World]) bool { return true }

// MarkHome stages the return point under a name the directive overrides.
//
//bt:name set_home
//bt:channel return_home
func (actions *Actions) MarkHome(stage bt.Intents[*World]) bool { return true }
