// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package wrongresolver

import "github.com/cafecito-games/bt/pkg/bt"

// RegisterQueries is a placeholder for the previously generated registrar.
func RegisterQueries[B, E any](bridge *bt.LuaBridge[B, E], resolve func(*bt.LuaSession[B, E]) *Queries) {
	_, _ = bridge, resolve
}
