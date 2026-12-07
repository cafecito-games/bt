// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

// These benchmarks exist to answer one question the archetype benchmarks cannot:
// what does crossing into a Lua leaf cost, separately from what the leaf does?
//
// They tick the same trivial leaf against progressively larger host surfaces,
// and the same trivial native leaf for comparison, so the per-invocation floor
// is visible on its own.

// trivialLeafSource satisfies the leaf contract and touches nothing: no field,
// no query, no memory, no intent. Whatever it costs is the floor.
const trivialLeafSource = `return function(ctx)
	return "success"
end
`

// nopNode is the native equivalent: it returns success and touches nothing.
type nopNode struct{}

// Tick succeeds without reading or writing anything.
func (*nopNode) Tick(*Tick) bt.Status { return bt.Success }

// unboundedTickBudget lifts the per-tick aggregate ceilings out of the way, so
// these numbers measure invocation cost rather than budget exhaustion.
func unboundedTickBudget() bt.LuaLimits {
	limits := bt.DefaultLuaLimits()
	limits.TickExecutionUnitBudget = 1 << 62
	limits.TickMemoryByteBudget = 1 << 62
	return limits
}

// benchmarkDocument ticks one compiled document, asserting it neither fails nor
// faults so a benchmark can never quietly measure the error path.
func benchmarkDocument(
	b *testing.B,
	bridge *bt.LuaBridge[Town, *World],
	document string,
	leaves []bt.LuaLeafDescriptor,
) {
	registry := bt.NewRegistry[Town, *World, EntityParams]().SetLuaBridge(bridge)
	require.NoError(b, registry.RegisterNodeNamed("Nop", &nopNode{}))

	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{"bench.json": []byte(document)},
		bt.CompileOptions{LuaLeaves: leaves},
	)
	require.NoError(b, err)

	root := treeSet.MustBuild("bench", EntityParams{})
	luaRuntime, err := bt.NewLuaRuntime(unboundedTickBudget())
	require.NoError(b, err)
	tick := &Tick{Blackboard: &bt.Blackboard[Town]{}, Env: newWorld(0), Lua: luaRuntime}

	b.ReportAllocs()
	for iteration := 0; b.Loop(); iteration++ {
		tick.Number = int64(iteration + 1)
		luaRuntime.BeginTick(tick.Number)
		if status := root.Tick(tick); status != bt.Success {
			b.Fatalf("unexpected status %s", status)
		}
	}
	if faults := luaRuntime.Metrics().FaultCalls; faults != 0 {
		b.Fatalf("benchmarked the fault path: %d fault call(s)", faults)
	}
}

// trivialLeaves declares count copies of the trivial leaf, since a document may
// not name the same leaf type twice at different positions.
func trivialLeaves(count int) ([]bt.LuaLeafDescriptor, string) {
	leaves := make([]bt.LuaLeafDescriptor, 0, count)
	types := make([]string, 0, count)
	for index := range count {
		leafType := "lua:trivial-" + string(rune('a'+index))
		leaves = append(leaves, bt.LuaLeafDescriptor{
			Type:       leafType,
			APIVersion: bt.LuaLeafAPIVersion,
			Source:     []byte(trivialLeafSource),
		})
		types = append(types, `{"type":"`+leafType+`"}`)
	}
	return leaves, `{"schema_version":1,"name":"bench","root":{"type":"Sequence","children":[` +
		strings.Join(types, ",") + `]}}`
}

// nativeLeaves builds a Sequence of count native no-op leaves.
func nativeLeaves(count int) string {
	types := make([]string, 0, count)
	for range count {
		types = append(types, `{"type":"Nop"}`)
	}
	return `{"schema_version":1,"name":"bench","root":{"type":"Sequence","children":[` +
		strings.Join(types, ",") + `]}}`
}

// BenchmarkOneNativeLeaf is the native floor: what one node tick costs when the
// node does nothing.
func BenchmarkOneNativeLeaf(b *testing.B) {
	benchmarkDocument(b, bt.MustNewLuaBridge[Town, *World](), nativeLeaves(1), nil)
}

// BenchmarkSixteenNativeLeaves divides out the composite's own cost, giving a
// marginal per-native-node figure.
func BenchmarkSixteenNativeLeaves(b *testing.B) {
	benchmarkDocument(b, bt.MustNewLuaBridge[Town, *World](), nativeLeaves(16), nil)
}

// BenchmarkOneLuaLeafBareBridge is the Lua floor: the trivial leaf against a
// bridge with nothing registered on it. Nothing here is attributable to a host
// surface, so whatever it costs is the price of entering the sandbox.
func BenchmarkOneLuaLeafBareBridge(b *testing.B) {
	leaves, document := trivialLeaves(1)
	benchmarkDocument(b, bt.MustNewLuaBridge[Town, *World](), document, leaves)
}

// BenchmarkOneLuaLeafFieldsOnly registers the context fields and reads none of
// them, which is what makes lazy field projection measurable: a registered
// field a leaf never touches should cost nothing.
func BenchmarkOneLuaLeafFieldsOnly(b *testing.B) {
	bridge := bt.MustNewLuaBridge[Town, *World]()
	RegisterFields(bridge, NewFields)
	leaves, document := trivialLeaves(1)
	benchmarkDocument(b, bridge, document, leaves)
}

// BenchmarkOneLuaLeafFullSurface registers the whole swarm surface and still
// reads none of it, so the difference from the bare bridge is what a large
// surface costs per invocation before a leaf uses any of it.
func BenchmarkOneLuaLeafFullSurface(b *testing.B) {
	bridge, err := NewBridge()
	require.NoError(b, err)
	leaves, document := trivialLeaves(1)
	benchmarkDocument(b, bridge, document, leaves)
}

// BenchmarkFourLuaLeavesFullSurface ticks four trivial leaves in one tick. If
// the cost were per-tick setup it would amortize here; if it is per-invocation
// it scales linearly.
func BenchmarkFourLuaLeavesFullSurface(b *testing.B) {
	bridge, err := NewBridge()
	require.NoError(b, err)
	leaves, document := trivialLeaves(4)
	benchmarkDocument(b, bridge, document, leaves)
}
