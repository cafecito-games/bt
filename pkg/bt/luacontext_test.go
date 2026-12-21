// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func loadLuaDocument(t *testing.T, profile analysis.Profile, document analysis.DocumentContext) *analysis.ValidatedContext {
	t.Helper()
	profileData, err := json.Marshal(profile)
	require.NoError(t, err)
	validated, err := analysis.LoadProfile(profileData)
	require.NoError(t, err)
	data, err := json.Marshal(document)
	require.NoError(t, err)
	context, err := validated.LoadContext(data)
	require.NoError(t, err)
	assert.Equal(t, document, context.Context())
	return context
}

func checkLuaStatement(t *testing.T, context *analysis.ValidatedContext, statement string, want analysis.DiagnosticCode) {
	t.Helper()
	source := "return function(w, options)\n" + statement + "\nreturn \"success\" end"
	report, err := analysis.Diagnose([]byte(source), context, analysis.DiagnoseOptions{})
	require.NoError(t, err)
	if want == "" {
		assert.Empty(t, report.Diagnostics, statement)
		return
	}
	require.Len(t, report.Diagnostics, 1, statement)
	assert.Equal(t, want, report.Diagnostics[0].Code, statement)
}

func TestLuaDocumentContextFromSentryDeclarations(t *testing.T) {
	registry := profileRegistry(t)
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	read := func(filename string) []byte {
		data, err := os.ReadFile("../../examples/sentry/" + filename)
		require.NoError(t, err)
		return data
	}
	tree, err := bt.DecodeLuaTreeDeclarations(read("sentry.json"), "sentry.json")
	require.NoError(t, err)
	assert.Equal(t, []string{"lua:patrol", "lua:raise-alert"}, tree.LuaLeafTypes())
	contextFor := func(name string) *analysis.ValidatedContext {
		leaf, err := bt.DecodeLuaLeafManifest(read("lua/"+name+".json"), name+".json")
		require.NoError(t, err)
		assert.Equal(t, name+".lua", leaf.SourceName)
		assert.Nil(t, leaf.Source)
		leaf.Source = []byte("return function(")
		document, err := registry.LuaDocumentContext(leaf, tree)
		require.NoError(t, err)
		return loadLuaDocument(t, profile, document)
	}
	patrol, alert := contextFor("patrol"), contextFor("raise-alert")
	checkLuaStatement(t, alert, `w.blackboard.set("alert_level", options.threshold)`, "")
	checkLuaStatement(t, patrol, `w.blackboard.custom.set("alert_level", w.state.get("steps"))`, "")
	checkLuaStatement(t, patrol, `local n = options.threshold`, analysis.CodeUnknownMember)
	checkLuaStatement(t, alert, `local n = options.threshol`, analysis.CodeUnknownMember)
	checkLuaStatement(t, alert, `w.state.clear("steps")`, analysis.CodeArgumentType)
	checkLuaStatement(t, patrol, `w.state.get("stesp")`, analysis.CodeArgumentType)
	checkLuaStatement(t, patrol, `w.blackboard.custom.get("alert_levl")`, analysis.CodeArgumentType)
	checkLuaStatement(t, patrol, `w.blackboard.get("steps")`, analysis.CodeArgumentType)
	checkLuaStatement(t, patrol, `w.state.set("alert_level", 1)`, analysis.CodeArgumentType)
}

func TestLuaDocumentContextMemoryPolicies(t *testing.T) {
	for _, policy := range []bt.MemoryPolicy{bt.MemoryPolicyStrict, bt.MemoryPolicyBoundedDynamic} {
		t.Run(policy.String(), func(t *testing.T) {
			registry := profileRegistry(t)
			bridge, err := registry.LuaBridge()
			require.NoError(t, err)
			bridge.WithMemoryPolicy(policy)
			profile, err := registry.LuaProfile()
			require.NoError(t, err)
			leaf := bt.LuaLeafDescriptor{Type: "lua:watch", APIVersion: 1, StateKeys: []bt.MemoryKeyDeclaration{{Name: "flag", Type: "bool"}}}
			tree := &bt.TreeDocument{SchemaVersion: 1, Name: "watch", Root: &bt.NodeSpec{Type: leaf.Type},
				SharedBlackboardKeys: []bt.MemoryKeyDeclaration{{Name: "flag", Type: "int64"}}}
			document, err := registry.LuaDocumentContext(leaf, tree)
			require.NoError(t, err)
			context := loadLuaDocument(t, profile, document)
			assert.Equal(t, analysis.OptionalType(analysis.ValueOfType("key")), profile.Types["State"].Fields["get"].Type.Function.Returns[0])
			for _, valid := range []string{
				`w.state.set("flag", true)`, `w.blackboard.set("flag", 1)`,
				`w.state.set("flag", nil)`, `w.blackboard.custom.set("flag", nil)`,
				`w.blackboard.clear("flag")`, `w.state.clear("flag")`,
			} {
				checkLuaStatement(t, context, valid, "")
			}
			for _, invalid := range []string{`w.state.set("flag", 1)`, `w.blackboard.custom.set("flag", false)`, `w.blackboard.set("flag", "bad")`} {
				checkLuaStatement(t, context, invalid, analysis.CodeArgumentType)
			}
			var unknown analysis.DiagnosticCode
			if policy == bt.MemoryPolicyStrict {
				unknown = analysis.CodeArgumentType
			}
			for _, call := range []string{`w.state.get("extra")`, `w.blackboard.custom.set("extra", 3)`, `w.blackboard.clear("extra")`} {
				checkLuaStatement(t, context, call, unknown)
			}
		})
	}
}

func TestLuaDocumentContextHostKeysAndCodecs(t *testing.T) {
	registry := newECSRegistry(t)
	bridge, err := registry.LuaBridge()
	require.NoError(t, err)
	bridge.WithMemoryPolicy(bt.MemoryPolicyBoundedDynamic)
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	leaf := bt.LuaLeafDescriptor{Type: "lua:host", APIVersion: 1, StateKeys: []bt.MemoryKeyDeclaration{{Name: "target", Type: "entity_ref"}}}
	document, err := bt.BuildLuaDocumentContext(spec, leaf, nil)
	require.NoError(t, err)
	assert.Equal(t, analysis.DynamicType(), document.Keys["State"]["target"])
	assert.NotContains(t, document.Keys, "Shared")
	assert.Equal(t, map[string]analysis.Type{
		"alerted": analysis.NamedType(analysis.TypeBoolean), "waypoint": analysis.NamedType(analysis.TypeInteger),
		"note": analysis.NamedType(analysis.TypeString),
	}, document.Keys["Host"])
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	context := loadLuaDocument(t, profile, document)
	checkLuaStatement(t, context, `w.blackboard.set("waypoint", w.blackboard.home_x)`, "")
	checkLuaStatement(t, context, `w.blackboard.set("home_x", 1)`, analysis.CodeArgumentType)
	checkLuaStatement(t, context, `w.blackboard.set("has_target", true)`, analysis.CodeArgumentType)
	checkLuaStatement(t, context, `w.blackboard.set("waypoint", nil)`, analysis.CodeArgumentType)
	checkLuaStatement(t, context, `w.blackboard.set("waypoint", true)`, analysis.CodeArgumentType)
	checkLuaStatement(t, context, `w.blackboard.get("waypoint")`, analysis.CodeUnknownMember)
	checkLuaStatement(t, context, `w.blackboard.custom.set("home_x", nil)`, "")
	for index := range spec.MemoryValueTypes {
		if spec.MemoryValueTypes[index].Type == "entity_ref" {
			spec.MemoryValueTypes[index].LuaType = "string"
		}
	}
	document, err = bt.BuildLuaDocumentContext(spec, leaf, nil)
	require.NoError(t, err)
	assert.Equal(t, analysis.NamedType(analysis.TypeString), document.Keys["State"]["target"])
	profile, err = bt.BuildLuaProfile(spec)
	require.NoError(t, err)
	context = loadLuaDocument(t, profile, document)
	checkLuaStatement(t, context, `w.state.set("target", 42)`, analysis.CodeArgumentType)
}

func TestLuaDocumentContextEffectiveTrees(t *testing.T) {
	registry := profileRegistry(t)
	leaf := bt.LuaLeafDescriptor{Type: "lua:watch", APIVersion: 1, SourceName: "shared.lua", Source: []byte(`return function() return "success" end`)}
	unused := leaf
	unused.Type = "lua:unused"
	base, err := registry.CompileTreeSet(map[string][]byte{
		"first":  []byte(`{"schema_version":1,"name":"z","root":{"type":"Sequence","children":[{"type":"lua:watch"},{"type":"lua:watch"}]}}`),
		"second": []byte(`{"schema_version":1,"name":"a","root":{"type":"lua:watch"},"shared_blackboard_keys":[{"name":"flag","type":"bool"}]}`),
	}, bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf, unused}, SharedBlackboardKeys: map[string][]bt.MemoryKeyDeclaration{
		"first": {{Name: "flag", Type: "int64"}},
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "z"}, base.LuaLeafTrees(leaf.Type))
	_, err = base.LuaDocumentContext(leaf.Type, "")
	require.ErrorContains(t, err, "a, z")
	_, err = base.LuaDocumentContext(leaf.Type, "missing")
	require.ErrorContains(t, err, "unknown tree")
	_, err = base.LuaDocumentContext("shared.lua", "a")
	require.ErrorContains(t, err, "unknown Lua leaf")
	_, err = base.LuaDocumentContext(unused.Type, "a")
	require.ErrorContains(t, err, "does not reference")
	standalone, err := base.LuaDocumentContext(unused.Type, "")
	require.NoError(t, err)
	assert.NotContains(t, standalone.Keys, "Shared")
	a, err := base.LuaDocumentContext(leaf.Type, "a")
	require.NoError(t, err)
	z, err := base.LuaDocumentContext(leaf.Type, "z")
	require.NoError(t, err)
	assert.Equal(t, analysis.TypeBoolean, a.Keys["Shared"]["flag"].Name)
	assert.Equal(t, analysis.TypeInteger, z.Keys["Shared"]["flag"].Name)
	overlay, err := base.Overlay(map[string][]byte{
		"replacement": []byte(`{"schema_version":1,"name":"z","root":{"type":"lua:unused"}}`),
	}, bt.CompileOptions{})
	require.NoError(t, err)
	replaced, err := overlay.LuaDocumentContext(unused.Type, "")
	require.NoError(t, err)
	assert.Contains(t, replaced.Keys, "Shared")
	assert.Empty(t, replaced.Keys["Shared"])
	only, err := overlay.LuaDocumentContext(leaf.Type, "")
	require.NoError(t, err)
	assert.Equal(t, a, only)
	delete(z.Keys["Shared"], "flag")
	original, err := base.LuaDocumentContext(leaf.Type, "z")
	require.NoError(t, err)
	assert.Equal(t, analysis.TypeInteger, original.Keys["Shared"]["flag"].Name)
}

func TestLuaDocumentContextStableTypedArguments(t *testing.T) {
	registry := profileRegistry(t)
	require.NoError(t, registry.RegisterEnum(bt.EnumSpec{Name: "mode", Values: []bt.EnumValue{{Value: "hold"}, {Value: "go"}}}))
	leaf := bt.LuaLeafDescriptor{Type: "lua:watch", APIVersion: 1,
		Params: []bt.LuaLeafParamDescriptor{
			{Name: "a", Kind: "int32"}, {Name: "b", Kind: "int64"}, {Name: "c", Kind: "float32"}, {Name: "d", Kind: "float64"},
			{Name: "e", Kind: "bool"}, {Name: "f", Kind: "string"}, {Name: "g", Kind: "enum", EnumRef: "mode"}, {Name: "h", Kind: "string", EnumRef: "mode"},
		},
		StateKeys: []bt.MemoryKeyDeclaration{{Name: "tries", Type: "int32"}, {Name: "label", Type: "string"}},
	}
	tree := &bt.TreeDocument{SchemaVersion: 1, Name: "watch", Root: &bt.NodeSpec{Type: leaf.Type},
		SharedBlackboardKeys: []bt.MemoryKeyDeclaration{{Name: "lit", Type: "bool"}, {Name: "distance", Type: "float64"}}}
	document, err := registry.LuaDocumentContext(leaf, tree)
	require.NoError(t, err)
	enum := analysis.UnionType(analysis.LiteralType("hold"), analysis.LiteralType("go"))
	assert.Equal(t, map[string]analysis.ContextField{
		"a": {Type: analysis.NamedType(analysis.TypeInteger)}, "b": {Type: analysis.NamedType(analysis.TypeInteger)},
		"c": {Type: analysis.NamedType(analysis.TypeNumber)}, "d": {Type: analysis.NamedType(analysis.TypeNumber)},
		"e": {Type: analysis.NamedType(analysis.TypeBoolean)}, "f": {Type: analysis.NamedType(analysis.TypeString)},
		"g": {Type: enum}, "h": {Type: enum},
	}, document.Fields["Args"])
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	loadLuaDocument(t, profile, document)
	want, err := json.Marshal(document)
	require.NoError(t, err)
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	slices.Reverse(spec.MemoryValueTypes)
	slices.Reverse(leaf.Params)
	slices.Reverse(leaf.StateKeys)
	slices.Reverse(tree.SharedBlackboardKeys)
	reordered, err := bt.BuildLuaDocumentContext(spec, leaf, tree)
	require.NoError(t, err)
	got, err := json.Marshal(reordered)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestLuaDocumentContextRejectsInvalidDeclarations(t *testing.T) {
	registry := profileRegistry(t)
	bridge, err := registry.LuaBridge()
	require.NoError(t, err)
	bridge.WithMaxStateKeys(2).WithMaxSharedKeys(1)
	for _, test := range []struct {
		reason string
		change func(*bt.LuaLeafDescriptor)
	}{
		{"native node type", func(d *bt.LuaLeafDescriptor) { d.Type = "Sequence" }},
		{"api_version", func(d *bt.LuaLeafDescriptor) { d.APIVersion++ }},
		{"duplicate parameter", func(d *bt.LuaLeafDescriptor) { d.Params = append(d.Params, d.Params[0]) }},
		{"unknown enum_ref", func(d *bt.LuaLeafDescriptor) {
			d.Params[0] = bt.LuaLeafParamDescriptor{Name: "name", Kind: "enum", EnumRef: "missing"}
		}},
		{"requires non-empty enum_ref", func(d *bt.LuaLeafDescriptor) { d.Params[0].Kind = "enum" }},
		{"duplicate memory key", func(d *bt.LuaLeafDescriptor) { d.StateKeys = append(d.StateKeys, d.StateKeys[0]) }},
		{"default value type", func(d *bt.LuaLeafDescriptor) { d.StateKeys[0].Default = bt.BoolMemoryValue(true) }},
		{"unsupported memory value type", func(d *bt.LuaLeafDescriptor) { d.StateKeys[0].Type = "missing" }},
		{"maximum allowed is 2", func(d *bt.LuaLeafDescriptor) { d.StateKeys = make([]bt.MemoryKeyDeclaration, 3) }},
	} {
		t.Run(test.reason, func(t *testing.T) {
			leaf := bt.LuaLeafDescriptor{Type: "lua:watch", APIVersion: 1, Params: []bt.LuaLeafParamDescriptor{{Name: "name", Kind: "string"}}, StateKeys: []bt.MemoryKeyDeclaration{{Name: "steps", Type: "int32"}}}
			test.change(&leaf)
			document, err := registry.LuaDocumentContext(leaf, nil)
			require.ErrorContains(t, err, test.reason)
			assert.Zero(t, document)
			runtimeErr := registry.ValidateLuaLeaf(leaf)
			require.EqualError(t, runtimeErr, err.Error())
		})
	}
	leaf := bt.LuaLeafDescriptor{Type: "lua:watch", APIVersion: 1}
	tree := &bt.TreeDocument{SchemaVersion: 1, Name: "watch", Root: &bt.NodeSpec{Type: leaf.Type},
		SharedBlackboardKeys: []bt.MemoryKeyDeclaration{{Name: "BAD", Type: "bool"}}}
	_, err = registry.LuaDocumentContext(leaf, tree)
	require.ErrorContains(t, err, "BAD")
	tree.SharedBlackboardKeys = make([]bt.MemoryKeyDeclaration, 2)
	_, err = registry.LuaDocumentContext(leaf, tree)
	require.ErrorContains(t, err, "maximum allowed is 1")
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	spec.MemoryPolicy = "unknown"
	_, err = bt.BuildLuaDocumentContext(spec, leaf, nil)
	require.ErrorContains(t, err, "memory_policy")
}

func TestLuaDeclarationReadersRejectInvalidJSON(t *testing.T) {
	for _, raw := range []string{
		`{"source_file":"../escape.lua"}`, `{"source_file":"x.lua","SOURCE_FILE":"y.lua"}`,
		`{"source_file":"x.lua","unknown":1}`, `{"source_file":"x.lua"}{}`, `{"source_file":"x.lua","params":null}`,
	} {
		_, err := bt.DecodeLuaLeafManifest([]byte(raw), "watch.json")
		require.Error(t, err, raw)
	}
	for _, raw := range []string{
		`{"name":"x","schema_version":2,"root":{}}`, `{"schema_version":1,"name":"x"}`,
		`{"name":"x","schema_version":1,"root":{"type":"x","type":"y"}}`,
		`{"name":"x","schema_version":1,"root":{"type":"x"},"extra":true}`,
	} {
		_, err := bt.DecodeLuaTreeDeclarations([]byte(raw), "tree.json")
		require.Error(t, err, raw)
	}
}
