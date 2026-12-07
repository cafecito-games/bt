// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package querybb has a query that tries to take bt.BlackboardWriter, which is
// only allowed on blackboard methods and actions.
package querybb

import "github.com/cafecito-games/bt/pkg/bt"

// Squad is the host blackboard.
type Squad struct {
	Alerts int32
}

// Queries are read-only host lookups.
type Queries struct {
	bt.QueryGroup
}

// Peek attempts to take a blackboard writer on a query.
func (q *Queries) Peek(board bt.BlackboardWriter[Squad]) int32 {
	var alerts int32
	board.Read(func(squad *Squad) { alerts = squad.Alerts })
	return alerts
}
