// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen_test

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/examples/codegen"
	"github.com/cafecito-games/bt/pkg/bt"
)

func TestGeneratedLuaProfileSharesObservedAndNestedTypes(t *testing.T) {
	registry, err := codegen.NewRegistry()
	require.NoError(t, err)
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	data, err := json.Marshal(spec)
	require.NoError(t, err)
	var published bt.LuaLeafAPISpec
	require.NoError(t, json.Unmarshal(data, &published))
	repeated, err := bt.BuildLuaProfile(published)
	require.NoError(t, err)
	assert.Equal(t, profile, repeated)
	fields := profile.Types["Context"].Fields
	observed := analysis.NamedType("Observed")
	assert.Equal(t, analysis.ListType(observed), fields["visible"].Type.Function.Returns[0])
	assert.Equal(t, analysis.OptionalType(observed), fields["observe"].Type.Function.Returns[0])
	assert.Equal(t, analysis.ListType(analysis.NamedType("Effect")), profile.Types["Observed"].Fields["effects"].Type)
	assert.Equal(t, analysis.NamedType("EffectFilter"), fields["boost_unless"].Type.Function.Params[1].Type)
	assert.Equal(t, analysis.OptionalType(analysis.NamedType("ModifierFilter")), profile.Types["EffectFilter"].Fields["modifier"].Type)
	assert.Equal(t, []string{"movement"}, fields["retreat"].Effects)
	assert.True(t, fields["retreat"].Type.Function.Params[0].Optional)

	wire, err := json.Marshal(profile)
	require.NoError(t, err)
	validated, err := analysis.LoadProfile(wire)
	require.NoError(t, err)
	document, err := registry.LuaDocumentContext(scoutDescriptor(), nil)
	require.NoError(t, err)
	context, err := validated.ValidateContext(document)
	require.NoError(t, err)
	const prefix = "nearest."
	offset := bytes.Index(scoutLeaf, []byte(prefix))
	require.GreaterOrEqual(t, offset, 0)
	syntax, err := analysis.ParseSyntax(scoutLeaf, analysis.SyntaxOptions{})
	require.NoError(t, err)
	view, err := analysis.Analyze(syntax, context, analysis.SemanticOptions{})
	require.NoError(t, err)
	list, err := view.Completion(offset+len(prefix), analysis.CompletionOptions{})
	require.NoError(t, err)
	var labels []string
	for _, item := range list.Items {
		labels = append(labels, item.Label)
	}
	assert.Contains(t, labels, "ref")
}

//go:embed lua/escalate.lua
var escalateLeaf []byte

func TestGeneratedLeafDiagnostics(t *testing.T) {
	t.Parallel()
	registry, err := codegen.NewRegistry()
	require.NoError(t, err)
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	validated, err := analysis.ValidateProfile(profile)
	require.NoError(t, err)

	leaf := func(name string, source []byte) bt.LuaLeafDescriptor {
		return bt.LuaLeafDescriptor{
			Type: "lua:" + name, APIVersion: bt.LuaLeafAPIVersion, Source: source, SourceName: "lua/" + name + ".lua",
		}
	}
	for _, test := range []struct {
		descriptor            bt.LuaLeafDescriptor
		original, replacement string
		code                  analysis.DiagnosticCode
		suggestion            string
		line, start, end      int
	}{
		{scoutDescriptor(), "nearest.ref", "nearest.reff", analysis.CodeUnknownMember, "ref", 12, 38, 42},
		{leaf("guard", guardLeaf), `"speed"`, `"speeed"`, analysis.CodeArgumentType, "speed", 16, 23, 31},
		{leaf("rally", rallyLeaf), "leader_ref", "leader_reff", analysis.CodeUnknownMember, "leader_ref", 5, 19, 30},
		{leaf("escalate", escalateLeaf), `"success"`, `"succesz"`, analysis.CodeReturnType, "success", 17, 11, 20},
	} {
		t.Run(test.descriptor.SourceName, func(t *testing.T) {
			document, err := registry.LuaDocumentContext(test.descriptor, nil)
			require.NoError(t, err)
			data, err := json.Marshal(document)
			require.NoError(t, err)
			context, err := validated.LoadContext(data)
			require.NoError(t, err)
			source := test.descriptor.Source
			clean, err := analysis.Diagnose(source, context, analysis.DiagnoseOptions{})
			require.NoError(t, err)
			require.Empty(t, clean.Diagnostics)

			edited := bytes.Replace(source, []byte(test.original), []byte(test.replacement), 1)
			result, err := analysis.Diagnose(edited, context, analysis.DiagnoseOptions{})
			require.NoError(t, err)
			require.Len(t, result.Diagnostics, 1)
			finding := result.Diagnostics[0]
			require.Equal(t, test.code, finding.Code)
			assert.Equal(t, analysis.Range{
				Start: analysis.Position{Line: test.line, Character: test.start},
				End:   analysis.Position{Line: test.line, Character: test.end},
			}, finding.Range)
			switch detail := finding.Data.(type) {
			case analysis.UnknownMemberData:
				assert.Equal(t, test.suggestion, detail.Suggestion)
			case analysis.ArgumentTypeData:
				assert.Equal(t, test.suggestion, detail.Suggestion)
			case analysis.ReturnTypeData:
				assert.Equal(t, test.suggestion, detail.Suggestion)
			default:
				t.Fatalf("unexpected diagnostic data %#v", detail)
			}
		})
	}
}
