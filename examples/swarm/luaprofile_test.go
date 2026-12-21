// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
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
