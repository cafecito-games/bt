// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package badembed

import "github.com/cafecito-games/bt/pkg/bt"

// Helpers carries methods that would be promoted onto any struct embedding it.
type Helpers struct{}

// Sneak would reach Lua without anyone declaring it on the group.
func (Helpers) Sneak() bool { return true }

// Queries embeds a non-marker type, which Go promotes methods from.
type Queries struct {
	bt.QueryGroup
	Helpers
}

// Legit is the only method actually declared on the group.
func (q *Queries) Legit() bool { return true }
