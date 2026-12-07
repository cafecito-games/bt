// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package strayclass

import "github.com/cafecito-games/bt/pkg/bt"

// Queries exposes read-only host functions.
//
//bt:class Lookups
type Queries struct {
	bt.QueryGroup
}

// Distance is the Manhattan distance to the target.
func (q *Queries) Distance() int32 { return 0 }
