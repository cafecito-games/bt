// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"log"

	"github.com/cafecito-games/luascript/pkg/luascript"

	"github.com/cafecito-games/bt/pkg/bt"
)

type GuardBlackboard struct {
	HomeX    int32  `bt:"home_x,readonly"`
	Waypoint int32  `bt:"waypoint"`
	Alerted  bool   `bt:"alerted"`
	Note     string `bt:"note,maxbytes=32"`
}

type WorldEnv struct {
	SelfHP  int32
	Actions []string
}

type GuardParams struct {
	FleeHP int32
}

type Node = bt.Node[GuardBlackboard, *WorldEnv]
type Tick = bt.Tick[GuardBlackboard, *WorldEnv]

type PatrolNode struct{}

func (*PatrolNode) Tick(tick *Tick) bt.Status {
	tick.Blackboard.Data.Waypoint++
	tick.Env.Actions = append(tick.Env.Actions, fmt.Sprintf("patrol->%d", tick.Blackboard.Data.Waypoint))
	return bt.Running
}

func main() {
	bridge := bt.MustNewLuaBridge[GuardBlackboard, *WorldEnv]()
	bridge.Field(
		"self_hp",
		bt.LuaFieldDoc{Name: "self_hp", Type: "int32", Description: "Current health points."},
		luascript.Int(100),
		func(session *bt.LuaSession[GuardBlackboard, *WorldEnv]) luascript.Value {
			return luascript.Int(int64(session.Env().SelfHP))
		},
	)
	bridge.Action(
		"flee",
		bt.LuaActionDoc{Name: "flee", Returns: "bool", Description: "Emit a flee action toward home."},
		luascript.Bool(false),
		func(session *bt.LuaSession[GuardBlackboard, *WorldEnv], _ *luascript.HostCall) (luascript.Value, error) {
			session.Blackboard().Alerted = true
			session.MarkBlackboardDirty()
			session.StageIntent(func(env *WorldEnv) {
				env.Actions = append(env.Actions, "flee-home")
			})
			return luascript.Bool(true), nil
		},
	)

	registry := bt.NewRegistry[GuardBlackboard, *WorldEnv, GuardParams]().
		MustRegisterNode(&PatrolNode{}).
		SetLuaBridge(bridge)
	if err := registry.RegisterInt32Binding("fleeHP", func(params GuardParams) int32 {
		return params.FleeHP
	}); err != nil {
		log.Fatal(err)
	}

	fleeLeaf := bt.LuaLeafDescriptor{
		Type:       "lua:flee-low-hp",
		APIVersion: bt.LuaLeafAPIVersion,
		Params:     []bt.LuaLeafParamDescriptor{{Name: "threshold", Kind: bt.LuaLeafParamKindInt32}},
		Source: []byte(`
return function(ctx, args)
	if ctx.self_hp >= args.threshold then
		return "failure"
	end
	ctx.blackboard.set("note", "wounded")
	ctx.flee()
	return "running"
end
`),
	}

	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "city-guard",
		"root": {
			"type": "Selector",
			"children": [
				{ "type": "lua:flee-low-hp", "label": "flee", "bind": { "threshold": "fleeHP" } },
				{ "type": "PatrolNode", "label": "patrol" }
			]
		}
	}`)

	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"city-guard.json": treeJSON},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{fleeLeaf}},
	)
	if err != nil {
		log.Fatal(err)
	}

	root := treeSet.MustBuild("city-guard", GuardParams{FleeHP: 30})
	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	if err != nil {
		log.Fatal(err)
	}

	blackboard := &bt.Blackboard[GuardBlackboard]{Data: GuardBlackboard{HomeX: 10}}
	for tickNum, hp := range []int32{100, 20} {
		env := &WorldEnv{SelfHP: hp}
		status := root.Tick(&Tick{
			Number:     int64(tickNum + 1),
			Blackboard: blackboard,
			Env:        env,
			Lua:        runtime,
		})
		fmt.Printf("tick %d (hp=%d): status=%s actions=%v alerted=%t note=%q waypoint=%d\n",
			tickNum+1, hp, status, env.Actions, blackboard.Data.Alerted, blackboard.Data.Note, blackboard.Data.Waypoint)
	}
}
