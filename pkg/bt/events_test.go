// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"strings"
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

type eventEnv struct {
	events []bt.Event
}

func newEventRegistry(t *testing.T) *bt.Registry[bt.Empty, *eventEnv, bt.Empty] {
	t.Helper()
	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(t, err)
	bridge.WithEventSink(func(env *eventEnv, event bt.Event) {
		env.events = append(env.events, event)
	})
	registry := bt.NewRegistry[bt.Empty, *eventEnv, bt.Empty]()
	registry.SetLuaBridge(bridge)
	return registry
}

// tickEventLeaf compiles source as the whole tree's single leaf and ticks it
// once, returning the status and the events the sink actually received.
func tickEventLeaf(t *testing.T, source string) (bt.Status, []bt.Event, []bt.LuaFault) {
	t.Helper()
	registry := newEventRegistry(t)
	leaf := bt.LuaLeafDescriptor{
		Type:       "lua:emitter",
		APIVersion: bt.LuaLeafAPIVersion,
		Source:     []byte(source),
	}
	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "emitter",
		"root": { "type": "lua:emitter" }
	}`)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"emitter.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{leaf}},
	)
	require.NoError(t, err)

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)

	env := &eventEnv{}
	status := set.MustBuild("emitter", bt.Empty{}).Tick(&bt.Tick[bt.Empty, *eventEnv]{
		Number:     1,
		Blackboard: &bt.Blackboard[bt.Empty]{},
		Env:        env,
		Lua:        runtime,
	})
	return status, env.events, runtime.Faults()
}

func TestEventsChannelCommitsOnRunningAndSuccess(t *testing.T) {
	t.Parallel()

	for _, outcome := range []struct {
		status   string
		expected bt.Status
	}{
		{status: "running", expected: bt.Running},
		{status: "success", expected: bt.Success},
	} {
		t.Run(outcome.status, func(t *testing.T) {
			t.Parallel()

			status, events, faults := tickEventLeaf(t, `
return function(ctx, args)
	if not ctx.emit("first", { tick = ctx.tick }) then
		return "failure"
	end
	if not ctx.emit("second") then
		return "failure"
	end
	return "`+outcome.status+`"
end
`)
			assert.Equal(t, outcome.expected, status)
			assert.Empty(t, faults)
			require.Len(t, events, 2)
			assert.Equal(t, "first", events[0].Name)
			assert.Equal(t, map[string]any{"tick": int64(1)}, events[0].Payload)
			assert.Equal(t, "second", events[1].Name)
			assert.Nil(t, events[1].Payload)
		})
	}
}

func TestEventsChannelDiscardsOnFailure(t *testing.T) {
	t.Parallel()

	status, events, faults := tickEventLeaf(t, `
return function(ctx, args)
	ctx.emit("alert")
	return "failure"
end
`)
	assert.Equal(t, bt.Failure, status)
	assert.Empty(t, faults)
	assert.Empty(t, events)
}

func TestEventsChannelRollsBackOnFault(t *testing.T) {
	t.Parallel()

	status, events, faults := tickEventLeaf(t, `
return function(ctx, args)
	ctx.emit("alert")
	return "not-a-status"
end
`)
	assert.Equal(t, bt.Failure, status)
	assert.Len(t, faults, 1)
	assert.Empty(t, events)
}

func TestEventsChannelConvertsPayloadValues(t *testing.T) {
	t.Parallel()

	status, events, faults := tickEventLeaf(t, `
return function(ctx, args)
	ctx.emit("flag", true)
	ctx.emit("count", 7)
	ctx.emit("ratio", 1.5)
	ctx.emit("label", "wounded")
	ctx.emit("list", { 1, 2, 3 })
	ctx.emit("nested", { outer = { inner = { 4, 5 } } })
	return "success"
end
`)
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	require.Len(t, events, 6)
	assert.Equal(t, true, events[0].Payload)
	assert.Equal(t, int64(7), events[1].Payload)
	assert.InDelta(t, 1.5, events[2].Payload, 0)
	assert.Equal(t, "wounded", events[3].Payload)
	assert.Equal(t, []any{int64(1), int64(2), int64(3)}, events[4].Payload)
	assert.Equal(t, map[string]any{
		"outer": map[string]any{"inner": []any{int64(4), int64(5)}},
	}, events[5].Payload)
}

func TestEventsChannelRejectsInvalidNames(t *testing.T) {
	t.Parallel()

	status, events, faults := tickEventLeaf(t, `
return function(ctx, args)
	if ctx.emit("") then
		return "failure"
	end
	if ctx.emit(string.rep("n", 65)) then
		return "failure"
	end
	if ctx.emit(42) then
		return "failure"
	end
	if ctx.emit("\xff\xfe") then
		return "failure"
	end
	if ctx.emit("a" .. string.char(0) .. "b") then
		return "failure"
	end
	if not ctx.emit(string.rep("n", 64)) then
		return "failure"
	end
	return "success"
end
`)
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	require.Len(t, events, 1)
	assert.Equal(t, strings.Repeat("n", bt.MaxEventNameBytes), events[0].Name)
}

func TestEventsChannelRejectsUnrepresentablePayloads(t *testing.T) {
	t.Parallel()

	status, events, faults := tickEventLeaf(t, `
return function(ctx, args)
	if ctx.emit("nan", 0.0 / 0.0) then
		return "failure"
	end
	if ctx.emit("infinite", 1.0 / 0.0) then
		return "failure"
	end
	if ctx.emit("callable", function() return 1 end) then
		return "failure"
	end
	if ctx.emit("bad_utf8_payload", "\xff\xfe") then
		return "failure"
	end
	if ctx.emit("bad_utf8_key", { ["\xff\xfe"] = 1 }) then
		return "failure"
	end

	local deep = { leaf = 1 }
	for _ = 1, 16 do
		deep = { child = deep }
	end
	if ctx.emit("too_deep", deep) then
		return "failure"
	end

	local allowed = { leaf = 1 }
	for _ = 1, 15 do
		allowed = { child = allowed }
	end
	if not ctx.emit("deep_enough", allowed) then
		return "failure"
	end
	return "success"
end
`)
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	require.Len(t, events, 1)
	assert.Equal(t, "deep_enough", events[0].Name)
}

func TestEventsChannelMetadataNamesTheChannel(t *testing.T) {
	t.Parallel()

	spec, err := newEventRegistry(t).LuaLeafAPIMetadata()
	require.NoError(t, err)

	require.Len(t, spec.Actions, 1)
	assert.Equal(t, "emit", spec.Actions[0].Name)
	assert.Equal(t, bt.LuaEventsChannel, spec.Actions[0].Channel)

	require.Len(t, spec.Channels, 1)
	assert.Equal(t, bt.LuaEventsChannel, spec.Channels[0].Name)
	assert.Equal(t, []string{"emit"}, spec.Channels[0].Actions)
	assert.NotEmpty(t, spec.Channels[0].Description)

	assert.Equal(t, bt.MaxEventNameBytes, spec.Limits.MaxEventNameBytes)
	assert.Equal(t, bt.MaxEventPayloadDepth, spec.Limits.MaxEventPayloadDepth)
}

func TestNoEventSinkLeavesContextWithoutEmit(t *testing.T) {
	t.Parallel()

	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(t, err)
	registry := bt.NewRegistry[bt.Empty, *eventEnv, bt.Empty]()
	registry.SetLuaBridge(bridge)

	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	assert.Empty(t, spec.Actions)
	assert.Empty(t, spec.Channels)
}

func TestHostChannelsAreReportedAlongsideEvents(t *testing.T) {
	t.Parallel()

	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(t, err)
	bridge.WithEventSink(func(env *eventEnv, event bt.Event) {
		env.events = append(env.events, event)
	})
	bridge.Action(
		"order_move",
		bt.LuaActionDoc{Channel: "orders", Returns: "bool"},
		luascript.Bool(false),
		func(_ *bt.LuaSession[bt.Empty, *eventEnv], _ *bt.HostCall) (luascript.Value, error) {
			return luascript.Bool(true), nil
		},
	)
	registry := bt.NewRegistry[bt.Empty, *eventEnv, bt.Empty]()
	registry.SetLuaBridge(bridge)

	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	require.Len(t, spec.Channels, 2)
	assert.Equal(t, bt.LuaEventsChannel, spec.Channels[0].Name)
	assert.Equal(t, "orders", spec.Channels[1].Name)
	assert.Equal(t, []string{"order_move"}, spec.Channels[1].Actions)
	assert.Empty(t, spec.Channels[1].Description)
}

func TestContextEmitIsReservedForTheEventsChannel(t *testing.T) {
	t.Parallel()

	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(t, err)

	assert.PanicsWithValue(t, `bt: LuaBridge.Action name "emit" is reserved`, func() {
		bridge.Action(
			"emit",
			bt.LuaActionDoc{Returns: "bool"},
			luascript.Bool(false),
			func(_ *bt.LuaSession[bt.Empty, *eventEnv], _ *bt.HostCall) (luascript.Value, error) {
				return luascript.Bool(true), nil
			},
		)
	})
	assert.PanicsWithValue(t, `bt: LuaBridge.Query name "emit" is reserved`, func() {
		bridge.Query(
			"emit",
			bt.LuaFunctionDoc{Returns: "bool"},
			luascript.Bool(false),
			func(_ *bt.LuaSession[bt.Empty, *eventEnv], _ *bt.HostCall) (luascript.Value, error) {
				return luascript.Bool(true), nil
			},
		)
	})
	assert.PanicsWithValue(t, `bt: LuaBridge.Field name "emit" is reserved`, func() {
		bridge.Field(
			"emit",
			bt.LuaFieldDoc{Type: "bool"},
			luascript.Bool(false),
			func(_ *bt.LuaSession[bt.Empty, *eventEnv]) luascript.Value {
				return luascript.Bool(false)
			},
		)
	})
}

func TestWithEventSinkRejectsNilSink(t *testing.T) {
	t.Parallel()

	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(t, err)
	assert.PanicsWithValue(t, "bt: LuaBridge.WithEventSink requires a non-nil sink", func() {
		bridge.WithEventSink(nil)
	})
}
