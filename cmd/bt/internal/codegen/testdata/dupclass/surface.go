// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dupclass

import "github.com/cafecito-games/bt/pkg/bt"

// LuaTarget is one candidate the leaf may act on.
//
//bt:class Target
type LuaTarget struct {
	// Opaque reference accepted by other host calls.
	Ref string
}

// LuaSummonerTarget is the target this mob's summoner is engaging.
//
//bt:class Target
type LuaSummonerTarget struct {
	// Opaque reference accepted by other host calls.
	Ref string
}

// Fields exposes lazily read host values.
type Fields struct {
	bt.FieldGroup
}

// Candidate is the target the leaf is considering.
func (f *Fields) Candidate() *LuaTarget { return nil }

// SummonerTarget is the target this mob's summoner is engaging.
func (f *Fields) SummonerTarget() *LuaSummonerTarget { return nil }
