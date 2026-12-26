// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package genericmethod

import "github.com/cafecito-games/bt/pkg/bt"

// Queries exposes read-only host functions.
type Queries struct {
	bt.QueryGroup
}

// Closest returns the closest candidate.
func (q *Queries) Closest[T any](candidate T) bool { return true }
