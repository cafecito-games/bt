// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func TestBlackboardNodeStateValueLifecycle(t *testing.T) {
	t.Parallel()

	blackboard := bt.NewSimpleBlackboard()

	value, ok := blackboard.GetNodeStateValue("root/leaf", "counter")
	assert.False(t, ok)
	assert.Equal(t, bt.MemoryValue{}, value)
	assert.Nil(t, blackboard.NodeState("root/leaf"))
	assert.Nil(t, blackboard.NodeStateSnapshot())

	// Calling Set on a nil scope returned by NodeState is a no-op.
	blackboard.NodeState("root/leaf").Set("counter", *bt.Int64MemoryValue(1))
	_, ok = blackboard.GetNodeStateValue("root/leaf", "counter")
	assert.False(t, ok)
	assert.Nil(t, blackboard.NodeState("root/leaf"))

	// SetNodeStateValue lazily initializes the scope and stores the value.
	blackboard.SetNodeStateValue("root/leaf", "counter", *bt.Int64MemoryValue(1))
	value, ok = blackboard.GetNodeStateValue("root/leaf", "counter")
	require.True(t, ok)
	assert.Equal(t, *bt.Int64MemoryValue(1), value)

	scope := blackboard.NodeState("root/leaf")
	require.NotNil(t, scope)
	scopeValue, scopeOK := scope.Get("counter")
	require.True(t, scopeOK)
	assert.Equal(t, *bt.Int64MemoryValue(1), scopeValue)

	assert.Equal(t, map[string]map[string]bt.MemoryValue{
		"root/leaf": {
			"counter": *bt.Int64MemoryValue(1),
		},
	}, blackboard.NodeStateSnapshot())

	// Overwrite updates the existing value in place.
	blackboard.SetNodeStateValue("root/leaf", "counter", *bt.Int64MemoryValue(2))
	value, ok = blackboard.GetNodeStateValue("root/leaf", "counter")
	require.True(t, ok)
	assert.Equal(t, *bt.Int64MemoryValue(2), value)

	// Separate node paths stay isolated.
	blackboard.SetNodeStateValue("root/other", "counter", *bt.Int64MemoryValue(99))
	blackboard.SetNodeStateValue("root/other", "label", *bt.StringMemoryValue("patrol"))

	otherValue, otherOK := blackboard.GetNodeStateValue("root/other", "counter")
	require.True(t, otherOK)
	assert.Equal(t, *bt.Int64MemoryValue(99), otherValue)

	leafValue, leafOK := blackboard.GetNodeStateValue("root/leaf", "counter")
	require.True(t, leafOK)
	assert.Equal(t, *bt.Int64MemoryValue(2), leafValue)

	// Clearing a key on one path does not affect other paths.
	blackboard.ClearNodeStateValue("root/other", "counter")
	_, otherOK = blackboard.GetNodeStateValue("root/other", "counter")
	assert.False(t, otherOK)

	labelValue, labelOK := blackboard.GetNodeStateValue("root/other", "label")
	require.True(t, labelOK)
	assert.Equal(t, *bt.StringMemoryValue("patrol"), labelValue)

	leafValue, leafOK = blackboard.GetNodeStateValue("root/leaf", "counter")
	require.True(t, leafOK)
	assert.Equal(t, *bt.Int64MemoryValue(2), leafValue)

	// ResetScriptMemory clears all per-node state and shared memory.
	blackboard.SetSharedValue("mode", *bt.StringMemoryValue("alert"))
	blackboard.ResetScriptMemory()
	assert.Nil(t, blackboard.NodeState("root/leaf"))
	assert.Nil(t, blackboard.NodeState("root/other"))
	assert.Nil(t, blackboard.NodeStateSnapshot())
	_, ok = blackboard.GetNodeStateValue("root/leaf", "counter")
	assert.False(t, ok)
	_, ok = blackboard.GetSharedValue("mode")
	assert.False(t, ok)
}

func TestBlackboardNilReceiverSafety(t *testing.T) {
	t.Parallel()

	var nilBlackboard *bt.SimpleBlackboard

	assert.NotPanics(t, func() {
		nilBlackboard.SetNodeStateValue("root", "k", *bt.Int64MemoryValue(1))
		nilBlackboard.ClearNodeStateValue("root", "k")
		nilBlackboard.SetSharedValue("k", *bt.Int64MemoryValue(1))
		nilBlackboard.ClearSharedValue("k")
		nilBlackboard.ResetScriptMemory()
	})

	value, ok := nilBlackboard.GetNodeStateValue("root", "k")
	assert.False(t, ok)
	assert.Equal(t, bt.MemoryValue{}, value)
	assert.Nil(t, nilBlackboard.NodeState("root"))
	assert.Nil(t, nilBlackboard.NodeStateSnapshot())

	sharedValue, sharedOK := nilBlackboard.GetSharedValue("k")
	assert.False(t, sharedOK)
	assert.Equal(t, bt.MemoryValue{}, sharedValue)
	assert.Nil(t, nilBlackboard.Shared())
	assert.Nil(t, nilBlackboard.SharedSnapshot())
}

func TestBlackboardClearNodeStateValueUnboundVsBound(t *testing.T) {
	t.Parallel()

	t.Run("unbound scope is removed when last key is cleared", func(t *testing.T) {
		t.Parallel()

		blackboard := bt.NewSimpleBlackboard()
		blackboard.SetNodeStateValue("root/unbound", "first", *bt.Int64MemoryValue(1))
		blackboard.SetNodeStateValue("root/unbound", "second", *bt.Int64MemoryValue(2))

		// Clearing a nonexistent path or key is a safe no-op.
		blackboard.ClearNodeStateValue("root/missing", "first")
		blackboard.ClearNodeStateValue("root/unbound", "missing")

		blackboard.ClearNodeStateValue("root/unbound", "first")
		_, firstOK := blackboard.GetNodeStateValue("root/unbound", "first")
		assert.False(t, firstOK)
		secondValue, secondOK := blackboard.GetNodeStateValue("root/unbound", "second")
		require.True(t, secondOK)
		assert.Equal(t, *bt.Int64MemoryValue(2), secondValue)
		assert.NotNil(t, blackboard.NodeState("root/unbound"))

		blackboard.ClearNodeStateValue("root/unbound", "second")
		_, secondOK = blackboard.GetNodeStateValue("root/unbound", "second")
		assert.False(t, secondOK)
		assert.Nil(t, blackboard.NodeState("root/unbound"))
		assert.Nil(t, blackboard.NodeStateSnapshot())
	})

	t.Run("bound scope stays bound so pure tick does not re-populate defaults", func(t *testing.T) {
		t.Parallel()

		registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
		leaf := bt.LuaLeafDescriptor{
			Type:       "lua:pure-bound",
			APIVersion: bt.LuaLeafAPIVersion,
			StateKeys: []bt.MemoryKeyDeclaration{
				{Name: "attempts", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(3)},
			},
			Source: []byte(`
return function(ctx, args)
	return "success"
end
`),
		}
		treeJSON := []byte(`{
			"schema_version": 1,
			"name": "bound-clear-test",
			"root": {
				"type": "lua:pure-bound"
			}
		}`)

		set, err := registry.CompileTreeSet(
			map[string][]byte{"bound-clear-test.json": treeJSON},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
		)
		require.NoError(t, err)

		root := set.MustBuild("bound-clear-test", bt.Empty{})
		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)

		blackboard := bt.NewSimpleBlackboard()
		status := root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     1,
			Blackboard: blackboard,
			Lua:        runtime,
		})
		assert.Equal(t, bt.Success, status)

		attempts, ok := blackboard.GetNodeStateValue("root", "attempts")
		require.True(t, ok)
		assert.Equal(t, *bt.Int32MemoryValue(3), attempts)
		assert.NotNil(t, blackboard.NodeState("root"))

		// Clearing the last key on a bound scope omits it from snapshots while
		// preserving the bound scope itself.
		blackboard.ClearNodeStateValue("root", "attempts")
		_, ok = blackboard.GetNodeStateValue("root", "attempts")
		assert.False(t, ok)
		assert.Nil(t, blackboard.NodeStateSnapshot())
		assert.NotNil(t, blackboard.NodeState("root"))

		// A subsequent pure Lua tick does not re-populate the static default.
		status = root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     2,
			Blackboard: blackboard,
			Lua:        runtime,
		})
		assert.Equal(t, bt.Success, status)
		_, ok = blackboard.GetNodeStateValue("root", "attempts")
		assert.False(t, ok)
		assert.Nil(t, blackboard.NodeStateSnapshot())
		assert.NotNil(t, blackboard.NodeState("root"))
	})
}

func TestBlackboardSetNodeStateValueSeedsLuaLeaf(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:seeded-state",
		APIVersion: bt.LuaLeafAPIVersion,
		StateKeys: []bt.MemoryKeyDeclaration{
			{Name: "seed_key", Type: bt.MemoryValueTypeInt64, Default: bt.Int64MemoryValue(10)},
			{Name: "other_key", Type: bt.MemoryValueTypeString, Default: bt.StringMemoryValue("default_label")},
		},
		Source: []byte(`
return function(ctx, args)
	local current = ctx.state.get("seed_key")
	local other = ctx.state.get("other_key")
	if ctx.tick == 1 then
		if current ~= 42 or other ~= "default_label" then
			return "failure"
		end
		ctx.state.set("seed_key", 43)
		return "success"
	end
	if ctx.tick == 2 then
		ctx.state.set("seed_key", 999)
		error("intentional fault")
	end
	return "failure"
end
`),
	}
	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "seeded-state-test",
		"root": {
			"type": "lua:seeded-state"
		}
	}`)

	set, err := registry.CompileTreeSet(
		map[string][]byte{"seeded-state-test.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	root := set.MustBuild("seeded-state-test", bt.Empty{})

	t.Run("seeded value visible on first tick, missing defaults populated, fault rolls back", func(t *testing.T) {
		t.Parallel()

		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)

		blackboard := bt.NewSimpleBlackboard()
		blackboard.SetNodeStateValue("root", "seed_key", *bt.Int64MemoryValue(42))

		status := root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     1,
			Blackboard: blackboard,
			Lua:        runtime,
		})
		assert.Equal(t, bt.Success, status)

		seedValue, seedOK := blackboard.GetNodeStateValue("root", "seed_key")
		require.True(t, seedOK)
		assert.Equal(t, *bt.Int64MemoryValue(43), seedValue)

		otherValue, otherOK := blackboard.GetNodeStateValue("root", "other_key")
		require.True(t, otherOK)
		assert.Equal(t, *bt.StringMemoryValue("default_label"), otherValue)

		// Tick 2 mutates seed_key and faults; transactional rollback preserves 43.
		status = root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     2,
			Blackboard: blackboard,
			Lua:        runtime,
		})
		assert.Equal(t, bt.Failure, status)

		seedValue, seedOK = blackboard.GetNodeStateValue("root", "seed_key")
		require.True(t, seedOK)
		assert.Equal(t, *bt.Int64MemoryValue(43), seedValue)

		otherValue, otherOK = blackboard.GetNodeStateValue("root", "other_key")
		require.True(t, otherOK)
		assert.Equal(t, *bt.StringMemoryValue("default_label"), otherValue)
	})

	t.Run("fault on first tick preserves host-seeded value without committing defaults", func(t *testing.T) {
		t.Parallel()

		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)

		blackboard := bt.NewSimpleBlackboard()
		blackboard.SetNodeStateValue("root", "seed_key", *bt.Int64MemoryValue(77))

		// Tick 2 triggers the fault path immediately on an unbound seeded scope.
		status := root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     2,
			Blackboard: blackboard,
			Lua:        runtime,
		})
		assert.Equal(t, bt.Failure, status)

		seedValue, seedOK := blackboard.GetNodeStateValue("root", "seed_key")
		require.True(t, seedOK)
		assert.Equal(t, *bt.Int64MemoryValue(77), seedValue)

		_, otherOK := blackboard.GetNodeStateValue("root", "other_key")
		assert.False(t, otherOK)
	})
}
