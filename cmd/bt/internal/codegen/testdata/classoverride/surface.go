// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package classoverride

import "github.com/cafecito-games/bt/pkg/bt"

// LuaTarget is one candidate the leaf may act on. Its Go name keeps the Lua
// projection distinguishable from the host's own domain type.
//
//bt:class Target
type LuaTarget struct {
	// Opaque reference accepted by other host calls.
	Ref string
	// The step the target has committed to, or nil when it stands at rest.
	Step *LuaStep
	// Every tag the target carries.
	Tags []LuaTag
}

// LuaStep is a single committed tile transition.
//
//bt:class Step
type LuaStep struct {
	// Destination tile column.
	X int32
}

// LuaTag is one tag applied to a target.
//
//bt:class Tag
type LuaTag struct {
	// Authored identifier of the tag.
	ID string
}

// LuaFilter narrows a target search.
//
//bt:class Filter
type LuaFilter struct {
	// Only targets carrying this tag match.
	Tag string
}

// Fields exposes lazily read host values.
type Fields struct {
	bt.FieldGroup
}

// Candidate is the target the leaf is considering.
func (f *Fields) Candidate() *LuaTarget { return nil }

// Queries exposes read-only host functions.
type Queries struct {
	bt.QueryGroup
}

// Matching lists every target the filter admits.
//
// filter: the tag a target must carry.
func (q *Queries) Matching(filter LuaFilter) []LuaTarget { return nil }

// Nearest is the closest target the filter admits.
//
// filter: the tag a target must carry.
func (q *Queries) Nearest(filter LuaFilter) *LuaTarget { return nil }
