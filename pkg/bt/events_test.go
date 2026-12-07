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
	assert.PanicsWithValue(t, "bt: LuaBridge.WithEventViewSink requires a non-nil sink", func() {
		bridge.WithEventViewSink(nil)
	})
}

func tickEventViewLeaf(t *testing.T, source string, sink func(*eventEnv, bt.EventView)) (bt.Status, *eventEnv, []bt.LuaFault) {
	t.Helper()
	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(t, err)
	bridge.WithEventViewSink(sink)
	registry := bt.NewRegistry[bt.Empty, *eventEnv, bt.Empty]()
	registry.SetLuaBridge(bridge)

	set, err := registry.CompileTreeSet(
		map[string][]byte{"emitter.json": []byte(`{
			"schema_version": 1,
			"name": "emitter",
			"root": { "type": "lua:emitter" }
		}`)},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{{
			Type:       "lua:emitter",
			APIVersion: bt.LuaLeafAPIVersion,
			Source:     []byte(source),
		}}},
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
	return status, env, runtime.Faults()
}

func TestEventViewSinkCommitsDiscardsAndRollsBack(t *testing.T) {
	t.Parallel()

	for _, outcome := range []struct {
		status   string
		expected bt.Status
		wantLen  int
	}{
		{status: "running", expected: bt.Running, wantLen: 2},
		{status: "success", expected: bt.Success, wantLen: 2},
		{status: "failure", expected: bt.Failure, wantLen: 0},
	} {
		t.Run(outcome.status, func(t *testing.T) {
			t.Parallel()
			status, env, faults := tickEventViewLeaf(t, `
return function(ctx)
	if not ctx.emit("first", { tick = ctx.tick }) then
		return "failure"
	end
	if not ctx.emit("second") then
		return "failure"
	end
	return "`+outcome.status+`"
end
`, func(env *eventEnv, event bt.EventView) {
				env.events = append(env.events, event.ToEvent())
			})
			assert.Equal(t, outcome.expected, status)
			assert.Empty(t, faults)
			require.Len(t, env.events, outcome.wantLen)
			if outcome.wantLen == 2 {
				assert.Equal(t, "first", env.events[0].Name)
				assert.Equal(t, map[string]any{"tick": int64(1)}, env.events[0].Payload)
				assert.Equal(t, "second", env.events[1].Name)
				assert.Nil(t, env.events[1].Payload)
			}
		})
	}

	// Fault rolls back staged EventViews.
	status, env, faults := tickEventViewLeaf(t, `
return function(ctx)
	ctx.emit("alert", { level = 3 })
	return "not-a-status"
end
`, func(env *eventEnv, event bt.EventView) {
		env.events = append(env.events, event.ToEvent())
	})
	assert.Equal(t, bt.Failure, status)
	assert.Len(t, faults, 1)
	assert.Empty(t, env.events)
}

func TestEventViewSinkConvertsAllPayloadTypesAndAccessors(t *testing.T) {
	t.Parallel()

	var observedEvents []bt.Event
	var checkedAccessors bool
	status, _, faults := tickEventViewLeaf(t, `
return function(ctx)
	ctx.emit("nil_val")
	ctx.emit("flag", true)
	ctx.emit("count", 7)
	ctx.emit("ratio", 1.5)
	ctx.emit("label", "wounded")
	ctx.emit("empty", {})
	ctx.emit("list", { 1, 2, 3 })
	ctx.emit("nested", { outer = { inner = { 4, 5 } }, items = { { tag = "a" } } })
	return "success"
end
`, func(_ *eventEnv, event bt.EventView) {
		observedEvents = append(observedEvents, event.ToEvent())
		switch event.Name {
		case "nil_val":
			assert.True(t, event.Payload.IsNil())
			assert.Equal(t, bt.EventValueNil, event.Payload.Kind())
			assert.Equal(t, 0, event.Payload.Len())
		case "flag":
			v, ok := event.Payload.AsBool()
			assert.True(t, ok && v)
			_, intOK := event.Payload.AsInt()
			assert.False(t, intOK)
		case "count":
			v, ok := event.Payload.AsInt()
			assert.True(t, ok && v == 7)
			f, fOK := event.Payload.AsFloat()
			assert.True(t, fOK && f == 7.0)
		case "ratio":
			f, ok := event.Payload.AsFloat()
			assert.True(t, ok && f == 1.5)
		case "label":
			s, ok := event.Payload.AsString()
			assert.True(t, ok && s == "wounded")
		case "list":
			assert.Equal(t, bt.EventValueList, event.Payload.Kind())
			assert.Equal(t, 3, event.Payload.Len())
			elem, ok := event.Payload.Index(1)
			assert.True(t, ok)
			iv, _ := elem.AsInt()
			assert.Equal(t, int64(2), iv)
			_, oob := event.Payload.Index(99)
			assert.False(t, oob)
		case "nested":
			assert.Equal(t, bt.EventValueTable, event.Payload.Kind())
			outer, ok := event.Payload.Get("outer")
			require.True(t, ok)
			inner, ok := outer.Get("inner")
			require.True(t, ok)
			assert.Equal(t, 2, inner.Len())
			_, missing := event.Payload.Get("nope")
			assert.False(t, missing)
			checkedAccessors = true
		}
	})
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	assert.True(t, checkedAccessors)
	require.Len(t, observedEvents, 8)
	assert.Nil(t, observedEvents[0].Payload)
	assert.Equal(t, true, observedEvents[1].Payload)
	assert.Equal(t, int64(7), observedEvents[2].Payload)
	assert.InDelta(t, 1.5, observedEvents[3].Payload, 0)
	assert.Equal(t, "wounded", observedEvents[4].Payload)
	assert.Equal(t, map[string]any{}, observedEvents[5].Payload)
	assert.Equal(t, []any{int64(1), int64(2), int64(3)}, observedEvents[6].Payload)
	assert.Equal(t, map[string]any{
		"outer": map[string]any{"inner": []any{int64(4), int64(5)}},
		"items": []any{map[string]any{"tag": "a"}},
	}, observedEvents[7].Payload)
}

func TestEventViewSinkRejectsInvalidPayloadsWithoutCorruptingArena(t *testing.T) {
	t.Parallel()

	status, env, faults := tickEventViewLeaf(t, `
return function(ctx)
	if not ctx.emit("before", { ok = 1 }) then
		return "failure"
	end
	if ctx.emit("", { a = 1 }) then
		return "failure"
	end
	if ctx.emit("nan", 0.0 / 0.0) then
		return "failure"
	end
	if ctx.emit("inf", 1.0 / 0.0) then
		return "failure"
	end
	if ctx.emit("fn", function() return 1 end) then
		return "failure"
	end
	if ctx.emit("bad_utf8", "\xff\xfe") then
		return "failure"
	end
	if ctx.emit("bad_key", { ["\xff\xfe"] = 1 }) then
		return "failure"
	end
	if ctx.emit("mixed_keys", { [1] = "a", b = 2 }) then
		return "failure"
	end
	local deep = { leaf = 1 }
	for _ = 1, 16 do
		deep = { child = deep }
	end
	if ctx.emit("too_deep", deep) then
		return "failure"
	end
	if not ctx.emit("after", { ok = 2 }) then
		return "failure"
	end
	return "success"
end
`, func(env *eventEnv, event bt.EventView) {
		env.events = append(env.events, event.ToEvent())
	})
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	require.Len(t, env.events, 2)
	assert.Equal(t, "before", env.events[0].Name)
	assert.Equal(t, map[string]any{"ok": int64(1)}, env.events[0].Payload)
	assert.Equal(t, "after", env.events[1].Name)
	assert.Equal(t, map[string]any{"ok": int64(2)}, env.events[1].Payload)
}

func TestEventViewSinkMetadataMatchesEventSink(t *testing.T) {
	t.Parallel()

	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(t, err)
	bridge.WithEventViewSink(func(_ *eventEnv, _ bt.EventView) {})
	registry := bt.NewRegistry[bt.Empty, *eventEnv, bt.Empty]()
	registry.SetLuaBridge(bridge)

	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	require.Len(t, spec.Actions, 1)
	assert.Equal(t, "emit", spec.Actions[0].Name)
	assert.Equal(t, bt.LuaEventsChannel, spec.Actions[0].Channel)
	require.Len(t, spec.Channels, 1)
	assert.Equal(t, bt.LuaEventsChannel, spec.Channels[0].Name)
}

func BenchmarkEventSinkTablePayload(b *testing.B) {
	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(b, err)
	var count int64
	bridge.WithEventSink(func(_ *eventEnv, event bt.Event) {
		if m, ok := event.Payload.(map[string]any); ok {
			if v, ok := m["tick"].(int64); ok {
				count += v
			}
		}
	})
	benchmarkEmitLeaf(b, bridge)
	_ = count
}

func BenchmarkEventViewSinkTablePayload(b *testing.B) {
	bridge, err := bt.NewLuaBridge[bt.Empty, *eventEnv]()
	require.NoError(b, err)
	var count int64
	bridge.WithEventViewSink(func(_ *eventEnv, event bt.EventView) {
		if v, ok := event.Payload.Get("tick"); ok {
			if n, ok := v.AsInt(); ok {
				count += n
			}
		}
	})
	benchmarkEmitLeaf(b, bridge)
	_ = count
}

func benchmarkEmitLeaf(b *testing.B, bridge *bt.LuaBridge[bt.Empty, *eventEnv]) {
	b.Helper()
	registry := bt.NewRegistry[bt.Empty, *eventEnv, bt.Empty]().SetLuaBridge(bridge)
	set, err := registry.CompileTreeSet(
		map[string][]byte{"emitter.json": []byte(`{
			"schema_version": 1,
			"name": "emitter",
			"root": { "type": "lua:emitter" }
		}`)},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{{
			Type:       "lua:emitter",
			APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`return function(ctx)
	ctx.emit("retreat", { tick = ctx.tick, sightings = 4 })
	return "success"
end
`),
		}}},
	)
	require.NoError(b, err)

	limits := bt.DefaultLuaLimits()
	limits.TickExecutionUnitBudget = 1 << 62
	limits.TickMemoryByteBudget = 1 << 62
	runtime, err := bt.NewLuaRuntime(limits)
	require.NoError(b, err)

	root := set.MustBuild("emitter", bt.Empty{})
	tick := &bt.Tick[bt.Empty, *eventEnv]{
		Blackboard: &bt.Blackboard[bt.Empty]{},
		Env:        &eventEnv{},
		Lua:        runtime,
	}

	b.ReportAllocs()
	for iteration := 0; b.Loop(); iteration++ {
		tick.Number = int64(iteration + 1)
		runtime.BeginTick(tick.Number)
		if status := root.Tick(tick); status != bt.Success {
			b.Fatalf("unexpected status %s", status)
		}
	}
}
