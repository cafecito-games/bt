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

func TestAnalyzeOverridesARecordClassName(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/classoverride", "", true)
	require.NoError(t, err)

	classes := map[string]string{}
	for _, record := range surface.Records {
		classes[record.GoName] = record.Class
	}
	assert.Equal(t, map[string]string{
		"LuaTarget": "Target",
		"LuaStep":   "Step",
		"LuaTag":    "Tag",
		"LuaFilter": "Filter",
	}, classes, "the Go name stays as written; only the class moves")

	for _, record := range surface.Records {
		assert.NotContains(t, record.Description, "bt:class",
			"%s leaks the directive into its hover documentation", record.GoName)
	}
}

func TestEmitRendersAnOverriddenRecordClassEverywhereItIsReached(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/classoverride", "", true)
	require.NoError(t, err)
	generated, err := Emit(surface)
	require.NoError(t, err)
	source := string(generated)

	// A field, a nullable field, a list element, a parameter, and a return.
	assert.Contains(t, source, `{Name: "step", Type: "table", Nullable: true, Description: `+
		`"The step the target has committed to, or nil when it stands at rest.", Class: "Step"`)
	assert.Contains(t, source, `{Name: "tags", Type: "list<table>", Nullable: false, Description: `+
		`"Every tag the target carries.", Class: "Tag"`)
	assert.Contains(t, source, `{Name: "filter", Type: "table", Nullable: false, Description: `+
		`"the tag a target must carry.", Class: "Filter"`)
	assert.Regexp(t, `ReturnClass: +"Target",`, source)

	// Generated Go identifiers stay derived from the Go type name, so an
	// override moves only the editor-facing surface.
	assert.Contains(t, source, "func luaTargetFields() []bt.LuaFieldDoc {")
	assert.NotContains(t, source, `Class: "LuaTarget"`)
	assert.NotRegexp(t, `ReturnClass: +"LuaTarget"`, source)
}

func TestAnalyzeRejectsAMalformedClassOverride(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/badclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "LuaTarget")
	assert.Contains(t, err.Error(), `//bt:class "lua_target"`)
}

func TestAnalyzeRejectsTwoRecordsClaimingOneClass(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/dupclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "both render as Lua class Target")
	assert.Contains(t, err.Error(), "traversal order")
}

func TestAnalyzeRejectsAClassCollidingWithAnEnumAlias(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/enumclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already the alias for enum TargetKind")
}

func TestAnalyzeRejectsAClassOverrideOnSomethingThatIsNotARecord(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/strayclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Queries declares //bt:class Lookups")
	assert.Contains(t, err.Error(), "does not project it as a record")
}
