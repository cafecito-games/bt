// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func profileRegistry(t *testing.T, names ...string) *bt.Registry[bt.Empty, bt.Empty, bt.Empty] {
	t.Helper()
	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
	for _, name := range names {
		bridge.Field(name, bt.LuaFieldDoc{Type: "int32"}, luascript.Int(0),
			func(*bt.LuaSession[bt.Empty, bt.Empty]) luascript.Value { panic("field invoked") })
	}
	return bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)
}

func TestLuaProfileDeterministicRoundTrip(t *testing.T) {
	for _, names := range [][]string{nil, {"hp", "score"}, {"score", "hp"}} {
		registry := profileRegistry(t, names...)
		profile, err := registry.LuaProfile()
		require.NoError(t, err)
		assert.Equal(t, bt.DefaultLuaMaxSourceBytes, profile.Compile.MaxSourceBytes)
		assert.Empty(t, profile.Chunk.Entry.ForbidEffects)
		spec, err := registry.LuaLeafAPIMetadata()
		require.NoError(t, err)
		repeated, err := bt.BuildLuaProfile(spec)
		require.NoError(t, err)
		assert.Equal(t, profile, repeated)
		wire, err := json.Marshal(profile)
		require.NoError(t, err)
		validated, err := analysis.LoadProfile(wire)
		require.NoError(t, err)
		again, err := json.Marshal(validated.Profile())
		require.NoError(t, err)
		assert.Equal(t, wire, again)
		if len(names) > 0 {
			ordered, err := profileRegistry(t, "hp", "score").LuaProfile()
			require.NoError(t, err)
			want, err := json.Marshal(ordered)
			require.NoError(t, err)
			assert.Equal(t, want, wire)
		}
	}
}

func TestLuaProfileBindsFunctionByPosition(t *testing.T) {
	profile, err := profileRegistry(t).LuaProfile()
	require.NoError(t, err)
	validated, err := analysis.ValidateProfile(profile)
	require.NoError(t, err)
	document := analysis.EmptyDocumentContext()
	document.Fields = map[string]map[string]analysis.ContextField{
		"Args": {"threshold": {Type: analysis.NamedType(analysis.TypeInteger)}},
	}
	context, err := validated.ValidateContext(document)
	require.NoError(t, err)
	for _, source := range []string{
		`return function(world, options) if world.tick > options.threshold then return "success" end return "running" end`,
		`local function run(w, o) if w.tick > o.threshold then return "running" end return "failure" end return run`,
		`return function(world) return "success" end`,
	} {
		result, err := analysis.Diagnose([]byte(source), context, analysis.DiagnoseOptions{})
		require.NoError(t, err)
		assert.Empty(t, result.Diagnostics)
	}
	const typo = `"sucess"` //nolint:misspell // A deliberate status typo in the leaf.
	const bad = "return function(world, settings)\n local x = world.staet\n local y = settings.threshol\n return " + typo + "\nend"
	result, err := analysis.Diagnose([]byte(bad), context, analysis.DiagnoseOptions{})
	require.NoError(t, err)
	require.Len(t, result.Diagnostics, 3)
	for i, name := range []string{"staet", "threshol", typo} {
		d := result.Diagnostics[i]
		assert.Equal(t, name, bad[d.Span.Start:d.Span.End])
		assert.Equal(t, i+1, d.Range.Start.Line)
	}
	assert.Equal(t, analysis.CodeUnknownMember, result.Diagnostics[0].Code)
	assert.Equal(t, analysis.CodeUnknownMember, result.Diagnostics[1].Code)
	assert.Equal(t, analysis.CodeReturnType, result.Diagnostics[2].Code)
}

func TestLuaProfileDotCallLiteralsAndArity(t *testing.T) {
	spec, err := profileRegistry(t).LuaLeafAPIMetadata()
	require.NoError(t, err)
	spec.ContextFields = append(spec.ContextFields, bt.LuaFieldDoc{
		Name: "orders", Type: "table", Description: "Squad orders.",
		Fields: []bt.LuaFieldDoc{{Name: "issue", Type: "function"}},
	})
	spec.ParameterEnums = []bt.EnumSpec{{Name: "stance", Values: []bt.EnumValue{{Value: "hold"}, {Value: "go"}}}}
	spec.Actions = []bt.LuaActionDoc{{
		Name: "orders.issue", Channel: "orders", Returns: "bool", Description: "Issue an order.",
		Parameters: []bt.LuaFunctionParamDoc{
			{Name: "stance", Type: "stance", Description: "Choose one."},
			{Name: "target", Type: "string", Nullable: true},
			{Name: "count", Type: "int32", Optional: true},
		},
	}}
	profile, err := bt.BuildLuaProfile(spec)
	require.NoError(t, err)
	issue := profile.Types["Orders"].Fields["issue"]
	assert.Equal(t, []string{"orders"}, issue.Effects)
	assert.Contains(t, issue.Documentation, "Issue an order.")
	assert.Contains(t, issue.Documentation, "Choose one.")
	assert.Equal(t, "Squad orders.", profile.Types["Context"].Fields["orders"].Documentation)
	validated, err := analysis.ValidateProfile(profile)
	require.NoError(t, err)
	context, err := validated.ValidateContext(analysis.EmptyDocumentContext())
	require.NoError(t, err)
	for _, tc := range []struct {
		args string
		code analysis.DiagnosticCode
	}{
		{`"go", nil`, ""},
		{`"hold", "a", 1`, ""},
		{`"hold"`, analysis.CodeArgumentCount},
		{`"bad", nil`, analysis.CodeArgumentType},
	} {
		source := `return function(w) w.orders.issue(` + tc.args + `) return "success" end`
		result, err := analysis.Diagnose([]byte(source), context, analysis.DiagnoseOptions{})
		require.NoError(t, err)
		if tc.code == "" {
			assert.Empty(t, result.Diagnostics)
		} else {
			require.Len(t, result.Diagnostics, 1)
			assert.Equal(t, tc.code, result.Diagnostics[0].Code)
		}
	}

	const source = `return function(w) w.orders.issue("", nil) return "running" end`
	syntax, err := analysis.ParseSyntax([]byte(source), analysis.SyntaxOptions{})
	require.NoError(t, err)
	view, err := analysis.Analyze(syntax, context, analysis.SemanticOptions{})
	require.NoError(t, err)
	list, err := view.Completion(strings.Index(source, `""`)+1, analysis.CompletionOptions{})
	require.NoError(t, err)
	var labels []string
	for _, item := range list.Items {
		labels = append(labels, item.Label)
	}
	assert.Equal(t, []string{`"hold"`, `"go"`}, labels)
}

func TestLuaProfileRejectsInvalidDeclarations(t *testing.T) {
	for _, tc := range []struct {
		path   string
		change func(*bt.LuaLeafAPISpec)
	}{
		{"api_version", func(s *bt.LuaLeafAPISpec) { s.APIVersion++ }},
		{"tree_schema_version", func(s *bt.LuaLeafAPISpec) { s.TreeSchemaVersion++ }},
		{"max_source_bytes", func(s *bt.LuaLeafAPISpec) { s.Limits.MaxSourceBytes = -1 }},
		{"missing", func(s *bt.LuaLeafAPISpec) { s.Actions = []bt.LuaActionDoc{{Name: "missing.run", Returns: "bool"}} }},
		{"scan.result", func(s *bt.LuaLeafAPISpec) {
			s.Queries = append(s.Queries,
				bt.LuaFunctionDoc{Name: "scan", Returns: "table", ReturnFields: candidateFieldDocs()},
				bt.LuaFunctionDoc{Name: "scan.result.hidden", Returns: "bool"})
		}},
		{"state.get", func(s *bt.LuaLeafAPISpec) { s.Actions = []bt.LuaActionDoc{{Name: "state.get", Returns: "bool"}} }},
		{"tick", func(s *bt.LuaLeafAPISpec) {
			s.ContextFields = append(s.ContextFields, bt.LuaFieldDoc{Name: "tick", Type: "integer"})
		}},
		{"bad.result", func(s *bt.LuaLeafAPISpec) { s.Actions = []bt.LuaActionDoc{{Name: "bad", Returns: "typo|nil"}} }},
		{"bad.value", func(s *bt.LuaLeafAPISpec) {
			s.Actions = []bt.LuaActionDoc{{Name: "bad", Returns: "bool", Parameters: []bt.LuaFunctionParamDoc{{Name: "value", Type: "unknown"}}}}
		}},
		{"state", func(s *bt.LuaLeafAPISpec) {
			s.ParameterEnums = []bt.EnumSpec{{Name: "state", Values: []bt.EnumValue{{Value: "ok"}}}}
		}},
		{"stance", func(s *bt.LuaLeafAPISpec) {
			s.ParameterEnums = []bt.EnumSpec{{Name: "stance", Values: []bt.EnumValue{{Value: "x"}, {Value: "x"}}}}
		}},
		{"broken", func(s *bt.LuaLeafAPISpec) {
			s.ContextFields = append(s.ContextFields, bt.LuaFieldDoc{Name: "broken", Type: "string", Fields: candidateFieldDocs()})
		}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			spec, err := profileRegistry(t).LuaLeafAPIMetadata()
			require.NoError(t, err)
			tc.change(&spec)
			profile, err := bt.BuildLuaProfile(spec)
			require.ErrorContains(t, err, tc.path)
			assert.Zero(t, profile)
		})
	}
}

func TestLuaProfileListsAndSharedClasses(t *testing.T) {
	spec, err := profileRegistry(t).LuaLeafAPIMetadata()
	require.NoError(t, err)
	spec.ContextFields = append(spec.ContextFields,
		bt.LuaFieldDoc{Name: "slots", Type: "list<int32>"},
		bt.LuaFieldDoc{Name: "targets", Type: "list<table>", Class: "Candidate", Fields: candidateFieldDocs()},
	)
	spec.Queries = append(spec.Queries,
		bt.LuaFunctionDoc{Name: "scores", Returns: "list<float64>"},
		bt.LuaFunctionDoc{Name: "closest", Returns: "table|nil", ReturnClass: "Candidate", ReturnFields: candidateFieldDocs()},
	)
	profile, err := bt.BuildLuaProfile(spec)
	require.NoError(t, err)
	fields := profile.Types["Context"].Fields
	assert.NotContains(t, fields, "emit")
	assert.Equal(t, analysis.ListType(analysis.NamedType("integer")), fields["slots"].Type)
	assert.Equal(t, analysis.ListType(analysis.NamedType("number")), fields["scores"].Type.Function.Returns[0])
	assert.Equal(t, analysis.ListType(analysis.NamedType("Candidate")), fields["targets"].Type)
	assert.Equal(t, analysis.OptionalType(analysis.NamedType("Candidate")), fields["closest"].Type.Function.Returns[0])
	assert.Equal(t, analysis.OptionalType(analysis.NamedType("Step")), profile.Types["Candidate"].Fields["step"].Type)

	spec.Queries[len(spec.Queries)-1].ReturnFields[0].Type = "int32"
	profile, err = bt.BuildLuaProfile(spec)
	require.ErrorContains(t, err, "closest.result")
	assert.Zero(t, profile)
}

func TestLuaProfileMemoryCodecTypes(t *testing.T) {
	for _, tc := range []struct {
		codec bt.MemoryTypeCodec[ecsBlackboard, *ecsEnv]
		want  analysis.Type
	}{
		{entityRefCodec{}, analysis.DynamicType()},
		{namedRefCodec{}, analysis.NamedType("string")},
	} {
		bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]()
		require.NoError(t, bridge.RegisterMemoryType(tc.codec))
		bridge.Field("target", bt.LuaFieldDoc{Type: "entity_ref"}, luascript.Nil(),
			func(*bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value { panic("field invoked") })
		registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)
		profile, err := registry.LuaProfile()
		require.NoError(t, err)
		assert.Equal(t, tc.want, profile.Types["Context"].Fields["target"].Type)
		wire, err := json.Marshal(profile)
		require.NoError(t, err)
		assert.NotContains(t, string(wire), "entity_ref")
		spec, err := registry.LuaLeafAPIMetadata()
		require.NoError(t, err)
		spec.MemoryValueTypes[len(spec.MemoryValueTypes)-1].LuaType = "strng"
		profile, err = bt.BuildLuaProfile(spec)
		require.ErrorContains(t, err, "memory_value_types.entity_ref.lua_type")
		assert.Zero(t, profile)
	}
}
