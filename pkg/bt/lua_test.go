// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

type ecsBlackboard struct {
	TargetID    uint64 `bt:"-"`
	InternalKey int32  // untagged: never exposed to Lua
	Alerted     bool   `bt:"alerted"`
	Waypoint    int32  `bt:"waypoint"`
	HomeX       int32  `bt:"home_x,readonly"`
	Note        string `bt:"note,maxbytes=16"`
}

type ecsEnv struct {
	SelfHP    int32
	LiveIDs   map[uint64]bool
	Emitted   []string
	Committed bool
}

type entityRefCodec struct{}

func (entityRefCodec) Type() bt.MemoryValueType { return "entity_ref" }
func (entityRefCodec) AllowsStaticDefault() bool {
	return false
}
func (entityRefCodec) Description() string {
	return "Opaque entity reference validated against live entity IDs."
}
func (entityRefCodec) ValidateDefault(_ *bt.MemoryValue) error {
	return fmt.Errorf("static defaults forbidden")
}
func (entityRefCodec) ToLua(session *bt.LuaSession[ecsBlackboard, *ecsEnv], value bt.MemoryValue) (luascript.Value, bool) {
	entityID, ok := value.CustomValue.(uint64)
	if !ok || !session.Env().LiveIDs[entityID] {
		return luascript.Nil(), false
	}
	return luascript.String("ent_" + strconv.FormatUint(entityID, 10)), true
}
func (entityRefCodec) FromLua(session *bt.LuaSession[ecsBlackboard, *ecsEnv], value luascript.Value) (bt.MemoryValue, bool) {
	raw, ok := value.AsString()
	if !ok || !strings.HasPrefix(raw, "ent_") {
		return bt.MemoryValue{}, false
	}
	entityID, err := strconv.ParseUint(strings.TrimPrefix(raw, "ent_"), 10, 64)
	if err != nil || !session.Env().LiveIDs[entityID] {
		return bt.MemoryValue{}, false
	}
	return *bt.CustomMemoryValue("entity_ref", entityID), true
}

func newECSRegistry(t *testing.T) *bt.Registry[ecsBlackboard, *ecsEnv, bt.Empty] {
	t.Helper()
	bridge, err := bt.NewLuaBridge[ecsBlackboard, *ecsEnv]()
	require.NoError(t, err)
	require.NoError(t, bridge.RegisterMemoryType(entityRefCodec{}))

	bridge.Field(
		"self_hp",
		bt.LuaFieldDoc{Name: "self_hp", Type: "int32"},
		luascript.Int(100),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			return luascript.Int(int64(session.Env().SelfHP))
		},
	)
	bridge.BlackboardField(
		"has_target",
		bt.LuaFieldDoc{Name: "has_target", Type: "bool"},
		luascript.Bool(false),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			return luascript.Bool(session.Blackboard().TargetID != 0)
		},
	)
	bridge.BlackboardMethod(
		"target_ref",
		false,
		bt.LuaFunctionDoc{Name: "blackboard.target_ref", Returns: "string|nil"},
		luascript.Nil(),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], _ *bt.HostCall) (luascript.Value, error) {
			if session.Blackboard().TargetID == 0 {
				return luascript.Nil(), nil
			}
			return luascript.String("ent_" + strconv.FormatUint(session.Blackboard().TargetID, 10)), nil
		},
	)
	bridge.Action(
		"lock_target",
		bt.LuaActionDoc{Name: "lock_target", Returns: "bool"},
		luascript.Bool(false),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], call *bt.HostCall) (luascript.Value, error) {
			raw, err := call.ArgString(0)
			if err != nil || !strings.HasPrefix(raw, "ent_") {
				return luascript.Bool(false), nil
			}
			entityID, parseErr := strconv.ParseUint(strings.TrimPrefix(raw, "ent_"), 10, 64)
			if parseErr != nil || !session.Env().LiveIDs[entityID] {
				return luascript.Bool(false), nil
			}
			session.Blackboard().TargetID = entityID
			session.Blackboard().Alerted = true
			session.MarkBlackboardDirty()
			session.StageIntent(func(env *ecsEnv) {
				env.Emitted = append(env.Emitted, "locked:"+raw)
			})
			return luascript.Bool(true), nil
		},
	)
	bridge.WithSessionHooks(bt.LuaSessionHooks[ecsBlackboard, *ecsEnv]{
		OnCommit: func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], status bt.Status) {
			if status != bt.Failure {
				session.Env().Committed = true
			}
		},
	})

	registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]()
	registry.SetLuaBridge(bridge)
	require.NoError(t, registry.RegisterEnum(bt.EnumSpec{
		Name: "stance",
		Values: []bt.EnumValue{
			{Value: "defensive", Label: "Defensive"},
			{Value: "aggressive", Label: "Aggressive"},
		},
	}))
	return registry
}

func TestECSBlackboardProjectionCacheInvalidationAndCustomMemory(t *testing.T) {
	t.Parallel()

	registry := newECSRegistry(t)
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:guard-decision",
		APIVersion: bt.LuaLeafAPIVersion,
		Params: []bt.LuaLeafParamDescriptor{
			{Name: "stance", Kind: bt.LuaLeafParamKindEnum, EnumRef: "stance"},
		},
		StateKeys: []bt.MemoryKeyDeclaration{
			{Name: "visits", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(0)},
			{Name: "remembered_target", Type: "entity_ref"},
		},
		Source: []byte(`
return function(ctx, args)
	-- Untagged and "-" fields must stay invisible.
	if ctx.blackboard.InternalKey ~= nil or ctx.blackboard.TargetID ~= nil then
		return "failure"
	end
	-- Read-only host field cannot be written via set.
	if ctx.blackboard.set("home_x", 99) then
		return "failure"
	end
	-- Bounded string rejects overlong writes.
	if ctx.blackboard.set("note", "this string is longer than 16 bytes") then
		return "failure"
	end

	local before_alerted = ctx.blackboard.alerted
	local before_has_target = ctx.blackboard.has_target
	if before_alerted or before_has_target then
		-- Second tick: check that state persisted and stale entity_ref reads as nil.
		local visits = ctx.state.get("visits")
		ctx.state.set("visits", visits + 1)
		local remembered = ctx.state.get("remembered_target")
		if remembered == nil then
			ctx.blackboard.custom.set("target_lost", true)
			return "failure"
		end
		return "success"
	end

	-- Mutating action invalidates Lua-side blackboard memo cache immediately.
	if not ctx.lock_target("ent_42") then
		return "failure"
	end
	if not ctx.blackboard.alerted or not ctx.blackboard.has_target then
		return "failure"
	end
	if ctx.blackboard.target_ref() ~= "ent_42" then
		return "failure"
	end
	if not ctx.blackboard.set("waypoint", 7) then
		return "failure"
	end
	if ctx.blackboard.waypoint ~= 7 then
		return "failure"
	end
	if not ctx.blackboard.set("note", args.stance) then
		return "failure"
	end
	if not ctx.state.set("remembered_target", "ent_42") then
		return "failure"
	end
	ctx.state.set("visits", ctx.state.get("visits") + 1)
	ctx.blackboard.custom.set("phase", 2)
	return "running"
end
`),
	}

	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "ecs-guard",
		"shared_blackboard_keys": [
			{"name": "phase", "type": "int32", "default": 1},
			{"name": "target_lost", "type": "bool", "default": false}
		],
		"root": {
			"type": "lua:guard-decision",
			"params": { "stance": "aggressive" }
		}
	}`)

	set, err := registry.CompileTreeSet(
		map[string][]byte{"ecs-guard.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	root := set.MustBuild("ecs-guard", bt.Empty{})
	assert.True(t, bt.ContainsLuaLeaf(root))

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)

	blackboard := &bt.Blackboard[ecsBlackboard]{
		Data: ecsBlackboard{HomeX: 10, InternalKey: 999},
	}

	// Tick 1: entity 42 is live; leaf locks target, writes host fields, shared memory, and node state.
	env1 := &ecsEnv{SelfHP: 80, LiveIDs: map[uint64]bool{42: true}}
	status := root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
		Number:     1,
		Blackboard: blackboard,
		Env:        env1,
		Lua:        runtime,
	})
	assert.Equal(t, bt.Running, status)
	assert.Empty(t, runtime.Faults())
	assert.Equal(t, uint64(42), blackboard.Data.TargetID)
	assert.True(t, blackboard.Data.Alerted)
	assert.Equal(t, int32(7), blackboard.Data.Waypoint)
	assert.Equal(t, "aggressive", blackboard.Data.Note)
	assert.Equal(t, []string{"locked:ent_42"}, env1.Emitted)
	assert.True(t, env1.Committed)

	phaseVal, ok := blackboard.GetSharedValue("phase")
	require.True(t, ok)
	assert.Equal(t, int64(2), phaseVal.Int64Value)

	// Tick 2: entity 42 is no longer live -> remembered_target reads nil -> leaf returns Failure,
	// committing target_lost=true and visits=2 while discarding intents.
	env2 := &ecsEnv{SelfHP: 80, LiveIDs: map[uint64]bool{}}
	status = root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
		Number:     2,
		Blackboard: blackboard,
		Env:        env2,
		Lua:        runtime,
	})
	assert.Equal(t, bt.Failure, status)
	assert.Empty(t, runtime.Faults())
	assert.False(t, env2.Committed)

	lostVal, ok := blackboard.GetSharedValue("target_lost")
	require.True(t, ok)
	assert.True(t, lostVal.BoolValue)

	visitsVal, ok := blackboard.NodeState("root").Get("visits")
	require.True(t, ok)
	assert.Equal(t, int64(2), visitsVal.Int64Value)
}

func TestLuaFaultRollsBackAllStagedState(t *testing.T) {
	t.Parallel()

	registry := newECSRegistry(t)
	faultingLeaf := bt.LuaLeafDescriptor{
		Type:       "lua:fault-after-mutate",
		APIVersion: bt.LuaLeafAPIVersion,
		StateKeys: []bt.MemoryKeyDeclaration{
			{Name: "counter", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(0)},
		},
		Source: []byte(`
return function(ctx, args)
	ctx.lock_target("ent_7")
	ctx.blackboard.set("waypoint", 55)
	ctx.blackboard.custom.set("phase", 9)
	ctx.state.set("counter", 99)
	if args.mode == "error" then
		error("boom")
	elseif args.mode == "bad_status" then
		return "maybe"
	elseif args.mode == "frozen" then
		ctx.blackboard.waypoint = 123
	elseif args.mode == "infinite" then
		while true do end
	end
	return "success"
end
`),
		Params: []bt.LuaLeafParamDescriptor{
			{Name: "mode", Kind: bt.LuaLeafParamKindString},
		},
	}

	modes := []struct {
		mode       string
		wantReason bt.LuaFaultReason
	}{
		{mode: "error", wantReason: bt.LuaFaultRuntimeError},
		{mode: "bad_status", wantReason: bt.LuaFaultInvalidStatus},
		{mode: "frozen", wantReason: bt.LuaFaultRuntimeError},
		{mode: "infinite", wantReason: bt.LuaFaultExecutionLimitExceeded},
	}

	for _, testCase := range modes {
		t.Run(testCase.mode, func(t *testing.T) {
			t.Parallel()
			treeJSON := fmt.Appendf(nil, `{
				"schema_version": 1,
				"name": "fault-test",
				"shared_blackboard_keys": [{"name": "phase", "type": "int32", "default": 1}],
				"root": {"type": "lua:fault-after-mutate", "params": {"mode": %q}}
			}`, testCase.mode)

			set, err := registry.CompileTreeSet(
				map[string][]byte{"fault-test.json": treeJSON},
				bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{faultingLeaf}},
			)
			require.NoError(t, err)

			limits := bt.DefaultLuaLimits()
			limits.MaxExecutionUnitsPerCall = 3000
			runtime, err := bt.NewLuaRuntime(limits)
			require.NoError(t, err)

			blackboard := &bt.Blackboard[ecsBlackboard]{Data: ecsBlackboard{Waypoint: 3}}
			env := &ecsEnv{LiveIDs: map[uint64]bool{7: true}}
			root := set.MustBuild("fault-test", bt.Empty{})

			status := root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
				Number:     1,
				Blackboard: blackboard,
				Env:        env,
				Lua:        runtime,
			})
			assert.Equal(t, bt.Failure, status)
			assert.Equal(t, uint64(0), blackboard.Data.TargetID)
			assert.False(t, blackboard.Data.Alerted)
			assert.Equal(t, int32(3), blackboard.Data.Waypoint)
			assert.Nil(t, blackboard.Shared())
			assert.Nil(t, blackboard.NodeState("root"))
			assert.Empty(t, env.Emitted)
			assert.False(t, env.Committed)

			faults := runtime.Faults()
			require.Len(t, faults, 1)
			assert.Equal(t, testCase.wantReason, faults[0].Reason)
		})
	}
}

func TestSimpleBlackboardPerNodeStateIsolationAndDynamicPolicy(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]().
		WithMemoryPolicy(bt.MemoryPolicyBoundedDynamic).
		WithMaxSharedKeys(2)
	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:step-counter",
		APIVersion: bt.LuaLeafAPIVersion,
		Params: []bt.LuaLeafParamDescriptor{
			{Name: "slot", Kind: bt.LuaLeafParamKindString},
			{Name: "checkOverflow", Kind: bt.LuaLeafParamKindBool},
		},
		StateKeys: []bt.MemoryKeyDeclaration{
			{Name: "count", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(0)},
		},
		Source: []byte(`
return function(ctx, args)
	local next_count = ctx.state.get("count") + 1
	ctx.state.set("count", next_count)
	ctx.blackboard.set(args.slot, next_count)
	-- Third dynamic key should be rejected once both slots are populated (maxSharedKeys == 2).
	if args.checkOverflow and ctx.blackboard.set("overflow_key", 1) then
		return "failure"
	end
	return "success"
end
`),
	}

	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "two-counters",
		"root": {
			"type": "Sequence",
			"children": [
				{"type": "lua:step-counter", "params": {"slot": "first_slot", "checkOverflow": false}},
				{"type": "lua:step-counter", "params": {"slot": "second_slot", "checkOverflow": true}}
			]
		}
	}`)

	set, err := registry.CompileTreeSet(
		map[string][]byte{"two-counters.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	root := set.MustBuild("two-counters", bt.Empty{})
	blackboard := bt.NewSimpleBlackboard()
	firstKey := bt.NewKey[int64]("first_slot")
	secondKey := bt.NewKey[int64]("second_slot")

	// Seed first_slot before first tick to verify host-seeded values survive initialization.
	bt.Set(blackboard, firstKey, 10)

	status := root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
		Number:     1,
		Blackboard: blackboard,
	})
	assert.Equal(t, bt.Success, status)

	firstVal, ok := bt.Get(blackboard, firstKey)
	require.True(t, ok)
	assert.Equal(t, int64(1), firstVal)

	secondVal, ok := bt.Get(blackboard, secondKey)
	require.True(t, ok)
	assert.Equal(t, int64(1), secondVal)

	// Both node instances hold independent state scopes.
	assert.NotNil(t, blackboard.NodeState("root.children[0]"))
	assert.NotNil(t, blackboard.NodeState("root.children[1]"))
}

type mapHostBoard struct {
	Tags map[string]string
}

func (board mapHostBoard) Stage() (mapHostBoard, func(*mapHostBoard)) {
	copied := make(map[string]string, len(board.Tags))
	maps.Copy(copied, board.Tags)
	staged := mapHostBoard{Tags: copied}
	return staged, func(destination *mapHostBoard) {
		destination.Tags = staged.Tags
	}
}

func TestCustomStagerRollback(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[mapHostBoard, bt.Empty]()
	bridge.Action(
		"set_tag",
		bt.LuaActionDoc{Name: "set_tag", Returns: "bool"},
		luascript.Bool(false),
		func(session *bt.LuaSession[mapHostBoard, bt.Empty], call *bt.HostCall) (luascript.Value, error) {
			key, err := call.ArgString(0)
			if err != nil {
				return luascript.Bool(false), nil
			}
			val, err := call.ArgString(1)
			if err != nil {
				return luascript.Bool(false), nil
			}
			session.Blackboard().Tags[key] = val
			session.MarkBlackboardDirty()
			return luascript.Bool(true), nil
		},
	)
	registry := bt.NewRegistry[mapHostBoard, bt.Empty, bt.Empty]().SetLuaBridge(bridge)

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:tagger",
		APIVersion: bt.LuaLeafAPIVersion,
		Params:     []bt.LuaLeafParamDescriptor{{Name: "fail", Kind: bt.LuaLeafParamKindBool}},
		Source: []byte(`
return function(ctx, args)
	ctx.set_tag("mood", "angry")
	if args.fail then
		error("abort")
	end
	return "success"
end
`),
	}
	set, err := registry.CompileTreeSet(
		map[string][]byte{
			"fail.json": []byte(`{"schema_version":1,"name":"fail","root":{"type":"lua:tagger","params":{"fail":true}}}`),
			"ok.json":   []byte(`{"schema_version":1,"name":"ok","root":{"type":"lua:tagger","params":{"fail":false}}}`),
		},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	blackboard := &bt.Blackboard[mapHostBoard]{Data: mapHostBoard{Tags: map[string]string{"mood": "calm"}}}
	assert.Equal(t, bt.Failure, set.MustBuild("fail", bt.Empty{}).Tick(&bt.Tick[mapHostBoard, bt.Empty]{Number: 1, Blackboard: blackboard}))
	assert.Equal(t, "calm", blackboard.Data.Tags["mood"])

	assert.Equal(t, bt.Success, set.MustBuild("ok", bt.Empty{}).Tick(&bt.Tick[mapHostBoard, bt.Empty]{Number: 2, Blackboard: blackboard}))
	assert.Equal(t, "angry", blackboard.Data.Tags["mood"])
}

func TestLuaLeafConcurrentExecution(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:inc",
		APIVersion: bt.LuaLeafAPIVersion,
		StateKeys:  []bt.MemoryKeyDeclaration{{Name: "n", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(0)}},
		Source: []byte(`
return function(ctx, args)
	local n = ctx.state.get("n") + 1
	ctx.state.set("n", n)
	ctx.blackboard.set("total", n)
	return "success"
end
`),
	}
	set, err := registry.CompileTreeSet(
		map[string][]byte{
			"inc.json": []byte(`{
				"schema_version": 1,
				"name": "inc",
				"shared_blackboard_keys": [{"name": "total", "type": "int32", "default": 0}],
				"root": {"type": "lua:inc"}
			}`),
		},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	var waitGroup sync.WaitGroup
	for worker := range 8 {
		waitGroup.Add(1)
		go func(workerID int) {
			defer waitGroup.Done()
			root := set.MustBuild("inc", bt.Empty{})
			runtime, rtErr := bt.NewLuaRuntime(bt.DefaultLuaLimits())
			if !assert.NoError(t, rtErr) {
				return
			}
			blackboard := bt.NewSimpleBlackboard()
			for tickIndex := int64(1); tickIndex <= 5; tickIndex++ {
				status := root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
					Number:     tickIndex + int64(workerID*10),
					Blackboard: blackboard,
					Lua:        runtime,
				})
				assert.Equal(t, bt.Success, status)
			}
			totalVal, ok := blackboard.GetSharedValue("total")
			if assert.True(t, ok) {
				assert.Equal(t, int64(5), totalVal.Int64Value)
			}
		}(worker)
	}
	waitGroup.Wait()
}

func TestLuaCompileRejectsNonCallableChunk(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	err := registry.ValidateLuaLeaf(bt.LuaLeafDescriptor{
		Type:       "lua:not-a-func",
		APIVersion: bt.LuaLeafAPIVersion,
		Source:     []byte(`return 42`),
	})
	var compileErr *bt.LuaLeafCompileError
	require.ErrorAs(t, err, &compileErr)
}

func TestLuaPairsDeterministicAndSessionPooledHandle(t *testing.T) {
	t.Parallel()

	itemHandleType, err := luascript.NewHandleType("TestItem", luascript.HandleTypeOptions{
		Index: func(call *luascript.HostCall, field string) (luascript.Value, error) {
			value, _ := call.Receiver().(int64)
			if field == "score" {
				return luascript.Int(value), nil
			}
			return luascript.Nil(), nil
		},
	})
	require.NoError(t, err)

	bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]()
	bridge.Field(
		"self_hp",
		bt.LuaFieldDoc{Name: "self_hp", Type: "int32"},
		luascript.Int(100),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			return luascript.Int(int64(session.Env().SelfHP))
		},
	)
	bridge.Field(
		"item",
		bt.LuaFieldDoc{Name: "item", Type: "handle"},
		luascript.Nil(),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			return session.NewHandle(itemHandleType, int64(77))
		},
	)
	bridge.Field(
		"absent",
		bt.LuaFieldDoc{Name: "absent", Type: "nil", Nullable: true},
		luascript.Nil(),
		func(_ *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			return luascript.Nil()
		},
	)

	registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:pairs-and-handle",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx, args)
	if ctx.__field_names ~= nil or ctx.blackboard.__field_names ~= nil then
		return "failure"
	end
	if ctx.item.score ~= 77 then
		return "failure"
	end
	local ctx_keys = {}
	for k in pairs(ctx) do
		ctx_keys[#ctx_keys + 1] = k
	end
	local bb_keys = {}
	for k in pairs(ctx.blackboard) do
		bb_keys[#bb_keys + 1] = k
	end
	ctx.blackboard.custom.set("ctx_keys", table.concat(ctx_keys, ","))
	ctx.blackboard.custom.set("bb_keys", table.concat(bb_keys, ","))
	return "success"
end
`),
	}

	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "pairs-test",
		"shared_blackboard_keys": [
			{"name": "ctx_keys", "type": "string"},
			{"name": "bb_keys", "type": "string"}
		],
		"root": {"type": "lua:pairs-and-handle"}
	}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"pairs-test.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)
	require.NoError(t, runtime.PinHandleType(itemHandleType))

	blackboard := &bt.Blackboard[ecsBlackboard]{Data: ecsBlackboard{HomeX: 5}}
	status := set.MustBuild("pairs-test", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
		Number:     1,
		Blackboard: blackboard,
		Env:        &ecsEnv{SelfHP: 42},
		Lua:        runtime,
	})
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, runtime.Faults())

	ctxKeys, ok := blackboard.GetSharedValue("ctx_keys")
	require.True(t, ok)
	assert.Equal(t, "blackboard,item,self_hp,state,tick", ctxKeys.StringValue)

	bbKeys, ok := blackboard.GetSharedValue("bb_keys")
	require.True(t, ok)
	assert.Equal(t, "alerted,custom,home_x,note,read,set,waypoint", bbKeys.StringValue)
}

func TestLuaPairsOnlyResolvesVisitedValues(t *testing.T) {
	t.Parallel()

	var visitedContext, unreadContext, unreadBlackboard, shadowedBlackboard int
	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
	bridge.Field("a_first", bt.LuaFieldDoc{}, luascript.Bool(false), func(*bt.LuaSession[bt.Empty, bt.Empty]) luascript.Value {
		visitedContext++
		return luascript.Bool(false)
	})
	bridge.Field("z_unread", bt.LuaFieldDoc{}, luascript.Int(1), func(*bt.LuaSession[bt.Empty, bt.Empty]) luascript.Value {
		unreadContext++
		return luascript.Int(1)
	})
	bridge.BlackboardField("z_unread", bt.LuaFieldDoc{}, luascript.Int(1), func(*bt.LuaSession[bt.Empty, bt.Empty]) luascript.Value {
		unreadBlackboard++
		return luascript.Int(1)
	})
	bridge.BlackboardField("lookup", bt.LuaFieldDoc{}, luascript.Int(1), func(*bt.LuaSession[bt.Empty, bt.Empty]) luascript.Value {
		shadowedBlackboard++
		return luascript.Int(1)
	})
	bridge.BlackboardMethod("lookup", false, bt.LuaFunctionDoc{}, luascript.Bool(true), func(*bt.LuaSession[bt.Empty, bt.Empty], *bt.HostCall) (luascript.Value, error) {
		return luascript.Bool(true), nil
	})

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:pairs-early-exit",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
local function first_entry(proxy)
	for key, value in pairs(proxy) do
		assert(value == proxy[key])
		return key, value
	end
end

return function(ctx)
	local key, value = first_entry(ctx)
	assert(key == "a_first" and value == false)

	local blackboard = ctx.blackboard
	local bb_key, bb_value = first_entry(blackboard)
	assert(bb_key == "custom" and bb_value == blackboard.custom)
	for next_key, next_value in pairs(blackboard) do
		if next_key == "lookup" then
			assert(next_value == blackboard.lookup and next_value())
			return "success"
		end
	end
	return "failure"
end
`),
	}
	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "pairs-early-exit",
		"root": {"type": "lua:pairs-early-exit"}
	}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"pairs-early-exit.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)
	status := set.MustBuild("pairs-early-exit", bt.Empty{}).Tick(&bt.Tick[bt.Empty, bt.Empty]{
		Number:     1,
		Blackboard: &bt.Blackboard[bt.Empty]{},
		Lua:        runtime,
	})
	require.Empty(t, runtime.Faults())
	require.Equal(t, bt.Success, status)
	assert.Equal(t, 1, visitedContext)
	assert.Zero(t, unreadContext)
	assert.Zero(t, unreadBlackboard)
	assert.Zero(t, shadowedBlackboard)
}

func TestLuaBridgeComputedMemoizationIdentityAndFrozenScopes(t *testing.T) {
	t.Parallel()

	var computedCalls int
	bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]()
	bridge.BlackboardField(
		"computed_waypoint",
		bt.LuaFieldDoc{Name: "computed_waypoint", Type: "int32"},
		luascript.Int(0),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			computedCalls++
			return luascript.Int(int64(session.Blackboard().Waypoint * 10))
		},
	)
	bridge.Query(
		"noop_query",
		bt.LuaFunctionDoc{Name: "noop_query", Returns: "bool"},
		luascript.Bool(true),
		func(_ *bt.LuaSession[ecsBlackboard, *ecsEnv], _ *bt.HostCall) (luascript.Value, error) {
			return luascript.Bool(true), nil
		},
	)
	bridge.BlackboardMethod(
		"bump_waypoint",
		true,
		bt.LuaFunctionDoc{Name: "blackboard.bump_waypoint", Returns: "int32"},
		luascript.Int(0),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], _ *bt.HostCall) (luascript.Value, error) {
			session.Blackboard().Waypoint++
			session.MarkBlackboardDirty()
			return luascript.Int(int64(session.Blackboard().Waypoint)), nil
		},
	)
	registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:proxy-contracts",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	-- Identity of proxies and bound functions stays stable across repeated lookups.
	assert(ctx.blackboard == ctx.blackboard)
	assert(ctx.state == ctx.state)
	assert(ctx.blackboard.custom == ctx.blackboard.custom)
	assert(ctx.noop_query == ctx.noop_query)

	-- Detached dot-call functions work without a receiver argument.
	local query = ctx.noop_query
	assert(query())

	-- Computed BlackboardField is memoized across repeated reads and non-mutating queries.
	assert(ctx.blackboard.computed_waypoint == 20)
	assert(ctx.blackboard.computed_waypoint == 20)
	assert(ctx.noop_query())
	assert(ctx.blackboard.computed_waypoint == 20)

	-- Mutating blackboard method invalidates computed BlackboardField cache.
	assert(ctx.blackboard.bump_waypoint() == 3)
	assert(ctx.blackboard.computed_waypoint == 30)

	-- Mutating host field via blackboard.set invalidates computed cache too.
	assert(ctx.blackboard.set("waypoint", 5))
	assert(ctx.blackboard.computed_waypoint == 50)

	-- All proxy scopes reject writes and non-string memory keys behave as documented.
	assert(not pcall(function() ctx.injected = 1 end))
	assert(not pcall(function() ctx.blackboard.injected = 1 end))
	assert(not pcall(function() ctx.blackboard.custom.injected = 1 end))
	assert(not pcall(function() ctx.state.injected = 1 end))
	local ok, err = pcall(ctx.state.get, 123)
	assert(not ok and string.find(tostring(err), "state.get: expected string key", 1, true))
	assert(ctx.state.set(123, "bad") == false)
	assert(ctx.state.clear(123) == false)

	-- pairs() on state scope yields all three methods in deterministic order.
	local state_keys_first = {}
	for key in pairs(ctx.state) do
		state_keys_first[#state_keys_first + 1] = key
	end
	local state_keys_second = {}
	for key in pairs(ctx.state) do
		state_keys_second[#state_keys_second + 1] = key
	end
	assert(table.concat(state_keys_first, ",") == table.concat(state_keys_second, ","))
	table.sort(state_keys_first)
	assert(table.concat(state_keys_first, ",") == "clear,get,set")
	return "success"
end
`),
	}
	treeJSON := []byte(`{"schema_version":1,"name":"proxy-contracts","root":{"type":"lua:proxy-contracts"}}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"proxy-contracts.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)
	blackboard := &bt.Blackboard[ecsBlackboard]{Data: ecsBlackboard{Waypoint: 2}}
	status := set.MustBuild("proxy-contracts", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
		Number:     1,
		Blackboard: blackboard,
		Env:        &ecsEnv{},
		Lua:        runtime,
	})
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, runtime.Faults())
	assert.Equal(t, int32(5), blackboard.Data.Waypoint)
	assert.Equal(t, 3, computedCalls)
}

func TestLuaBridgeConcurrentRuntimesWithHostSurface(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]()
	bridge.Field("self_hp", bt.LuaFieldDoc{Type: "int32"}, luascript.Int(0), func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
		return luascript.Int(int64(session.Env().SelfHP))
	})
	bridge.Query("double_hp", bt.LuaFunctionDoc{Returns: "int32"}, luascript.Int(0), func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], _ *bt.HostCall) (luascript.Value, error) {
		return luascript.Int(int64(session.Env().SelfHP * 2)), nil
	})
	bridge.Action("record_hp", bt.LuaActionDoc{Returns: "bool"}, luascript.Bool(true), func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], call *bt.HostCall) (luascript.Value, error) {
		value, err := call.ArgInt(0)
		if err != nil {
			return luascript.Bool(false), nil
		}
		session.Blackboard().Waypoint = int32(value)
		session.MarkBlackboardDirty()
		return luascript.Bool(true), nil
	})
	registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:concurrent-surface",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	local doubled = ctx.double_hp()
	assert(doubled == ctx.self_hp * 2)
	assert(ctx.record_hp(doubled))
	assert(ctx.blackboard.waypoint == doubled)
	return "success"
end
`),
	}
	treeJSON := []byte(`{"schema_version":1,"name":"concurrent-surface","root":{"type":"lua:concurrent-surface"}}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"concurrent-surface.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	var waitGroup sync.WaitGroup
	for worker := range 8 {
		waitGroup.Add(1)
		go func(workerID int) {
			defer waitGroup.Done()
			root := set.MustBuild("concurrent-surface", bt.Empty{})
			runtime, rtErr := bt.NewLuaRuntime(bt.DefaultLuaLimits())
			if !assert.NoError(t, rtErr) {
				return
			}
			blackboard := &bt.Blackboard[ecsBlackboard]{}
			for tickIndex := int64(1); tickIndex <= 20; tickIndex++ {
				expectedHP := int32((workerID+1)*100 + int(tickIndex))
				status := root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
					Number:     tickIndex,
					Blackboard: blackboard,
					Env:        &ecsEnv{SelfHP: expectedHP},
					Lua:        runtime,
				})
				assert.Equal(t, bt.Success, status)
				assert.Empty(t, runtime.Faults())
				assert.Equal(t, expectedHP*2, blackboard.Data.Waypoint)
			}
		}(worker)
	}
	waitGroup.Wait()
}

func TestLuaLazyMemoryScopeSemantics(t *testing.T) {
	t.Parallel()

	t.Run("zero-schema strict leaf faults on undeclared read and rejects write", func(t *testing.T) {
		t.Parallel()
		registry := newECSRegistry(t)
		readLeaf := bt.LuaLeafDescriptor{
			Type:       "lua:read-undeclared",
			APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`
return function(ctx)
	local _ = ctx.state.get("missing")
	return "success"
end
`),
		}
		writeLeaf := bt.LuaLeafDescriptor{
			Type:       "lua:write-undeclared",
			APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`
return function(ctx)
	assert(ctx.state.set("missing", 1) == false)
	assert(ctx.state.clear("missing") == false)
	assert(ctx.blackboard.custom.set("missing", 1) == false)
	assert(ctx.blackboard.custom.clear("missing") == false)
	return "success"
end
`),
		}
		set, err := registry.CompileTreeSet(
			map[string][]byte{
				"read.json":  []byte(`{"schema_version":1,"name":"read","root":{"type":"lua:read-undeclared"}}`),
				"write.json": []byte(`{"schema_version":1,"name":"write","root":{"type":"lua:write-undeclared"}}`),
			},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{readLeaf, writeLeaf}},
		)
		require.NoError(t, err)

		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)

		blackboard := &bt.Blackboard[ecsBlackboard]{}
		status := set.MustBuild("read", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: 1, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		})
		assert.Equal(t, bt.Failure, status)
		require.Len(t, runtime.Faults(), 1)
		assert.Equal(t, bt.LuaFaultRuntimeError, runtime.Faults()[0].Reason)
		assert.Nil(t, blackboard.Shared())
		assert.Nil(t, blackboard.NodeState("root"))

		runtime.ResetFaults()
		status = set.MustBuild("write", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: 2, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		})
		assert.Equal(t, bt.Success, status)
		assert.Empty(t, runtime.Faults())
		assert.Nil(t, blackboard.Shared())
		assert.Nil(t, blackboard.NodeState("root"))
	})

	t.Run("zero-schema bounded dynamic multi-tick transitions and rollback", func(t *testing.T) {
		t.Parallel()
		bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]().WithMemoryPolicy(bt.MemoryPolicyBoundedDynamic)
		registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)

		leaf := bt.LuaLeafDescriptor{
			Type:       "lua:dynamic-phases",
			APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`
return function(ctx)
	if ctx.tick == 1 then
		-- Pure tick: never touches ctx.state or ctx.blackboard.custom.
		return "success"
	elseif ctx.tick == 2 then
		assert(ctx.state.set("counter", 7))
		assert(ctx.blackboard.custom.set("flag", true))
		return "success"
	elseif ctx.tick == 3 then
		-- Pure tick after writes: must preserve committed memory without mutating.
		return "success"
	elseif ctx.tick == 4 then
		-- Mutate then fault: must roll back both scopes completely.
		assert(ctx.state.set("counter", 99))
		assert(ctx.blackboard.custom.set("flag", false))
		error("boom")
	elseif ctx.tick == 5 then
		-- Pure tick after fault: must not commit leaked staged writes.
		return "success"
	elseif ctx.tick == 6 then
		assert(ctx.state.get("counter") == 7)
		assert(ctx.blackboard.custom.get("flag") == true)
		return "success"
	end
	return "failure"
end
`),
		}
		set, err := registry.CompileTreeSet(
			map[string][]byte{"dynamic.json": []byte(`{"schema_version":1,"name":"dynamic","root":{"type":"lua:dynamic-phases"}}`)},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
		)
		require.NoError(t, err)

		root := set.MustBuild("dynamic", bt.Empty{})
		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)
		blackboard := &bt.Blackboard[ecsBlackboard]{}

		// Tick 1: pure tick leaves scopes nil.
		assert.Equal(t, bt.Success, root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{Number: 1, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime}))
		assert.Nil(t, blackboard.Shared())
		assert.Nil(t, blackboard.NodeState("root"))

		// Tick 2: writes commit.
		assert.Equal(t, bt.Success, root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{Number: 2, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime}))
		counter, ok := blackboard.NodeState("root").Get("counter")
		require.True(t, ok)
		assert.Equal(t, int64(7), counter.Int64Value)
		flag, ok := blackboard.Shared().Get("flag")
		require.True(t, ok)
		assert.True(t, flag.BoolValue)

		// Tick 3: pure tick preserves committed values.
		assert.Equal(t, bt.Success, root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{Number: 3, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime}))
		counter, ok = blackboard.NodeState("root").Get("counter")
		require.True(t, ok)
		assert.Equal(t, int64(7), counter.Int64Value)

		// Tick 4: fault rolls back writes.
		assert.Equal(t, bt.Failure, root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{Number: 4, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime}))
		require.Len(t, runtime.Faults(), 1)
		counter, ok = blackboard.NodeState("root").Get("counter")
		require.True(t, ok)
		assert.Equal(t, int64(7), counter.Int64Value)
		flag, ok = blackboard.Shared().Get("flag")
		require.True(t, ok)
		assert.True(t, flag.BoolValue)

		// Tick 5: pure tick after fault sees no leaked dirty state.
		assert.Equal(t, bt.Success, root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{Number: 5, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime}))
		counter, ok = blackboard.NodeState("root").Get("counter")
		require.True(t, ok)
		assert.Equal(t, int64(7), counter.Int64Value)
		flag, ok = blackboard.Shared().Get("flag")
		require.True(t, ok)
		assert.True(t, flag.BoolValue)

		// Tick 6: Lua reads back the committed values from tick 2.
		assert.Equal(t, bt.Success, root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{Number: 6, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime}))
	})

	t.Run("declared schema defaults commit even when leaf never touches memory", func(t *testing.T) {
		t.Parallel()
		registry := newECSRegistry(t)
		noopLeaf := bt.LuaLeafDescriptor{
			Type:       "lua:noop-with-schema",
			APIVersion: bt.LuaLeafAPIVersion,
			StateKeys: []bt.MemoryKeyDeclaration{
				{Name: "retries", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(3)},
			},
			Source: []byte(`return function(ctx) return "success" end`),
		}
		treeJSON := []byte(`{
			"schema_version": 1,
			"name": "defaults-tree",
			"shared_blackboard_keys": [
				{"name": "mode", "type": "string", "default": "patrol"},
				{"name": "seeded", "type": "string", "default": "fallback"}
			],
			"root": {"type": "lua:noop-with-schema"}
		}`)
		set, err := registry.CompileTreeSet(
			map[string][]byte{"defaults.json": treeJSON},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{noopLeaf}},
		)
		require.NoError(t, err)

		root := set.MustBuild("defaults-tree", bt.Empty{})
		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)

		// Host-seed one shared key before first tick; leaf never accesses memory.
		blackboard := &bt.Blackboard[ecsBlackboard]{}
		blackboard.SetSharedValue("seeded", *bt.StringMemoryValue("from-host"))

		for tickNumber := int64(1); tickNumber <= 3; tickNumber++ {
			status := root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
				Number: tickNumber, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
			})
			assert.Equal(t, bt.Success, status)
			assert.Empty(t, runtime.Faults())
		}

		mode, ok := blackboard.Shared().Get("mode")
		require.True(t, ok)
		assert.Equal(t, "patrol", mode.StringValue)
		seeded, ok := blackboard.Shared().Get("seeded")
		require.True(t, ok)
		assert.Equal(t, "from-host", seeded.StringValue)

		retries, ok := blackboard.NodeState("root").Get("retries")
		require.True(t, ok)
		assert.Equal(t, int64(3), retries.Int64Value)
	})

	t.Run("tree replacement resets shared and node state even when new leaf is pure", func(t *testing.T) {
		t.Parallel()
		bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]().WithMemoryPolicy(bt.MemoryPolicyBoundedDynamic)
		registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)

		writerLeaf := bt.LuaLeafDescriptor{
			Type:       "lua:write-both",
			APIVersion: bt.LuaLeafAPIVersion,
			StateKeys: []bt.MemoryKeyDeclaration{
				{Name: "step", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(1)},
			},
			Source: []byte(`
return function(ctx)
	assert(ctx.state.set("step", 42))
	assert(ctx.blackboard.custom.set("origin", "tree-a"))
	return "success"
end
`),
		}
		pureLeaf := bt.LuaLeafDescriptor{
			Type:       "lua:pure-noop",
			APIVersion: bt.LuaLeafAPIVersion,
			Source:     []byte(`return function(ctx) return "success" end`),
		}
		faultLeaf := bt.LuaLeafDescriptor{
			Type:       "lua:fault-leaf",
			APIVersion: bt.LuaLeafAPIVersion,
			Source:     []byte(`return function(ctx) error("replace-fault") end`),
		}
		set, err := registry.CompileTreeSet(
			map[string][]byte{
				"tree-a.json": []byte(`{
					"schema_version": 1,
					"name": "tree-a",
					"shared_blackboard_keys": [{"name": "origin", "type": "string", "default": "init-a"}],
					"root": {"type": "lua:write-both"}
				}`),
				"tree-b.json": []byte(`{
					"schema_version": 1,
					"name": "tree-b",
					"shared_blackboard_keys": [{"name": "phase", "type": "string", "default": "init-b"}],
					"root": {"type": "lua:pure-noop"}
				}`),
				"tree-c.json": []byte(`{
					"schema_version": 1,
					"name": "tree-c",
					"root": {"type": "lua:fault-leaf"}
				}`),
			},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{writerLeaf, pureLeaf, faultLeaf}},
		)
		require.NoError(t, err)

		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)
		blackboard := &bt.Blackboard[ecsBlackboard]{}

		// Tick tree-a to populate shared memory and node state.
		assert.Equal(t, bt.Success, set.MustBuild("tree-a", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: 1, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		origin, ok := blackboard.Shared().Get("origin")
		require.True(t, ok)
		assert.Equal(t, "tree-a", origin.StringValue)
		step, ok := blackboard.NodeState("root").Get("step")
		require.True(t, ok)
		assert.Equal(t, int64(42), step.Int64Value)

		// Tick faulting tree-c: replacement must roll back so tree-a state remains intact.
		assert.Equal(t, bt.Failure, set.MustBuild("tree-c", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: 2, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		origin, ok = blackboard.Shared().Get("origin")
		require.True(t, ok)
		assert.Equal(t, "tree-a", origin.StringValue)
		step, ok = blackboard.NodeState("root").Get("step")
		require.True(t, ok)
		assert.Equal(t, int64(42), step.Int64Value)

		// Tick pure tree-b: old shared memory and node state must be cleared and tree-b defaults installed.
		runtime.ResetFaults()
		assert.Equal(t, bt.Success, set.MustBuild("tree-b", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: 3, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		assert.Empty(t, runtime.Faults())
		_, hasOldOrigin := blackboard.Shared().Get("origin")
		assert.False(t, hasOldOrigin)
		phase, ok := blackboard.Shared().Get("phase")
		require.True(t, ok)
		assert.Equal(t, "init-b", phase.StringValue)
		assert.Nil(t, blackboard.NodeState("root"))
	})

	t.Run("node state reset when tree changes without shared memory", func(t *testing.T) {
		t.Parallel()
		registry := newECSRegistry(t)
		leafA := bt.LuaLeafDescriptor{
			Type:       "lua:state-a",
			APIVersion: bt.LuaLeafAPIVersion,
			StateKeys:  []bt.MemoryKeyDeclaration{{Name: "a_key", Type: bt.MemoryValueTypeInt32, Default: bt.Int32MemoryValue(10)}},
			Source: []byte(`
return function(ctx)
	assert(ctx.state.set("a_key", 25))
	return "success"
end
`),
		}
		leafB := bt.LuaLeafDescriptor{
			Type:       "lua:state-b",
			APIVersion: bt.LuaLeafAPIVersion,
			Source:     []byte(`return function(ctx) return "success" end`),
		}
		set, err := registry.CompileTreeSet(
			map[string][]byte{
				"a.json": []byte(`{"schema_version":1,"name":"a","root":{"type":"lua:state-a"}}`),
				"b.json": []byte(`{"schema_version":1,"name":"b","root":{"type":"lua:state-b"}}`),
			},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leafA, leafB}},
		)
		require.NoError(t, err)

		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)
		blackboard := &bt.Blackboard[ecsBlackboard]{}

		assert.Equal(t, bt.Success, set.MustBuild("a", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: 1, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		assert.Nil(t, blackboard.Shared())
		val, ok := blackboard.NodeState("root").Get("a_key")
		require.True(t, ok)
		assert.Equal(t, int64(25), val.Int64Value)

		// Tick tree b (different treeIdentity and stateSchema, pure leaf): stale nodeState["root"] must be replaced.
		assert.Equal(t, bt.Success, set.MustBuild("b", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: 2, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		_, stillHasOldKey := blackboard.NodeState("root").Get("a_key")
		assert.False(t, stillHasOldKey)
	})
}

func TestLuaArgsPinningEmptyAndNonEmptyCaching(t *testing.T) {
	t.Parallel()

	registry := newECSRegistry(t)
	zeroParamLeaf := bt.LuaLeafDescriptor{
		Type:       "lua:zero-args",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx, args)
	assert(type(args) == "table")
	assert(next(args) == nil)
	return "success"
end
`),
	}
	paramLeaf := bt.LuaLeafDescriptor{
		Type:       "lua:with-args",
		APIVersion: bt.LuaLeafAPIVersion,
		Params:     []bt.LuaLeafParamDescriptor{{Name: "threshold", Kind: bt.LuaLeafParamKindInt32}},
		Source: []byte(`
return function(ctx, args)
	ctx.blackboard.set("waypoint", args.threshold)
	return "success"
end
`),
	}
	set, err := registry.CompileTreeSet(
		map[string][]byte{
			"zero.json":    []byte(`{"schema_version":1,"name":"zero","root":{"type":"lua:zero-args"}}`),
			"param-a.json": []byte(`{"schema_version":1,"name":"param-a","root":{"type":"lua:with-args","params":{"threshold":11}}}`),
			"param-b.json": []byte(`{"schema_version":1,"name":"param-b","root":{"type":"lua:with-args","params":{"threshold":22}}}`),
		},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{zeroParamLeaf, paramLeaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)
	blackboard := &bt.Blackboard[ecsBlackboard]{}

	zeroTree := set.MustBuild("zero", bt.Empty{})
	paramTreeA := set.MustBuild("param-a", bt.Empty{})
	paramTreeB := set.MustBuild("param-b", bt.Empty{})

	// Interleave zero-param and multiple parameterized leaves on one LuaRuntime.
	for tickNumber := int64(1); tickNumber <= 4; tickNumber++ {
		assert.Equal(t, bt.Success, zeroTree.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: tickNumber, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		assert.Equal(t, bt.Success, paramTreeA.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: tickNumber, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		assert.Equal(t, int32(11), blackboard.Data.Waypoint)
		assert.Equal(t, bt.Success, paramTreeB.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
			Number: tickNumber, Blackboard: blackboard, Env: &ecsEnv{}, Lua: runtime,
		}))
		assert.Equal(t, int32(22), blackboard.Data.Waypoint)
	}
	assert.Empty(t, runtime.Faults())
}

func TestLuaSessionGroupCachesPerInvocation(t *testing.T) {
	type resolvedGroup struct {
		id int32
	}

	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
	groupSlot := bridge.AllocGroupSlot()
	nilSlot := bridge.AllocGroupSlot()

	var resolveCalls int32
	resolveGroup := func(session *bt.LuaSession[bt.Empty, bt.Empty]) *resolvedGroup {
		return bt.SessionGroup(session, groupSlot, func(*bt.LuaSession[bt.Empty, bt.Empty]) *resolvedGroup {
			resolveCalls++
			return &resolvedGroup{id: resolveCalls}
		})
	}

	var nilResolveCalls int32
	resolveNilGroup := func(session *bt.LuaSession[bt.Empty, bt.Empty]) *resolvedGroup {
		return bt.SessionGroup(session, nilSlot, func(*bt.LuaSession[bt.Empty, bt.Empty]) *resolvedGroup {
			nilResolveCalls++
			return nil
		})
	}

	bridge.Query("first_id", bt.LuaFunctionDoc{Returns: "int32"}, luascript.Int(0),
		func(session *bt.LuaSession[bt.Empty, bt.Empty], _ *bt.HostCall) (luascript.Value, error) {
			return luascript.Int(int64(resolveGroup(session).id)), nil
		})
	bridge.Query("second_id", bt.LuaFunctionDoc{Returns: "int32"}, luascript.Int(0),
		func(session *bt.LuaSession[bt.Empty, bt.Empty], _ *bt.HostCall) (luascript.Value, error) {
			return luascript.Int(int64(resolveGroup(session).id)), nil
		})
	bridge.Query("is_nil_group", bt.LuaFunctionDoc{Returns: "bool"}, luascript.Bool(false),
		func(session *bt.LuaSession[bt.Empty, bt.Empty], _ *bt.HostCall) (luascript.Value, error) {
			return luascript.Bool(resolveNilGroup(session) == nil), nil
		})

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:group-cache",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	local a = ctx.first_id()
	local b = ctx.second_id()
	local c = ctx.first_id()
	if a ~= b or b ~= c then
		error("expected same cached group instance within one invocation")
	end
	if not ctx.is_nil_group() or not ctx.is_nil_group() then
		error("expected cached nil group")
	end
	return "success"
end
`),
	}
	treeJSON := []byte(`{"schema_version":1,"name":"cache","root":{"type":"lua:group-cache"}}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"cache.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	root := set.MustBuild("cache", bt.Empty{})
	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)

	tick := &bt.Tick[bt.Empty, bt.Empty]{
		Number:     1,
		Blackboard: &bt.Blackboard[bt.Empty]{},
		Lua:        runtime,
	}
	assert.Equal(t, bt.Success, root.Tick(tick))
	assert.Equal(t, int32(1), resolveCalls)
	assert.Equal(t, int32(1), nilResolveCalls)

	tick.Number = 2
	assert.Equal(t, bt.Success, root.Tick(tick))
	assert.Equal(t, int32(2), resolveCalls)
	assert.Equal(t, int32(2), nilResolveCalls)

	// Nil session or negative slot falls back directly to resolve.
	var fallbackCalls int32
	got := bt.SessionGroup(nil, -1, func(*bt.LuaSession[bt.Empty, bt.Empty]) *resolvedGroup {
		fallbackCalls++
		return &resolvedGroup{id: 99}
	})
	require.NotNil(t, got)
	assert.Equal(t, int32(99), got.id)
	assert.Equal(t, int32(1), fallbackCalls)
}

func TestLuaFaultOwnerAttribution(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:always-error",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx, args)
	error("entity fault")
end
`),
	}
	treeJSON := []byte(`{"schema_version":1,"name":"owner-fault","root":{"type":"lua:always-error"}}`)
	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"owner-fault.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	root := treeSet.MustBuild("owner-fault", bt.Empty{})
	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)

	firstBlackboard := &bt.Blackboard[bt.Empty]{}
	secondBlackboard := &bt.Blackboard[bt.Empty]{}

	assert.Equal(t, bt.Failure, root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
		Number:     7,
		Owner:      101,
		Blackboard: firstBlackboard,
		Lua:        runtime,
	}))
	assert.Equal(t, bt.Failure, root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
		Number:     7,
		Owner:      202,
		Blackboard: secondBlackboard,
		Lua:        runtime,
	}))

	faults := runtime.Faults()
	require.Len(t, faults, 2)
	assert.Equal(t, int64(7), faults[0].Tick)
	assert.Equal(t, uint64(101), faults[0].Owner)
	assert.Equal(t, bt.LuaFaultRuntimeError, faults[0].Reason)
	assert.Equal(t, int64(7), faults[1].Tick)
	assert.Equal(t, uint64(202), faults[1].Owner)
	assert.Equal(t, bt.LuaFaultRuntimeError, faults[1].Reason)
	assert.Equal(t, faults[0].NodePath, faults[1].NodePath)
	assert.Equal(t, faults[0].LeafType, faults[1].LeafType)
}

func TestLuaFaultOwnerPreCallTickBudgetExhausted(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:spin",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx, args)
	while true do end
end
`),
	}
	treeJSON := []byte(`{"schema_version":1,"name":"budget-owner","root":{"type":"lua:spin"}}`)
	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"budget-owner.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	limits := bt.DefaultLuaLimits()
	limits.MaxExecutionUnitsPerCall = 2000
	limits.TickExecutionUnitBudget = 500
	runtime, err := bt.NewLuaRuntime(limits)
	require.NoError(t, err)

	root := treeSet.MustBuild("budget-owner", bt.Empty{})

	assert.Equal(t, bt.Failure, root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
		Number:     3,
		Owner:      1001,
		Blackboard: &bt.Blackboard[bt.Empty]{},
		Lua:        runtime,
	}))
	assert.Equal(t, bt.Failure, root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
		Number:     3,
		Owner:      2002,
		Blackboard: &bt.Blackboard[bt.Empty]{},
		Lua:        runtime,
	}))

	faults := runtime.Faults()
	require.Len(t, faults, 2)

	assert.Equal(t, int64(3), faults[0].Tick)
	assert.Equal(t, uint64(1001), faults[0].Owner)
	assert.Equal(t, bt.LuaFaultTickBudgetExhausted, faults[0].Reason)
	assert.Positive(t, faults[0].ExecutionUnits)

	assert.Equal(t, int64(3), faults[1].Tick)
	assert.Equal(t, uint64(2002), faults[1].Owner)
	assert.Equal(t, bt.LuaFaultTickBudgetExhausted, faults[1].Reason)
	assert.Zero(t, faults[1].ExecutionUnits)
}

func TestLuaFaultOwnerJSONSerialization(t *testing.T) {
	t.Parallel()

	zeroOwnerFault := bt.LuaFault{
		Tick:       1,
		TreeSource: "tree.json",
		NodePath:   "root",
		LeafType:   "lua:test",
		Reason:     bt.LuaFaultRuntimeError,
		Detail:     "boom",
	}
	encodedZero, err := json.Marshal(zeroOwnerFault)
	require.NoError(t, err)

	var decodedMap map[string]any
	require.NoError(t, json.Unmarshal(encodedZero, &decodedMap))
	_, hasOwnerKey := decodedMap["owner"]
	assert.False(t, hasOwnerKey, "zero Owner must omit owner key from JSON")

	nonZeroOwnerFault := zeroOwnerFault
	nonZeroOwnerFault.Owner = 0x123456789abcdef0
	encodedNonZero, err := json.Marshal(nonZeroOwnerFault)
	require.NoError(t, err)
	assert.Contains(t, string(encodedNonZero), `"owner":1311768467463790320`)

	var roundTripped bt.LuaFault
	require.NoError(t, json.Unmarshal(encodedNonZero, &roundTripped))
	assert.Equal(t, nonZeroOwnerFault, roundTripped)
}

func TestLuaFaultOwnerRetainedAcrossRingBufferOverflow(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:ring-error",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx, args)
	error("overflow fault")
end
`),
	}
	treeJSON := []byte(`{"schema_version":1,"name":"ring-owner","root":{"type":"lua:ring-error"}}`)
	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"ring-owner.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	limits := bt.DefaultLuaLimits()
	limits.MaxRetainedFaults = 2
	runtime, err := bt.NewLuaRuntime(limits)
	require.NoError(t, err)

	root := treeSet.MustBuild("ring-owner", bt.Empty{})
	owners := []uint64{11, 22, 33, 44}
	for _, owner := range owners {
		assert.Equal(t, bt.Failure, root.Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     1,
			Owner:      owner,
			Blackboard: &bt.Blackboard[bt.Empty]{},
			Lua:        runtime,
		}))
	}

	faults := runtime.Faults()
	require.Len(t, faults, 2)
	assert.Equal(t, uint64(33), faults[0].Owner)
	assert.Equal(t, uint64(44), faults[1].Owner)
}

func TestLuaBridgeBlackboardReadIncludesNullaryReadOnlyMethods(t *testing.T) {
	t.Parallel()

	var (
		callOrder          []string
		mutatingCalls      int
		parameterizedCalls int
		shadowedFieldCalls int
		observedArgCount   = -1
		observedFirstArg   luascript.Value
	)

	bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]()
	bridge.BlackboardField(
		"computed_double",
		bt.LuaFieldDoc{Name: "computed_double", Type: "int32"},
		luascript.Int(0),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			return luascript.Int(int64(session.Blackboard().Waypoint * 2))
		},
	)
	bridge.BlackboardField(
		"shadowed",
		bt.LuaFieldDoc{Name: "shadowed", Type: "string"},
		luascript.String("from_field"),
		func(*bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			shadowedFieldCalls++
			return luascript.String("from_field")
		},
	)
	bridge.BlackboardMethod(
		"shadowed",
		false,
		bt.LuaFunctionDoc{Returns: "string"},
		luascript.String("from_method"),
		func(_ *bt.LuaSession[ecsBlackboard, *ecsEnv], _ *bt.HostCall) (luascript.Value, error) {
			callOrder = append(callOrder, "shadowed")
			return luascript.String("from_method"), nil
		},
	)
	bridge.BlackboardMethod(
		"alpha_summary",
		false,
		bt.LuaFunctionDoc{Returns: "string"},
		luascript.String("probe_summary"),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], call *bt.HostCall) (luascript.Value, error) {
			callOrder = append(callOrder, "alpha_summary")
			observedArgCount = len(call.Args())
			observedFirstArg = call.Arg(0)
			call.ChargeExecution(2500)
			return luascript.String(fmt.Sprintf("wp=%d", session.Blackboard().Waypoint)), nil
		},
	)
	bridge.BlackboardMethod(
		"maybe_target",
		false,
		bt.LuaFunctionDoc{Returns: "string|nil"},
		luascript.Nil(),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], _ *bt.HostCall) (luascript.Value, error) {
			callOrder = append(callOrder, "maybe_target")
			if !session.Blackboard().Alerted {
				return luascript.Nil(), nil
			}
			return luascript.String("intruder"), nil
		},
	)
	bridge.BlackboardMethod(
		"bump_waypoint",
		true,
		bt.LuaFunctionDoc{Returns: "int32"},
		luascript.Int(0),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], _ *bt.HostCall) (luascript.Value, error) {
			mutatingCalls++
			session.Blackboard().Waypoint++
			session.MarkBlackboardDirty()
			return luascript.Int(int64(session.Blackboard().Waypoint)), nil
		},
	)
	bridge.BlackboardMethod(
		"waypoint_plus",
		false,
		bt.LuaFunctionDoc{
			Parameters: []bt.LuaFunctionParamDoc{{Name: "delta", Type: "int32"}},
			Returns:    "int32",
		},
		luascript.Int(0),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv], call *bt.HostCall) (luascript.Value, error) {
			parameterizedCalls++
			delta, err := call.ArgInt(0)
			if err != nil {
				return luascript.Nil(), err
			}
			return luascript.Int(int64(session.Blackboard().Waypoint) + delta), nil
		},
	)

	registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:read-nullary-methods",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	local initial = ctx.blackboard.read("extra", 123)
	assert(initial.home_x == 7)
	assert(initial.waypoint == 2)
	assert(initial.computed_double == 4)
	assert(initial.alpha_summary == "wp=2")
	assert(initial.maybe_target == nil)
	assert(initial.shadowed == "from_method")
	assert(initial.bump_waypoint == nil)
	assert(initial.waypoint_plus == nil)

	-- Snapshot table must be frozen.
	local ok = pcall(function()
		initial.alpha_summary = "mutated"
	end)
	assert(not ok)

	-- Stage writes via blackboard.set and a mutating method, then re-read.
	assert(ctx.blackboard.set("alerted", true))
	assert(ctx.blackboard.bump_waypoint() == 3)

	local updated = ctx.blackboard.read()
	assert(updated.waypoint == 3)
	assert(updated.computed_double == 6)
	assert(updated.alpha_summary == "wp=3")
	assert(updated.maybe_target == "intruder")
	assert(updated.shadowed == "from_method")
	assert(updated.bump_waypoint == nil)
	assert(updated.waypoint_plus == nil)
	return "success"
end
`),
	}

	// Probe validation should succeed for a leaf reading a nullary method from the snapshot.
	require.NoError(t, registry.ValidateLuaLeaf(bt.LuaLeafDescriptor{
		Type:       "lua:probe-read-nullary",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	local snapshot = ctx.blackboard.read()
	assert(snapshot.alpha_summary == "probe_summary")
	assert(snapshot.shadowed == "from_method")
	assert(snapshot.maybe_target == nil)
	return "success"
end
`),
	}))

	treeJSON := []byte(`{"schema_version":1,"name":"read-nullary","root":{"type":"lua:read-nullary-methods"}}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"read-nullary.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)
	blackboard := &bt.Blackboard[ecsBlackboard]{Data: ecsBlackboard{HomeX: 7, Waypoint: 2}}
	status := set.MustBuild("read-nullary", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
		Number:     1,
		Blackboard: blackboard,
		Env:        &ecsEnv{},
		Lua:        runtime,
	})
	require.Empty(t, runtime.Faults())
	require.Equal(t, bt.Success, status)
	assert.Equal(t, int32(3), blackboard.Data.Waypoint)
	assert.True(t, blackboard.Data.Alerted)
	assert.Zero(t, shadowedFieldCalls)
	assert.Zero(t, parameterizedCalls)
	assert.Equal(t, 1, mutatingCalls)
	assert.Equal(t, 0, observedArgCount)
	assert.True(t, observedFirstArg.IsNil())
	assert.Equal(t, []string{
		"alpha_summary", "maybe_target", "shadowed",
		"alpha_summary", "maybe_target", "shadowed",
	}, callOrder)
	// Two snapshot calls each charged 2500 execution units from alpha_summary.
	assert.GreaterOrEqual(t, runtime.TickExecutionUnitsUsed(), uint64(5000))
}

func TestLuaBridgeBlackboardReadOnlyNullaryMethodsVsNonSnapshotMethods(t *testing.T) {
	t.Parallel()

	t.Run("only nullary read-only method registers read", func(t *testing.T) {
		t.Parallel()

		bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
		bridge.BlackboardMethod(
			"status_label",
			false,
			bt.LuaFunctionDoc{Returns: "string"},
			luascript.String("idle"),
			func(*bt.LuaSession[bt.Empty, bt.Empty], *bt.HostCall) (luascript.Value, error) {
				return luascript.String("patrolling"), nil
			},
		)
		registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)

		spec, err := registry.LuaLeafAPIMetadata()
		require.NoError(t, err)
		queryNames := make(map[string]struct{}, len(spec.Queries))
		for _, query := range spec.Queries {
			queryNames[query.Name] = struct{}{}
		}
		assert.Contains(t, queryNames, "blackboard.read")
		assert.Contains(t, queryNames, "blackboard.status_label")
		assert.NotContains(t, queryNames, "blackboard.get")
		assert.NotContains(t, queryNames, "blackboard.set")
		assert.NotContains(t, queryNames, "blackboard.clear")

		leaf := bt.LuaLeafDescriptor{
			Type:       "lua:only-nullary-method",
			APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`
return function(ctx)
	local snapshot = ctx.blackboard.read()
	assert(snapshot.status_label == "patrolling")
	assert(ctx.blackboard.get == nil)
	assert(ctx.blackboard.set == nil)
	assert(ctx.blackboard.clear == nil)
	return "success"
end
`),
		}
		require.NoError(t, registry.ValidateLuaLeaf(bt.LuaLeafDescriptor{
			Type:       "lua:only-nullary-probe",
			APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`
return function(ctx)
	assert(ctx.blackboard.read().status_label == "idle")
	return "success"
end
`),
		}))
		treeJSON := []byte(`{"schema_version":1,"name":"only-nullary","root":{"type":"lua:only-nullary-method"}}`)
		set, err := registry.CompileTreeSet(
			map[string][]byte{"only-nullary.json": treeJSON},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
		)
		require.NoError(t, err)

		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)
		status := set.MustBuild("only-nullary", bt.Empty{}).Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     1,
			Blackboard: &bt.Blackboard[bt.Empty]{},
			Lua:        runtime,
		})
		require.Empty(t, runtime.Faults())
		assert.Equal(t, bt.Success, status)
	})

	t.Run("only mutating or parameterized methods keeps memory shortcuts", func(t *testing.T) {
		t.Parallel()

		bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
		bridge.BlackboardMethod(
			"mutate_only",
			true,
			bt.LuaFunctionDoc{Returns: "bool"},
			luascript.Bool(true),
			func(*bt.LuaSession[bt.Empty, bt.Empty], *bt.HostCall) (luascript.Value, error) {
				return luascript.Bool(true), nil
			},
		)
		bridge.BlackboardMethod(
			"lookup_key",
			false,
			bt.LuaFunctionDoc{
				Parameters: []bt.LuaFunctionParamDoc{{Name: "key", Type: "string"}},
				Returns:    "string",
			},
			luascript.String("probe"),
			func(_ *bt.LuaSession[bt.Empty, bt.Empty], call *bt.HostCall) (luascript.Value, error) {
				key, err := call.ArgString(0)
				if err != nil {
					return luascript.Nil(), err
				}
				return luascript.String(key), nil
			},
		)
		registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)

		spec, err := registry.LuaLeafAPIMetadata()
		require.NoError(t, err)
		queryNames := make(map[string]struct{}, len(spec.Queries))
		for _, query := range spec.Queries {
			queryNames[query.Name] = struct{}{}
		}
		assert.NotContains(t, queryNames, "blackboard.read")
		assert.Contains(t, queryNames, "blackboard.get")
		assert.Contains(t, queryNames, "blackboard.set")
		assert.Contains(t, queryNames, "blackboard.clear")

		leaf := bt.LuaLeafDescriptor{
			Type:       "lua:no-snapshot-methods",
			APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`
return function(ctx)
	assert(ctx.blackboard.read == nil)
	assert(ctx.blackboard.set("flag", true))
	assert(ctx.blackboard.get("flag") == true)
	assert(ctx.blackboard.clear("flag"))
	assert(ctx.blackboard.get("flag") == nil)
	assert(ctx.blackboard.mutate_only() == true)
	assert(ctx.blackboard.lookup_key("abc") == "abc")
	return "success"
end
`),
		}
		treeJSON := []byte(`{
			"schema_version": 1,
			"name": "no-snapshot-methods",
			"shared_blackboard_keys": [{"name": "flag", "type": "bool"}],
			"root": {"type": "lua:no-snapshot-methods"}
		}`)
		set, err := registry.CompileTreeSet(
			map[string][]byte{"no-snapshot-methods.json": treeJSON},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
		)
		require.NoError(t, err)

		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)
		status := set.MustBuild("no-snapshot-methods", bt.Empty{}).Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     1,
			Blackboard: &bt.Blackboard[bt.Empty]{},
			Lua:        runtime,
		})
		require.Empty(t, runtime.Faults())
		assert.Equal(t, bt.Success, status)
	})
}

func TestLuaBridgeBlackboardReadPropagatesMethodErrorAndRollsBack(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]()
	bridge.BlackboardMethod(
		"failing_reader",
		false,
		bt.LuaFunctionDoc{Returns: "string"},
		luascript.String("ok"),
		func(*bt.LuaSession[ecsBlackboard, *ecsEnv], *bt.HostCall) (luascript.Value, error) {
			return luascript.Nil(), fmt.Errorf("snapshot reader boom")
		},
	)
	registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)

	caughtLeaf := bt.LuaLeafDescriptor{
		Type:       "lua:read-error-caught",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	local ok, message = pcall(ctx.blackboard.read)
	assert(not ok)
	assert(string.find(tostring(message), "snapshot reader boom", 1, true) ~= nil)
	assert(ctx.blackboard.set("waypoint", 9))
	return "success"
end
`),
	}
	uncaughtLeaf := bt.LuaLeafDescriptor{
		Type:       "lua:read-error-uncaught",
		APIVersion: bt.LuaLeafAPIVersion,
		Source: []byte(`
return function(ctx)
	assert(ctx.blackboard.set("waypoint", 99))
	ctx.blackboard.read()
	return "success"
end
`),
	}

	set, err := registry.CompileTreeSet(
		map[string][]byte{
			"caught.json":   []byte(`{"schema_version":1,"name":"caught","root":{"type":"lua:read-error-caught"}}`),
			"uncaught.json": []byte(`{"schema_version":1,"name":"uncaught","root":{"type":"lua:read-error-uncaught"}}`),
		},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{caughtLeaf, uncaughtLeaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)

	blackboard := &bt.Blackboard[ecsBlackboard]{Data: ecsBlackboard{Waypoint: 1}}
	status := set.MustBuild("caught", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
		Number:     1,
		Blackboard: blackboard,
		Env:        &ecsEnv{},
		Lua:        runtime,
	})
	require.Empty(t, runtime.Faults())
	require.Equal(t, bt.Success, status)
	assert.Equal(t, int32(9), blackboard.Data.Waypoint)

	status = set.MustBuild("uncaught", bt.Empty{}).Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{
		Number:     2,
		Blackboard: blackboard,
		Env:        &ecsEnv{},
		Lua:        runtime,
	})
	assert.Equal(t, bt.Failure, status)
	require.Len(t, runtime.Faults(), 1)
	assert.Equal(t, bt.LuaFaultRuntimeError, runtime.Faults()[0].Reason)
	assert.Contains(t, runtime.Faults()[0].Detail, "snapshot reader boom")
	// Staged write to waypoint=99 must be rolled back.
	assert.Equal(t, int32(9), blackboard.Data.Waypoint)
}

func BenchmarkLuaLeafTick(b *testing.B) {
	bridge := bt.MustNewLuaBridge[ecsBlackboard, *ecsEnv]()
	bridge.Field(
		"self_hp",
		bt.LuaFieldDoc{Name: "self_hp", Type: "int32"},
		luascript.Int(100),
		func(session *bt.LuaSession[ecsBlackboard, *ecsEnv]) luascript.Value {
			return luascript.Int(int64(session.Env().SelfHP))
		},
	)
	registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)

	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:hp-threshold",
		APIVersion: bt.LuaLeafAPIVersion,
		Params:     []bt.LuaLeafParamDescriptor{{Name: "minHP", Kind: bt.LuaLeafParamKindInt32}},
		Source: []byte(`
return function(ctx, args)
	if ctx.self_hp < args.minHP or ctx.blackboard.alerted then
		return "success"
	end
	return "failure"
end
`),
	}
	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "bench",
		"root": {"type": "lua:hp-threshold", "params": {"minHP": 30}}
	}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"bench.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(b, err)

	root := set.MustBuild("bench", bt.Empty{})
	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(b, err)

	blackboard := &bt.Blackboard[ecsBlackboard]{Data: ecsBlackboard{HomeX: 5}}
	env := &ecsEnv{SelfHP: 20}
	tick := bt.Tick[ecsBlackboard, *ecsEnv]{
		Blackboard: blackboard,
		Env:        env,
		Lua:        runtime,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for index := range b.N {
		tick.Number = int64(index + 1)
		if root.Tick(&tick) != bt.Success {
			b.Fatal("expected success")
		}
	}
}
