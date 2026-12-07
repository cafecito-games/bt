// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"fmt"
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func TestStageValueOrderingAndRollback(t *testing.T) {
	t.Parallel()

	type movePayload struct {
		target string
		steps  int32
	}
	type world struct {
		events []string
	}

	t.Run("zero value stages nothing", func(t *testing.T) {
		t.Parallel()
		called := false
		bt.StageValue(bt.Intents[*world]{}, int32(1), func(*world, int32) { called = true })
		assert.False(t, called)
	})

	newHarness := func(t *testing.T, luaSource string) (bt.Node[bt.Empty, *world], *bt.LuaRuntime) {
		t.Helper()
		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)

		registry := bt.NewRegistry[bt.Empty, *world, bt.Empty]()
		bridge, err := bt.NewLuaBridge[bt.Empty, *world]()
		require.NoError(t, err)

		bridge.Action("do_action",
			bt.LuaActionDoc{
				Name:        "do_action",
				Description: "Stages a closure intent.",
				Parameters:  []bt.LuaFunctionParamDoc{{Name: "label", Type: "string"}},
				Returns:     "bool",
			},
			luascript.Bool(false),
			func(session *bt.LuaSession[bt.Empty, *world], call *bt.HostCall) (luascript.Value, error) {
				label, argErr := call.ArgString(0)
				if argErr != nil {
					return luascript.Nil(), argErr
				}
				bt.SessionIntents(session).Do(func(live *world) {
					live.events = append(live.events, "do:"+label)
				})
				return luascript.Bool(true), nil
			})

		bridge.Action("stage_int",
			bt.LuaActionDoc{
				Name:        "stage_int",
				Description: "Stages an int32 value intent.",
				Parameters:  []bt.LuaFunctionParamDoc{{Name: "n", Type: "int32"}},
				Returns:     "bool",
			},
			luascript.Bool(false),
			func(session *bt.LuaSession[bt.Empty, *world], call *bt.HostCall) (luascript.Value, error) {
				n, argErr := call.ArgInt(0)
				if argErr != nil {
					return luascript.Nil(), argErr
				}
				bt.StageValue(bt.SessionIntents(session), int32(n), func(live *world, value int32) {
					live.events = append(live.events, fmt.Sprintf("int:%d", value))
				})
				return luascript.Bool(true), nil
			})

		bridge.Action("stage_move",
			bt.LuaActionDoc{
				Name:        "stage_move",
				Description: "Stages a struct value intent.",
				Parameters: []bt.LuaFunctionParamDoc{
					{Name: "target", Type: "string"},
					{Name: "steps", Type: "int32"},
				},
				Returns: "bool",
			},
			luascript.Bool(false),
			func(session *bt.LuaSession[bt.Empty, *world], call *bt.HostCall) (luascript.Value, error) {
				target, argErr := call.ArgString(0)
				if argErr != nil {
					return luascript.Nil(), argErr
				}
				steps, argErr := call.ArgInt(1)
				if argErr != nil {
					return luascript.Nil(), argErr
				}
				bt.StageValue(bt.SessionIntents(session), movePayload{target: target, steps: int32(steps)}, func(live *world, move movePayload) {
					live.events = append(live.events, fmt.Sprintf("move:%s:%d", move.target, move.steps))
				})
				return luascript.Bool(true), nil
			})

		registry.SetLuaBridge(bridge)

		treeSet, err := registry.CompileTreeSet(
			map[string][]byte{"t.json": []byte(`{"schema_version":1,"name":"t","root":{"type":"lua:act"}}`)},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{{
				Type:       "lua:act",
				APIVersion: bt.LuaLeafAPIVersion,
				Source:     []byte(luaSource),
			}}},
		)
		require.NoError(t, err)
		return treeSet.MustBuild("t", bt.Empty{}), runtime
	}

	t.Run("commits mixed Do and StageValue in exact FIFO order on success and running", func(t *testing.T) {
		t.Parallel()
		for _, want := range []struct {
			luaReturn string
			status    bt.Status
		}{
			{luaReturn: "success", status: bt.Success},
			{luaReturn: "running", status: bt.Running},
		} {
			node, runtime := newHarness(t, fmt.Sprintf(`return function(ctx)
				ctx.do_action("first")
				ctx.stage_int(10)
				ctx.stage_move("north", 2)
				ctx.do_action("middle")
				ctx.stage_int(20)
				ctx.stage_move("south", 4)
				return %q
			end`, want.luaReturn))

			live := &world{}
			bb := &bt.Blackboard[bt.Empty]{}
			for tickNumber := int64(1); tickNumber <= 3; tickNumber++ {
				live.events = live.events[:0]
				status := node.Tick(&bt.Tick[bt.Empty, *world]{
					Number: tickNumber, Blackboard: bb, Env: live, Lua: runtime,
				})
				assert.Equal(t, want.status, status)
				assert.Equal(t, []string{
					"do:first",
					"int:10",
					"move:north:2",
					"do:middle",
					"int:20",
					"move:south:4",
				}, live.events)
			}
		}
	})

	t.Run("discards both Do and StageValue on failure", func(t *testing.T) {
		t.Parallel()
		node, runtime := newHarness(t, `return function(ctx)
			ctx.do_action("nope")
			ctx.stage_int(1)
			ctx.stage_move("west", 3)
			return "failure"
		end`)

		live := &world{}
		status := node.Tick(&bt.Tick[bt.Empty, *world]{
			Number: 1, Blackboard: &bt.Blackboard[bt.Empty]{}, Env: live, Lua: runtime,
		})
		assert.Equal(t, bt.Failure, status)
		assert.Empty(t, live.events)
	})

	t.Run("rolls back on Lua fault without leaking into subsequent clean tick", func(t *testing.T) {
		t.Parallel()
		node, runtime := newHarness(t, `return function(ctx)
			ctx.do_action("t" .. tostring(ctx.tick))
			ctx.stage_int(ctx.tick)
			ctx.stage_move("east", ctx.tick)
			if ctx.tick == 1 then
				error("boom")
			end
			return "success"
		end`)

		live := &world{}
		bb := &bt.Blackboard[bt.Empty]{}

		// Tick 1 faults after staging both closure and value intents.
		status := node.Tick(&bt.Tick[bt.Empty, *world]{
			Number: 1, Blackboard: bb, Env: live, Lua: runtime,
		})
		assert.Equal(t, bt.Failure, status)
		assert.Empty(t, live.events, "faulted tick must roll back all staged intents")
		assert.Equal(t, uint64(1), runtime.Metrics().FaultCalls)

		// Tick 2 succeeds and must see only tick 2's intents.
		status = node.Tick(&bt.Tick[bt.Empty, *world]{
			Number: 2, Blackboard: bb, Env: live, Lua: runtime,
		})
		assert.Equal(t, bt.Success, status)
		assert.Equal(t, []string{"do:t2", "int:2", "move:east:2"}, live.events)
	})
}
