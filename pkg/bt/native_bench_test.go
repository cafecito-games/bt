// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/cafecito-games/bt/pkg/bt"
)

// Every root has a separate board. The optional scan models a host query
// over an already populated list, excluding discovery and scheduling.
type nativeState struct {
	visits, score uint64
	distances     [8]int
}

type nativeTick = bt.Tick[nativeState, bool]
type nativeNode = bt.Node[nativeState, bool]

// A positive mask fails on a matching bit. Zero succeeds and -1 runs.
type nativeProbe struct{ Mask int32 }

func (p *nativeProbe) Tick(t *nativeTick) bt.Status {
	s := t.HostBlackboard()
	s.visits++
	if t.Env {
		// Find the nearest candidate and make the result observable.
		best := s.distances[0]
		for _, d := range s.distances[1:] {
			best = min(best, d)
		}
		s.score += uint64(best)
	}
	switch p.Mask {
	case -1:
		return bt.Running
	case 0:
		return bt.Success
	}
	if t.Number&int64(p.Mask) != 0 {
		return bt.Failure
	}
	return bt.Success
}

// These are generic approximations of combat, acquisition, leash and idle
// branches. Build them from documents so the heap layout matches normal use.
func nativeDocument(shape string) []byte {
	probe := func(mask int) string { return fmt.Sprintf(`{"type":"Probe","params":{"mask":%d}}`, mask) }
	group := func(kind string) func(...string) string {
		return func(children ...string) string {
			return `{"type":"` + kind + `","children":[` + strings.Join(children, ",") + `]} `
		}
	}
	seq, sel := group("Sequence"), group("Selector")
	ok, run, fail := probe(0), probe(-1), probe(1024)
	attack := seq(probe(8), run)
	combat := sel(probe(63), attack, run)
	prefer := `{"type":"Succeeder","child":` + probe(15) + `}`
	engage := func(action string) string { return seq(probe(1), probe(6), ok, prefer, action) }
	acquire := seq(sel(probe(12), probe(24), probe(48), probe(96)))
	leash := seq(probe(3), ok, ok)
	idle := sel(probe(31), run)
	var root string
	switch shape {
	case "melee":
		root = sel(seq(probe(127), ok, ok, combat), engage(combat), acquire, leash, probe(31), run)
	case "ranged":
		root = sel(engage(sel(probe(63), seq(probe(16), ok, run), attack, run)), acquire, leash, probe(31), run)
	case "guard":
		root = sel(seq(probe(1), probe(2), ok, combat), seq(sel(probe(12), probe(24))), leash, run)
	case "passive":
		root = idle
	case "success":
		root = sel(ok, run)
	case "failure":
		root = seq(fail, run)
	case "running":
		root = seq(ok, run)
	case "wide":
		children := make([]string, 64)
		for i := range children {
			children[i] = ok
		}
		root = seq(children...)
	case "deep":
		root = ok
		for range 24 {
			root = seq(ok, root)
		}
	default:
		panic(shape)
	}
	return []byte(`{"schema_version":1,"name":"` + shape + `","root":` + root + `}`)
}

var nativeShapes = []string{"melee", "ranged", "passive", "guard"}

func nativeRegistry() (*bt.Registry[nativeState, bool, bt.Empty], map[string][]byte) {
	registry := bt.NewRegistry[nativeState, bool, bt.Empty]()
	if err := registry.RegisterNodeNamed("Probe", &nativeProbe{}); err != nil {
		panic(err)
	}
	docs := map[string][]byte{}
	for _, shape := range nativeShapes {
		docs[shape+".json"] = nativeDocument(shape)
	}
	return registry, docs
}

func BenchmarkNativeBuild(b *testing.B) {
	benchmarkNativeBuild(b, false)
}

func BenchmarkReactiveBuild(b *testing.B) {
	benchmarkNativeBuild(b, true)
}

func benchmarkNativeBuild(b *testing.B, plan bool) {
	registry, docs := nativeRegistry()
	b.Run("compile", func(b *testing.B) {
		for b.Loop() {
			if _, err := registry.CompileTreeSet(docs, bt.CompileOptions{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	set, err := registry.CompileTreeSet(docs, bt.CompileOptions{})
	if err != nil {
		b.Fatal(err)
	}
	build := func(i int) nativeNode { return benchmarkRoot(set.MustBuild(nativeShapes[i%4], bt.Empty{}), plan) }
	b.Run("entity", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			build(i)
		}
	})
	// Exclude the handle slice and shared compiled documents from the delta.
	// Time replacements in a full population and sample after a forced GC.
	b.Run("live", func(b *testing.B) {
		const count = 16384
		roots := make([]nativeNode, count)
		var start, end runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&start)
		for i := range roots {
			roots[i] = build(i)
		}
		for i := 0; b.Loop(); i++ {
			roots[i%count] = build(i)
		}
		runtime.GC()
		runtime.ReadMemStats(&end)
		runtime.KeepAlive(roots)
		b.ReportMetric(float64(int64(end.HeapAlloc)-int64(start.HeapAlloc))/count, "live-B/root")
	})
}

func BenchmarkNativeTick(b *testing.B) {
	benchmarkNativeTick(b, false)
}

func BenchmarkReactiveTick(b *testing.B) {
	benchmarkNativeTick(b, true)
}

func benchmarkNativeTick(b *testing.B, plan bool) {
	registry, docs := nativeRegistry()
	for _, shape := range []string{"success", "failure", "running", "deep", "wide"} {
		docs[shape+".json"] = nativeDocument(shape)
	}
	set, err := registry.CompileTreeSet(docs, bt.CompileOptions{})
	if err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"success", "failure", "running", "deep", "wide", "melee", "ranged", "passive", "guard", "traced", "batch", "scan"} {
		b.Run(name, func(b *testing.B) {
			count := 1
			if name == "batch" || name == "scan" {
				count = 8192
			}
			roots := make([]nativeNode, count)
			ticks := make([]nativeTick, count)
			var hooks uint64
			for i := range roots {
				shape := name
				if count > 1 {
					shape = nativeShapes[i%4]
				}
				if name == "traced" {
					roots[i], err = set.BuildTraced("melee", bt.Empty{}, func(string, bt.Status, *nativeTick) { hooks++ })
					if err != nil {
						b.Fatal(err)
					}
					roots[i] = benchmarkRoot(roots[i], plan)
				} else {
					roots[i] = benchmarkRoot(set.MustBuild(shape, bt.Empty{}), plan)
				}
				ticks[i] = nativeTick{Blackboard: &bt.Blackboard[nativeState]{Data: nativeState{distances: [8]int{8, 7, 9, 3, 6, 5, 2, 4}}}, Env: name == "scan"}
			}
			var total uint64
			for i := 0; b.Loop(); i++ {
				j := i & (count - 1)
				// Rotate the decision bits across shapes and successive passes.
				// Bit 10 stays set for the early failure control.
				ticks[j].Number = 1024 | int64((i/4+17*(i%4)+i/count)&255)
				total += uint64(roots[j].Tick(&ticks[j]))
			}
			var visits, score uint64
			for i := range ticks {
				visits += ticks[i].Blackboard.Data.visits
				score += ticks[i].Blackboard.Data.score
			}
			if visits == 0 || name == "scan" && score != 2*visits || name == "traced" && hooks == 0 {
				b.Fatal("invalid workload")
			}
			runtime.KeepAlive(total)
			b.ReportMetric(float64(visits)/float64(b.N), "visits/op")
		})
	}
}

func benchmarkRoot(n nativeNode, plan bool) nativeNode {
	if !plan {
		return n
	}
	root, _ := bt.CompileReactive(n, func(n nativeNode) bool { _, ok := n.(*nativeProbe); return ok })
	return root
}

// BenchmarkMixedTick checks the cost of ticking a graph that falls back
// because one branch contains Lua. Both leaves must run on every tick.
func BenchmarkMixedTick(b *testing.B) {
	registry, _ := nativeRegistry()
	registry.SetLuaBridge(bt.MustNewLuaBridge[nativeState, bool]())
	doc := []byte(`{"schema_version":1,"name":"mixed","root":{"type":"Sequence","children":[
 {"type":"Probe","params":{"mask":0}},{"type":"lua:ok"}]}}`)
	set, err := registry.CompileTreeSet(map[string][]byte{"mixed.json": doc}, bt.CompileOptions{
		LuaLeaves: []bt.LuaLeafDescriptor{{
			Type: "lua:ok", APIVersion: bt.LuaLeafAPIVersion,
			Source: []byte(`return function(ctx,args) return "success" end`),
		}},
	})
	if err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"base", "fallback"} {
		b.Run(name, func(b *testing.B) {
			root := set.MustBuild("mixed", bt.Empty{})
			if name == "fallback" {
				var compiled bool
				root, compiled = bt.CompileReactive(root, func(nativeNode) bool { return true })
				if compiled {
					b.Fatal("compiled a Lua leaf")
				}
			}
			vm, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
			if err != nil {
				b.Fatal(err)
			}
			tick := &nativeTick{Blackboard: &bt.Blackboard[nativeState]{}, Lua: vm}
			for b.Loop() {
				tick.Number++
				if root.Tick(tick) != bt.Success {
					b.Fatal("expected success")
				}
			}
			if tick.HostBlackboard().visits != uint64(b.N) || vm.TickExecutionUnitsUsed() == 0 {
				b.Fatal("missing leaf work")
			}
		})
	}
}
