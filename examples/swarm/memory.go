// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"

	"github.com/cafecito-games/luascript/pkg/luascript"

	"github.com/cafecito-games/bt/pkg/bt"
)

// MemoryValueTypeStance is a host-defined script memory type holding one value
// of the Stance vocabulary. Declaring it as its own type, rather than storing a
// bare string, is what makes an unknown stance a refused write instead of a
// value the next reader has to re-validate.
const MemoryValueTypeStance bt.MemoryValueType = "stance"

// stanceCodec plugs MemoryValueTypeStance into the bridge and into every memory
// schema that declares a key of that type. A stance is stored as a Stance and
// presented to Lua as the plain string a leaf compares against.
func stanceCodec() bt.MemoryCodec[Town, *World, Stance] {
	return bt.MemoryCodec[Town, *World, Stance]{
		Type:        MemoryValueTypeStance,
		Description: "One stance of the closed hold/advance/withdraw vocabulary.",
		ToLua: func(_ *bt.LuaSession[Town, *World], stance Stance) (luascript.Value, bool) {
			if !validStance(stance) {
				return luascript.Nil(), false
			}
			return luascript.String(string(stance)), true
		},
		// A write outside the vocabulary is refused without mutating.
		FromLua: func(_ *bt.LuaSession[Town, *World], value luascript.Value) (Stance, bool) {
			raw, isString := value.AsString()
			stance := Stance(raw)
			return stance, isString && validStance(stance)
		},
		// A malformed default fails the tree's compilation rather than the
		// first read.
		ParseDefault: func(value bt.MemoryValue) (Stance, error) {
			stance := Stance(value.StringValue)
			if !validStance(stance) {
				return "", fmt.Errorf("unknown stance %q", value.StringValue)
			}
			return stance, nil
		},
	}
}

// validStance reports whether stance is one of the declared stances.
func validStance(stance Stance) bool {
	switch stance {
	case StanceHold, StanceAdvance, StanceWithdraw:
		return true
	default:
		return false
	}
}
