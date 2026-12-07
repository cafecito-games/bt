// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

// TestLuaLeafParameterHonorsBinding verifies that a Lua leaf's declared
// parameter can be bound rather than authored as a literal, so one tree
// document serves entities whose tuning differs.
//
// A host porting a native node to a Lua leaf keeps the node's authored
// parameterization only if bind reaches the leaf. Both kinds compile through
// one compileParamMap, so this holds by construction, and the test pins it
// against a change that specializes either path.
func TestLuaLeafParameterHonorsBinding(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
	registry := bt.NewRegistry[bt.Empty, bt.Empty, bindParams]().SetLuaBridge(bridge)
	require.NoError(t, registry.RegisterInt32Binding("aggroRadius", func(params bindParams) int32 {
		return params.AggroRadius
	}))

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:report-radius",
		APIVersion: bt.LuaLeafAPIVersion,
		Params: []bt.LuaLeafParamDescriptor{
			{Name: "radius", Kind: bt.LuaLeafParamKindInt32},
		},
		Source: []byte(`
return function(ctx, args)
	-- A leaf cannot report a number, so it answers a question about one: the
	-- status encodes whether the bound radius arrived as the host resolved it.
	if args.radius == 7 then
		return "success"
	end
	if args.radius == 99 then
		return "running"
	end
	return "failure"
end
`),
	}

	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "bound-radius",
		"root": {"type": "lua:report-radius", "bind": {"radius": "aggroRadius"}}
	}`)

	set, err := registry.CompileTreeSet(
		map[string][]byte{"bound-radius.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)

	tick := func(params bindParams) bt.Status {
		root := set.MustBuild("bound-radius", params)
		return root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     1,
			Blackboard: bt.NewSimpleBlackboard(),
			Lua:        runtime,
		})
	}

	// One document, two entities: each leaf invocation sees its own mob's value.
	assert.Equal(t, bt.Success, tick(bindParams{AggroRadius: 7}))
	assert.Equal(t, bt.Running, tick(bindParams{AggroRadius: 99}))
	assert.Equal(t, bt.Failure, tick(bindParams{AggroRadius: 1}))
}

// TestLuaLeafBindingRejectsUnknownName verifies a Lua leaf's bind is validated
// against the registry's closed binding set, so a typo fails compilation rather
// than silently leaving the parameter at its zero value.
func TestLuaLeafBindingRejectsUnknownName(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
	registry := bt.NewRegistry[bt.Empty, bt.Empty, bindParams]().SetLuaBridge(bridge)
	require.NoError(t, registry.RegisterInt32Binding("aggroRadius", func(params bindParams) int32 {
		return params.AggroRadius
	}))

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:report-radius",
		APIVersion: bt.LuaLeafAPIVersion,
		Params:     []bt.LuaLeafParamDescriptor{{Name: "radius", Kind: bt.LuaLeafParamKindInt32}},
		Source:     []byte("return function(ctx, args) return \"success\" end\n"),
	}

	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "bound-radius",
		"root": {"type": "lua:report-radius", "bind": {"radius": "aggrRadius"}}
	}`)

	_, err := registry.CompileTreeSet(
		map[string][]byte{"bound-radius.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.Error(t, err)
	var unknown *bt.UnknownBindingError
	require.ErrorAs(t, err, &unknown)
	assert.Equal(t, "aggrRadius", unknown.Binding)
	assert.Contains(t, unknown.Known, "aggroRadius")
}

// bindParams carries the per-entity tuning a bound Lua leaf parameter resolves
// from.
type bindParams struct {
	AggroRadius int32
}
