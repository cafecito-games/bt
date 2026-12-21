// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen_test

import (
	"bytes"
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
	context, err := validated.ValidateContext(analysis.EmptyDocumentContext())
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
	bad := bytes.Replace(scoutLeaf, []byte("nearest.ref"), []byte("nearest.reff"), 1)
	result, err := analysis.Diagnose(bad, context, analysis.DiagnoseOptions{})
	require.NoError(t, err)
	var members []string
	for _, d := range result.Diagnostics {
		if d.Code == analysis.CodeUnknownMember {
			members = append(members, string(bad[d.Span.Start:d.Span.End]))
		}
	}
	assert.Equal(t, []string{"reff"}, members)
}
