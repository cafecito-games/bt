// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package valuereceiver

import "github.com/cafecito-games/bt/pkg/bt"

// Point is a leaf-only record with scalar fields.
type Point struct {
	// Tile column.
	X int32
}

// Item is a record with nested and optional record fields.
type Item struct {
	// Item label.
	Label string
	// Where the item sits.
	Origin Point
	// Optional destination tile.
	Destination *Point
}

// Filter is a record authored as a Lua table literal.
type Filter struct {
	// Required tag to match.
	Tag string
}

// Fields uses value receivers on every exported method.
type Fields struct {
	bt.FieldGroup
	current Item
}

// Self returns the acting item.
func (f Fields) Self() Item { return f.current }

// Queries uses pointer receivers on its exported methods.
type Queries struct {
	bt.QueryGroup
	items []Item
}

// Nearest returns the first item, or nil when empty.
func (q *Queries) Nearest() *Item {
	if len(q.items) == 0 {
		return nil
	}
	return &q.items[0]
}

// Items returns every visible item matching filter.
//
// filter: selection criteria authored by the leaf.
func (q *Queries) Items(filter Filter) []Item {
	_ = filter
	return q.items
}

// Mixed combines a value-receiver method with a pointer-receiver method.
type Mixed struct {
	bt.QueryGroup
	count int32
}

// Count uses a value receiver.
func (m Mixed) Count() int32 { return m.count }

// Bump uses a pointer receiver.
func (m *Mixed) Bump() int32 {
	m.count++
	return m.count
}
