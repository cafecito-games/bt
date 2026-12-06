// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/examples/codegen"
	"github.com/cafecito-games/bt/pkg/bt"
)

// newBridge wires the generated registration onto a bridge whose environment
// is the host world, so each leaf invocation resolves its groups from session
// state rather than from a global.
func newBridge() *bt.LuaBridge[bt.Empty, *codegen.World] {
	bridge := bt.MustNewLuaBridge[bt.Empty, *codegen.World]()
	codegen.RegisterFields(bridge, codegen.NewFields)
	codegen.RegisterQueries(bridge, codegen.NewQueries)
	codegen.RegisterActions(bridge, codegen.NewActions)
	return bridge
}

func TestGeneratedSurfaceDrivesALuaLeaf(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, *codegen.World, bt.Empty]().SetLuaBridge(newBridge())

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:guard",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	local target = ctx.observe()
	if target == nil or target.distance > 3 then
		return "failure"
	end
	if ctx.self_hp < 40 then
		ctx.flee()
		return "success"
	end
	if not ctx.is_boosted("speed") then
		ctx.boost("speed")
	end
	return "running"
end
`),
	}

	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"guard.json": []byte(`{
			"schema_version": 1,
			"name": "guard",
			"root": { "type": "lua:guard", "label": "guard" }
		}`)},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	root := treeSet.MustBuild("guard", bt.Empty{})
	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)
	blackboard := &bt.Blackboard[bt.Empty]{}

	tick := func(world *codegen.World) bt.Status {
		return root.Tick(&bt.Tick[bt.Empty, *codegen.World]{
			Number: 1, Blackboard: blackboard, Env: world, Lua: runtime,
		})
	}

	// No target: the generated projection of a nil pointer reaches Lua as nil.
	assert.Equal(t, bt.Failure, tick(&codegen.World{SelfHP: 100}))

	// Healthy and close: the enum round-trips and the action stages a buff.
	healthy := &codegen.World{SelfHP: 100, Target: &codegen.Observed{Ref: "e1", HP: 50, Distance: 2}}
	assert.Equal(t, bt.Running, tick(healthy))
	assert.True(t, healthy.Boosted[codegen.StatSpeed], `ctx.boost("speed") should stage the buff`)

	// Wounded: the action commits when the leaf returns success.
	wounded := &codegen.World{SelfHP: 10, Target: &codegen.Observed{Ref: "e1", HP: 50, Distance: 1}}
	assert.Equal(t, bt.Success, tick(wounded))
	assert.Equal(t, []string{"flee"}, wounded.Actions)
}

func TestGeneratedSurfaceProducesEditorTypes(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, *codegen.World, bt.Empty]().SetLuaBridge(newBridge())
	require.NoError(t, codegen.RegisterSurfaceEnums(registry))

	definitions, err := registry.LuaDefinitions(bt.LuaDefinitionsOptions{})
	require.NoError(t, err)
	rendered := string(definitions)

	// A Go doc comment reaches the designer's editor as hover text.
	assert.Contains(t, rendered, "SelfHP is the acting entity's current health points.")
	// A pointer return types as nullable, carrying a class built from the struct.
	assert.Contains(t, rendered, "---@field observe fun(): BT.ObserveResult | nil")
	assert.Contains(t, rendered, "---@class BT.ObserveResult")
	// Struct field doc comments became field documentation.
	assert.Contains(t, rendered, "---@field has_line_of_sight boolean Whether a clear line of sight holds.")
	// The action is typed from its Go signature.
	assert.Contains(t, rendered, "---@field flee fun(): boolean")
	// A named Go string type with package-scope constants becomes a closed alias.
	assert.Contains(t, rendered, `---@alias BT.Stat "attack" | "defense" | "speed"`)
	assert.Contains(t, rendered, "---@field is_boosted fun(stat: BT.Stat): boolean")
}
