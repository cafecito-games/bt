// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package listliteral takes a table a leaf authors whose shape nests a list of
// records, which the decoder does not express.
package listliteral

import "github.com/cafecito-games/bt/pkg/bt"

// World is the host environment.
type World struct{}

// Tag is one entry of the nested list.
type Tag struct {
	// Name identifies the tag.
	Name string
}

// Filter is the table a leaf writes.
type Filter struct {
	// Mode selects how the tags are matched.
	Mode string
	// Tags is the nested list the decoder cannot read.
	Tags []Tag
}

// Queries read the world.
type Queries struct {
	bt.QueryGroup
}

// Matches reports whether the filter holds.
//
// filter: the predicate to evaluate.
func (q *Queries) Matches(filter Filter) bool {
	return filter.Mode == "any"
}
