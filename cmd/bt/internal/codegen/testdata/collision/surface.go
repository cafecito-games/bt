// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collision

import "github.com/cafecito-games/bt/pkg/bt"

// Queries exposes read-only host functions.
type Queries struct {
	bt.QueryGroup
}

// SelfHP collides with Self_HP after snake_case conversion.
func (q *Queries) SelfHP() int32 { return 0 }

// Self_HP collides with SelfHP after snake_case conversion.
//
//nolint:revive,stylecheck // deliberate collision fixture
func (q *Queries) Self_HP() int32 { return 0 }
