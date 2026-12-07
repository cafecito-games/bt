// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package enumclass

import "github.com/cafecito-games/bt/pkg/bt"

// TargetKind names what sort of thing a target is.
type TargetKind string

// The closed vocabulary of target kinds.
const (
	// TargetKindAlly is a friendly target.
	TargetKindAlly TargetKind = "ally"
	// TargetKindEnemy is a hostile target.
	TargetKindEnemy TargetKind = "enemy"
)

// LuaTargetKind describes a target in more depth than its kind alone.
//
//bt:class TargetKind
type LuaTargetKind struct {
	// What sort of thing the target is.
	Kind TargetKind
}

// Fields exposes lazily read host values.
type Fields struct {
	bt.FieldGroup
}

// Candidate describes the target the leaf is considering.
func (f *Fields) Candidate() *LuaTargetKind { return nil }
