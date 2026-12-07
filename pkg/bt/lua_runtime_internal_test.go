// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"runtime"
	"testing"
	"weak"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLuaRuntimePinFastPaths(t *testing.T) {
	t.Parallel()

	runtime, err := NewLuaRuntime(DefaultLuaLimits())
	require.NoError(t, err)

	emptyPinned := runtime.pinEmptyArgs()
	assert.False(t, emptyPinned.IsNil())
	assert.Equal(t, emptyPinned, runtime.pinnedEmptyArgs)
	assert.Nil(t, runtime.pinnedValues, "zero-param empty args fast path should not allocate pinnedValues map")
	assert.Equal(t, emptyPinned, runtime.pinValue(emptyLuaArgsValue))

	viaPublicPin, err := runtime.Pin(emptyLuaArgsValue)
	require.NoError(t, err)
	assert.Equal(t, emptyPinned, viaPublicPin)
	assert.Nil(t, runtime.pinnedValues)

	argsA := luascript.FrozenTable(map[string]luascript.Value{"threshold": luascript.Int(10)})
	argsB := luascript.FrozenTable(map[string]luascript.Value{"threshold": luascript.Int(20)})

	pinnedA := runtime.pinValue(argsA)
	assert.Equal(t, argsA, runtime.lastPinnedKey)
	assert.Equal(t, pinnedA, runtime.lastPinnedValue)
	assert.Len(t, runtime.pinnedValues, 1)

	// Repeated lookup hits the 1-slot cache.
	assert.Equal(t, pinnedA, runtime.pinValue(argsA))

	// Switching to a second table populates pinnedValues and updates the 1-slot cache.
	pinnedB := runtime.pinValue(argsB)
	assert.Equal(t, argsB, runtime.lastPinnedKey)
	assert.Equal(t, pinnedB, runtime.lastPinnedValue)
	assert.Len(t, runtime.pinnedValues, 2)

	// Switching back to argsA finds it in pinnedValues and refreshes the 1-slot cache.
	assert.Equal(t, pinnedA, runtime.pinValue(argsA))
	assert.Equal(t, argsA, runtime.lastPinnedKey)
	assert.Equal(t, pinnedA, runtime.lastPinnedValue)

	// Public Pin reuses the same cached pinned values.
	publicPinnedA, err := runtime.Pin(argsA)
	require.NoError(t, err)
	assert.Equal(t, pinnedA, publicPinnedA)
}

func TestLuaRuntimePinnedHandleLifecycleGCHygieneAndFallbackCall1(t *testing.T) {
	t.Parallel()

	type hostBB struct {
		Score int32
		Note  string
	}
	type hostEnv struct {
		Tag string
	}

	bridge := MustNewLuaBridge[hostBB, *hostEnv]()
	bridge.BlackboardField("score", LuaFieldDoc{Type: "integer"}, luascript.Int(0), func(s *LuaSession[hostBB, *hostEnv]) luascript.Value {
		return luascript.Int(int64(s.Blackboard().Score))
	})
	bridge.Query("env_tag", LuaFunctionDoc{Returns: "string"}, luascript.String(""), func(s *LuaSession[hostBB, *hostEnv], _ *HostCall) (luascript.Value, error) {
		if s.Env() == nil {
			return luascript.String(""), nil
		}
		return luascript.String(s.Env().Tag), nil
	})
	bridge.Action("bump_score", LuaActionDoc{Returns: "boolean"}, luascript.Bool(true), func(s *LuaSession[hostBB, *hostEnv], call *HostCall) (luascript.Value, error) {
		delta, argErr := call.ArgInt(0)
		if argErr != nil {
			return luascript.Bool(false), nil
		}
		s.Blackboard().Score += int32(delta)
		s.MarkBlackboardDirty()
		return luascript.Bool(true), nil
	})

	registry := NewRegistry[hostBB, *hostEnv, struct{}]().SetLuaBridge(bridge)
	leaves := []LuaLeafDescriptor{
		{
			Type:       "lua:ok-leaf",
			APIVersion: LuaLeafAPIVersion,
			Source: []byte(`return function(ctx)
				local tag = ctx.env_tag()
				local before = ctx.blackboard.score
				if tag == "fault" then
					ctx.bump_score(99)
					error("intentional fault")
				end
				ctx.bump_score(before + 1)
				return "success"
			end`),
		},
	}
	doc := `{"schema_version":1,"name":"root","root":{"type":"lua:ok-leaf"}}`
	treeSet, err := registry.CompileTreeSet(map[string][]byte{"root.json": []byte(doc)}, CompileOptions{LuaLeaves: leaves})
	require.NoError(t, err)

	root := treeSet.MustBuild("root", struct{}{})
	leafNode, ok := root.(*luaLeafNode[hostBB, *hostEnv])
	require.True(t, ok)

	luaRuntime, err := NewLuaRuntime(DefaultLuaLimits())
	require.NoError(t, err)

	// Run tick 1 with an ephemeral env and check pinned handle creation, reuse, and GC hygiene.
	var weakEnv weak.Pointer[hostEnv]
	bb := &Blackboard[hostBB]{Data: hostBB{Score: 5, Note: "initial"}}
	func() {
		ephemeralEnv := &hostEnv{Tag: "tick-1"}
		weakEnv = weak.Make(ephemeralEnv)
		tick := &Tick[hostBB, *hostEnv]{
			Number:     1,
			Blackboard: bb,
			Env:        ephemeralEnv,
			Lua:        luaRuntime,
		}
		assert.Equal(t, Success, root.Tick(tick))
	}()
	assert.Equal(t, int32(11), bb.Data.Score)
	assert.Positive(t, luaRuntime.TickExecutionUnitsUsed())
	assert.Equal(t, uint64(1), luaRuntime.Metrics().TotalCalls)
	assert.Equal(t, uint64(1), luaRuntime.Metrics().SuccessCalls)
	assert.Positive(t, luaRuntime.Metrics().TotalExecutionUnits)

	bound := leafNode.leaf.compiledBridge.bindToRuntime(luaRuntime)
	require.NotNil(t, bound.contextHandle)
	require.NotNil(t, bound.blackboardHandle)
	assert.True(t, bound.contextHandle.Active())
	assert.True(t, bound.blackboardHandle.Active())
	assert.Nil(t, bound.active)
	assert.Nil(t, bound.invocation.node)
	assert.Nil(t, bound.invocation.blackboard)
	assert.Nil(t, bound.invocation.session.env)
	assert.Equal(t, hostBB{}, bound.invocation.stagedData)

	// Force GC to verify neither LuaRuntime nor its PinnedHandles retain ephemeralEnv.
	for range 5 {
		runtime.GC()
		if weakEnv.Value() == nil {
			break
		}
	}
	assert.Nil(t, weakEnv.Value(), "ephemeral env must not be retained after Lua leaf call")

	firstCtxHandle := bound.contextHandle
	firstBBHandle := bound.blackboardHandle

	// Tick 2: fault rolls back staged mutation, records fault usage, and keeps pinned handles reusable.
	faultEnv := &hostEnv{Tag: "fault"}
	tick2 := &Tick[hostBB, *hostEnv]{
		Number:     2,
		Blackboard: bb,
		Env:        faultEnv,
		Lua:        luaRuntime,
	}
	assert.Equal(t, Failure, root.Tick(tick2))
	assert.Equal(t, int32(11), bb.Data.Score, "fault must roll back staged blackboard mutation")
	assert.Same(t, firstCtxHandle, bound.contextHandle)
	assert.Same(t, firstBBHandle, bound.blackboardHandle)
	assert.True(t, bound.contextHandle.Active())
	assert.True(t, bound.blackboardHandle.Active())
	assert.Nil(t, bound.invocation.session.env)
	faults := luaRuntime.Faults()
	require.Len(t, faults, 1)
	assert.Equal(t, LuaFaultRuntimeError, faults[0].Reason)
	assert.Positive(t, faults[0].ExecutionUnits)

	// Tick 3: pinned handles still work cleanly after fault + VM.Reset.
	tick3 := &Tick[hostBB, *hostEnv]{
		Number:     3,
		Blackboard: bb,
		Env:        &hostEnv{Tag: "tick-3"},
		Lua:        luaRuntime,
	}
	assert.Equal(t, Success, root.Tick(tick3))
	assert.Equal(t, int32(23), bb.Data.Score)
	assert.Same(t, firstCtxHandle, bound.contextHandle)
	assert.Same(t, firstBBHandle, bound.blackboardHandle)

	// Fallback VM path (tick.Lua == nil -> VM.Call1): clean execution + fault rollback.
	fallbackBB := &Blackboard[hostBB]{Data: hostBB{Score: 2}}
	assert.Equal(t, Success, root.Tick(&Tick[hostBB, *hostEnv]{
		Number:     1,
		Blackboard: fallbackBB,
		Env:        &hostEnv{Tag: "fallback-ok"},
	}))
	assert.Equal(t, int32(5), fallbackBB.Data.Score)

	assert.Equal(t, Failure, root.Tick(&Tick[hostBB, *hostEnv]{
		Number:     2,
		Blackboard: fallbackBB,
		Env:        &hostEnv{Tag: "fault"},
	}))
	assert.Equal(t, int32(5), fallbackBB.Data.Score, "fallback Call1 fault must roll back staged mutation")

	// Keep luaRuntime reachable across the GC assertion above.
	runtime.KeepAlive(luaRuntime)
}

func TestLuaFaultOwnerOnVMResetFailure(t *testing.T) {
	t.Parallel()

	registry := NewRegistry[Empty, Empty, Empty]()
	leaf := LuaLeafDescriptor{
		Type:       "lua:noop",
		APIVersion: LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx, args)
	return "success"
end
`),
	}
	treeJSON := []byte(`{"schema_version":1,"name":"reset-owner","root":{"type":"lua:noop"}}`)
	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"reset-owner.json": treeJSON},
		CompileOptions{LuaLeaves: []LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	luaRuntime, err := NewLuaRuntime(DefaultLuaLimits())
	require.NoError(t, err)
	// Force vm.Reset to fail with invalid MaxSourceBytes so the reset fault site runs.
	luaRuntime.limits.MaxSourceBytes = -1

	root := treeSet.MustBuild("reset-owner", Empty{})
	status := root.Tick(&Tick[Empty, Empty]{
		Number:     9,
		Owner:      777,
		Blackboard: &Blackboard[Empty]{},
		Lua:        luaRuntime,
	})
	assert.Equal(t, Failure, status)

	faults := luaRuntime.Faults()
	require.Len(t, faults, 1)
	assert.Equal(t, int64(9), faults[0].Tick)
	assert.Equal(t, uint64(777), faults[0].Owner)
	assert.Equal(t, LuaFaultRuntimeError, faults[0].Reason)
}
