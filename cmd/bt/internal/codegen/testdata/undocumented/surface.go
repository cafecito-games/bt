// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package undocumented

import "github.com/cafecito-games/bt/pkg/bt"

// Queries exposes read-only host functions.
type Queries struct {
	bt.QueryGroup
}

func (q *Queries) Undocumented() bool { return true }
