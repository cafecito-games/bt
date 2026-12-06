// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen_test

import (
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/examples/codegen"
	"github.com/cafecito-games/bt/pkg/bt"
)

// visibleCount is a realistic crowd for one entity's perception query.
const visibleCount = 32

// A leaf that reads two fields of one element, which is the access pattern
// eager projection is worst at: 31 of 32 records are built and never touched.
const peekSource = `return function(ctx)
	local visible = ctx.visible()
	if #visible == 0 then
		return "failure"
	end
	local nearest = visible[1]
	if nearest.distance + nearest.hp > 0 then
		return "success"
	end
	return "running"
end
`

// registerEagerVisible is the projection `bt codegen` emitted before it moved
// to handles: every record becomes a frozen table before Lua sees the list,
// whether the leaf reads it or not. Kept as the baseline these benchmarks
// measure against, so a regression back to it would show up here.
func registerEagerVisible(bridge *bt.LuaBridge[codegen.Squad, *codegen.World]) {
	project := func(records []codegen.Observed) luascript.Value {
		values := make([]luascript.Value, 0, len(records))
		for index := range records {
			values = append(values, luascript.FrozenTable(map[string]luascript.Value{
				"ref":               luascript.String(records[index].Ref),
				"hp":                luascript.Int(int64(records[index].HP)),
				"distance":          luascript.Int(int64(records[index].Distance)),
				"has_line_of_sight": luascript.Bool(records[index].HasLineOfSight),
			}))
		}
		return luascript.FrozenList(values)
	}
	bridge.Query("visible", bt.LuaFunctionDoc{Name: "visible", Returns: "list<table>"},
		luascript.FrozenList(nil),
		func(session *bt.LuaSession[codegen.Squad, *codegen.World], _ *bt.HostCall) (luascript.Value, error) {
			return project(session.Env().Visible), nil
		})
}

// benchmarkProjection ticks peekSource against a bridge whose visible query
// uses the given projection.
func benchmarkProjection(b *testing.B, register func(*bt.LuaBridge[codegen.Squad, *codegen.World])) {
	benchmarkLeaf(b, peekSource, register)
}

// benchmarkSweep ticks sweepSource against the given projection.
func benchmarkSweep(b *testing.B, register func(*bt.LuaBridge[codegen.Squad, *codegen.World])) {
	benchmarkLeaf(b, sweepSource, register)
}

func benchmarkLeaf(
	b *testing.B,
	source string,
	register func(*bt.LuaBridge[codegen.Squad, *codegen.World]),
) {
	bridge := bt.MustNewLuaBridge[codegen.Squad, *codegen.World]()
	register(bridge)

	registry := bt.NewRegistry[codegen.Squad, *codegen.World, bt.Empty]().SetLuaBridge(bridge)
	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"peek.json": []byte(`{"schema_version":1,"name":"peek","root":{"type":"lua:peek"}}`)},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{{
			Type:       "lua:peek",
			APIVersion: bt.LuaLeafAPIVersion,
			Source:     []byte(source),
		}}},
	)
	require.NoError(b, err)

	root := treeSet.MustBuild("peek", bt.Empty{})
	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(b, err)

	world := &codegen.World{Visible: make([]codegen.Observed, visibleCount)}
	for index := range world.Visible {
		world.Visible[index] = codegen.Observed{Ref: "e", HP: 10, Distance: int32(index + 1)}
	}
	blackboard := &bt.Blackboard[codegen.Squad]{}
	tick := &bt.Tick[codegen.Squad, *codegen.World]{Blackboard: blackboard, Env: world, Lua: runtime}

	b.ReportAllocs()
	b.ResetTimer()
	for iteration := 0; b.Loop(); iteration++ {
		tick.Number = int64(iteration + 1)
		if status := root.Tick(tick); status != bt.Success {
			b.Fatalf("unexpected status %s", status)
		}
	}
}

// BenchmarkEagerRecordListProjection measures the eager baseline.
func BenchmarkEagerRecordListProjection(b *testing.B) {
	benchmarkProjection(b, registerEagerVisible)
}

// BenchmarkGeneratedRecordListProjection measures what `bt codegen` emits:
// the list and each record stay Go values, projected field by field on access.
func BenchmarkGeneratedRecordListProjection(b *testing.B) {
	benchmarkProjection(b, func(bridge *bt.LuaBridge[codegen.Squad, *codegen.World]) {
		codegen.RegisterQueries(bridge, codegen.NewQueries)
	})
}

// A leaf that reads one field of every element, which is the access pattern
// lazy projection is worst at: each read crosses back into Go.
const sweepSource = `return function(ctx)
	local visible = ctx.visible()
	local total = 0
	for index = 1, #visible do
		total = total + visible[index].distance
	end
	if total > 0 then
		return "success"
	end
	return "failure"
end
`

// BenchmarkEagerRecordListSweep reads every record once from a built table.
func BenchmarkEagerRecordListSweep(b *testing.B) {
	benchmarkSweep(b, registerEagerVisible)
}

// BenchmarkGeneratedRecordListSweep reads every record once through the
// generated handles, which is the access pattern they are worst at.
func BenchmarkGeneratedRecordListSweep(b *testing.B) {
	benchmarkSweep(b, func(bridge *bt.LuaBridge[codegen.Squad, *codegen.World]) {
		codegen.RegisterQueries(bridge, codegen.NewQueries)
	})
}
