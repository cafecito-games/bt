// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func TestSwarmProfileKeepsStanceEnumAlongsideOpaqueCodec(t *testing.T) {
	registry, err := NewRegistry()
	require.NoError(t, err)
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	wire, err := json.Marshal(spec)
	require.NoError(t, err)
	var published bt.LuaLeafAPISpec
	require.NoError(t, json.Unmarshal(wire, &published))
	repeated, err := bt.BuildLuaProfile(published)
	require.NoError(t, err)
	assert.Equal(t, profile, repeated)
	order := profile.Types["Context"].Fields["order"].Type.Function
	require.NotNil(t, order)
	assert.ElementsMatch(t, []analysis.Type{
		analysis.LiteralType("hold"), analysis.LiteralType("advance"), analysis.LiteralType("withdraw"),
	}, order.Params[0].Type.Union)
}

func TestSwarmLeafContextsAcrossTiers(t *testing.T) {
	t.Parallel()
	registry, err := NewRegistry()
	require.NoError(t, err)
	base, err := registry.LoadTreeSet(townFS, "trees", "lua")
	require.NoError(t, err)
	documents, err := readTreeDocuments("overlay")
	require.NoError(t, err)
	veteran, err := base.Overlay(documents, bt.CompileOptions{})
	require.NoError(t, err)
	require.Equal(t, []string{"scout"}, base.LuaLeafTrees("lua:track"))
	require.Equal(t, []string{"archer", "commander", "scout"}, veteran.LuaLeafTrees("lua:track"))

	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	wire, err := json.Marshal(profile)
	require.NoError(t, err)
	validated, err := analysis.LoadProfile(wire)
	require.NoError(t, err)
	for _, tier := range []struct {
		name string
		set  *bt.TreeSet[Town, *World, EntityParams]
	}{{"base", base}, {"veteran", veteran}} {
		for _, leaf := range tier.set.LuaLeafDescriptors() {
			trees := tier.set.LuaLeafTrees(leaf.Type)
			require.NotEmpty(t, trees, leaf.Type)
			for _, tree := range trees {
				t.Run(tier.name+"/"+tree+"/"+leaf.Type, func(t *testing.T) {
					document, err := tier.set.LuaDocumentContext(leaf.Type, tree)
					require.NoError(t, err)
					data, err := json.Marshal(document)
					require.NoError(t, err)
					context, err := validated.LoadContext(data)
					require.NoError(t, err)
					result, err := analysis.Diagnose(leaf.Source, context, analysis.DiagnoseOptions{})
					require.NoError(t, err)
					require.Empty(t, result.Diagnostics)
				})
			}
		}
	}

	// Only the overlay's commander uses track with the custom stance codec.
	document, err := veteran.LuaDocumentContext("lua:track", "commander")
	require.NoError(t, err)
	assert.Equal(t, analysis.DynamicType(), document.Keys["Shared"]["posture"])
	assert.Equal(t, analysis.NamedType(analysis.TypeString), document.Keys["State"]["last_contact"])
	assert.Equal(t, analysis.NamedType(analysis.TypeInteger), document.Fields["Args"]["sweep_at"].Type)
	context, err := validated.ValidateContext(document)
	require.NoError(t, err)
	track, ok := veteran.LuaLeafDescriptor("lua:track")
	require.True(t, ok)
	edited := bytes.Replace(track.Source, []byte(`"last_contact"`), []byte(`"last_contat"`), 1)
	result, err := analysis.Diagnose(edited, context, analysis.DiagnoseOptions{})
	require.NoError(t, err)
	require.Len(t, result.Diagnostics, 1)
	finding := result.Diagnostics[0]
	require.Equal(t, analysis.CodeArgumentType, finding.Code)
	assert.Equal(t, analysis.Range{
		Start: analysis.Position{Line: 9, Character: 18},
		End:   analysis.Position{Line: 9, Character: 31},
	}, finding.Range)
	assert.Equal(t, "last_contact", finding.Data.(analysis.ArgumentTypeData).Suggestion)
}
