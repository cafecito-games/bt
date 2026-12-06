// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package handleorder declares a generated handle after a parameter Lua
// supplies, which would make the Lua signature depend on where it sits.
package handleorder

import "github.com/cafecito-games/bt/pkg/bt"

// Queries read host state.
type Queries struct {
	bt.QueryGroup
}

// Measure charges for a lookup, but asks for the handle too late.
func (q *Queries) Measure(ref string, budget bt.Budget) int32 {
	budget.ChargeExecution(10)
	return int32(len(ref))
}
