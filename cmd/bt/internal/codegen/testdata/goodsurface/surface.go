// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package goodsurface

import "github.com/cafecito-games/bt/pkg/bt"

// Queries exposes read-only host functions.
type Queries struct {
	bt.QueryGroup
}

// Distance is the Manhattan distance to the target.
func (q *Queries) Distance() int32 { return 0 }

// Unexported helpers stay off the Lua surface.
func (q *Queries) unexported() bool { return true }
