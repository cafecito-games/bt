// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

// unsupportedParamNode carries a parameter field no authored document can
// express, so registering it must fail rather than publish a node type whose
// parameter nothing can set.
type unsupportedParamNode struct {
	Weights []int32
}

func (node *unsupportedParamNode) Tick(*bt.Tick[testBoard, *testEnv]) bt.Status {
	return bt.Failure
}

// TestRegisterNode_RejectsADuplicateName proves a second registration under a
// name already taken fails, naming the collision: silently replacing the first
// would change what every document holding that type compiles to.
func TestRegisterNode_RejectsADuplicateName(t *testing.T) {
	registry := bt.NewRegistry[testBoard, *testEnv, testParams]()
	require.NoError(t, registry.RegisterNodeNamed("IsHealthBelow", &isHealthBelowNode{}))

	err := registry.RegisterNodeNamed("IsHealthBelow", &isHealthBelowNode{})

	var duplicate *bt.DuplicateNodeTypeError
	require.ErrorAs(t, err, &duplicate)
	assert.Equal(t, "IsHealthBelow", duplicate.Name)
}

// TestRegisterNode_RejectsAnUnsupportedParameterKind proves a node whose
// exported field is not a scalar the document format carries is refused, naming
// the field and its Go type.
func TestRegisterNode_RejectsAnUnsupportedParameterKind(t *testing.T) {
	registry := bt.NewRegistry[testBoard, *testEnv, testParams]()

	err := registry.RegisterNodeNamed("Unsupported", &unsupportedParamNode{})

	var unsupported *bt.UnsupportedParamKindError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, "Weights", unsupported.Field)
	assert.Equal(t, "[]int32", unsupported.GoType)
}
