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
// schema that declares a key of that type.
type stanceCodec struct{}

// Type identifies the memory value type this codec owns.
func (stanceCodec) Type() bt.MemoryValueType { return MemoryValueTypeStance }

// AllowsStaticDefault reports that a tree document may declare a stance key's
// starting value, since every stance is meaningful before anything is written.
func (stanceCodec) AllowsStaticDefault() bool { return true }

// Description documents the type in machine-readable API metadata.
func (stanceCodec) Description() string {
	return "One stance of the closed hold/advance/withdraw vocabulary."
}

// ValidateDefault refuses a declared default outside the vocabulary, so a
// malformed tree document fails to compile rather than at the first read.
func (stanceCodec) ValidateDefault(value *bt.MemoryValue) error {
	if value == nil {
		return nil
	}
	if !validStance(Stance(value.StringValue)) {
		return fmt.Errorf("unknown stance %q", value.StringValue)
	}
	return nil
}

// ToLua projects a stored stance as the plain string a leaf compares against.
//
// A stance arrives here from two places: a write this codec encoded, and a
// default a tree document declared, which the compiler passes through as the
// JSON primitive it parsed. StringValue carries both, so it is what this reads.
func (stanceCodec) ToLua(_ *bt.LuaSession[Town, *World], value bt.MemoryValue) (luascript.Value, bool) {
	stance := Stance(value.StringValue)
	if !validStance(stance) {
		return luascript.Nil(), false
	}
	return luascript.String(string(stance)), true
}

// FromLua refuses any write outside the vocabulary without mutating.
func (stanceCodec) FromLua(_ *bt.LuaSession[Town, *World], value luascript.Value) (bt.MemoryValue, bool) {
	raw, isString := value.AsString()
	if !isString || !validStance(Stance(raw)) {
		return bt.MemoryValue{}, false
	}
	return newStanceMemoryValue(Stance(raw)), true
}

// newStanceMemoryValue encodes stance for storage, carrying it both as the
// string Lua reads and as the typed value a Go caller expects.
func newStanceMemoryValue(stance Stance) bt.MemoryValue {
	stored := bt.CustomMemoryValue(MemoryValueTypeStance, stance)
	stored.StringValue = string(stance)
	return *stored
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
