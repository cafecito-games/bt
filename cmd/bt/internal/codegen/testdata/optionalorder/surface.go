// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package optionalorder puts a required parameter after an optional one, which
// a Lua call could never reach.
package optionalorder

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct{}

// Queries read the world.
type Queries struct {
	bt.QueryGroup
}

// Within reports whether a tile is in reach.
//
// limit: how far to look; omit to use the default reach.
// ref: the entity to measure to.
func (q *Queries) Within(limit bt.Optional[int32], ref string) bool {
	return limit.Or(1) > 0 && ref != ""
}
