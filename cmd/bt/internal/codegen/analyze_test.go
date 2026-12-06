// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnalyzeRejectsPromotedMethods(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/badembed", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "promotes its methods")
}

func TestAnalyzeRejectsUndocumentedMember(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/undocumented", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no doc comment")

	// The same package analyzes once documentation is not required.
	surface, err := Analyze("testdata/undocumented", "", false)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)
	assert.Len(t, surface.Groups[0].Members, 1)
}

func TestAnalyzeRejectsLuaNameCollision(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/collision", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "both map to Lua name")
}

func TestAnalyzeSkipsUnexportedMethods(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/goodsurface", "", true)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)
	require.Len(t, surface.Groups[0].Members, 1)
	assert.Equal(t, "distance", surface.Groups[0].Members[0].LuaName)
	assert.Equal(t, KindQuery, surface.Groups[0].Kind)
}

func TestAnalyzeRejectsActionThatDoesNotStage(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/unstagedaction", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot stage a host mutation")
	assert.Contains(t, err.Error(), "breaking rollback")
}

func TestAnalyzeRejectsActionGroupHoldingTheEnvironment(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/envfield", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "holds the host environment")
}

func TestAnalyzeRejectsHandleAfterLuaParameter(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/handleorder", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must come first")
}

func TestAnalyzeRejectsChargingFromAField(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/fieldbudget", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot charge")
}

func TestAnalyzeRejectsBlackboardGroupHoldingTheBlackboard(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/bbdirect", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "holds the host blackboard")
	assert.Contains(t, err.Error(), "without marking it dirty")
}

func TestAnalyzeToleratesReferencesToPendingGeneratedSymbols(t *testing.T) {
	t.Parallel()

	// A host wires up RegisterQueries before the generated file declaring it
	// exists. Refusing that would make the first generation impossible.
	surface, err := Analyze("testdata/bootstrap", "", true)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)
	assert.Equal(t, "Queries", surface.Groups[0].GoName)
}

func TestAnalyzeRejectsAHandleWrappingAScalar(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/badhandle", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "which only wraps a struct the surface projects")
}

func TestEmitRejectsAListInsideATableALeafAuthors(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/listliteral", "", true)
	require.NoError(t, err, "the shape is analyzable; only decoding it is not")

	_, err = Emit(surface)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is a list of Tag inside a table a leaf authors")
	assert.Contains(t, err.Error(), "bt.Handle[Filter]")
}

func TestAnalyzeRejectsARequiredParameterAfterAnOptionalOne(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/optionalorder", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "every optional parameter must come last")
}
