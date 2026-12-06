// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package badhandle wraps a scalar in bt.Handle, which only names a record the
// surface projects.
package badhandle

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct{}

// Queries read the world.
type Queries struct {
	bt.QueryGroup
}

// Distance reports the gap to a reference.
//
// ref: the entity reference.
func (q *Queries) Distance(ref bt.Handle[string]) int32 {
	return -1
}
