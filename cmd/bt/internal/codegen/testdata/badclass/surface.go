// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package badclass

import "github.com/cafecito-games/bt/pkg/bt"

// LuaTarget is one candidate the leaf may act on.
//
//bt:class lua_target
type LuaTarget struct {
	// Opaque reference accepted by other host calls.
	Ref string
}

// Fields exposes lazily read host values.
type Fields struct {
	bt.FieldGroup
}

// Candidate is the target the leaf is considering.
func (f *Fields) Candidate() *LuaTarget { return nil }
