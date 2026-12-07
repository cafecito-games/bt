// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package channelonquery declares a channel on a query, which stages nothing.
package channelonquery

import "github.com/cafecito-games/bt/pkg/bt"

// Queries read host state.
type Queries struct {
	bt.QueryGroup
}

// Reachable reports whether the target can be walked to.
//
//bt:channel movement
func (queries *Queries) Reachable() bool { return true }
