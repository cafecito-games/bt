// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package fieldbudget asks to charge from a field, which is resolved without a
// host call and so has nothing to charge against.
package fieldbudget

import "github.com/cafecito-games/bt/pkg/bt"

// Fields are lazily resolved values.
type Fields struct {
	bt.FieldGroup
}

// Reading charges for the work it does.
func (f *Fields) Reading(budget bt.Budget) int32 {
	budget.ChargeExecution(10)
	return 1
}
