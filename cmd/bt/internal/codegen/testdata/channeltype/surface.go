// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package channeltype declares a channel on a type, which stages nothing.
package channeltype

import "github.com/cafecito-games/bt/pkg/bt"

// Step is one committed tile transition.
//
//bt:channel movement
type Step struct {
	// Destination tile column.
	X int32
}

// Queries read host state.
type Queries struct {
	bt.QueryGroup
}

// Planned is the step the entity has committed to.
func (queries *Queries) Planned() *Step { return nil }
