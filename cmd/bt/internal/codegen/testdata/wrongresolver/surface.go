// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package wrongresolver

import "github.com/cafecito-games/bt/pkg/bt"

// Queries exposes a single query.
type Queries struct {
	bt.QueryGroup
}

// Count returns a constant count.
func (q *Queries) Count() int32 { return 1 }

// Wire intentionally passes a resolver with an unrelated return type.
func Wire(bridge *bt.LuaBridge[bt.Empty, bt.Empty]) {
	RegisterQueries(bridge, func(*bt.LuaSession[bt.Empty, bt.Empty]) int32 { return 1 })
}
