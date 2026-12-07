// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package eventschannel declares a host action onto the engine-owned events
// channel.
package eventschannel

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct {
	Steps []string
}

// Actions stage host mutations.
type Actions struct {
	bt.ActionGroup
}

// Announce stages a broadcast to nearby entities.
//
//bt:channel events
func (actions *Actions) Announce(stage bt.Intents[*World]) bool { return true }
