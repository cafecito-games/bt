// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

type logEnv struct {
	visits, events, intents, draws []int
	rng                            *rand.Rand
}
type oracleNode = bt.Node[int, *logEnv]
type oracleTick = bt.Tick[int, *logEnv]
type oracleLeaf struct{ id, count int }

func (l *oracleLeaf) Tick(t *oracleTick) bt.Status {
	l.count++
	e := t.Env
	x := e.rng.IntN(100)
	e.visits = append(e.visits, l.id)
	e.draws = append(e.draws, x)
	t.Blackboard.Data += l.count + x
	t.Blackboard.SetSharedValue("score", *bt.Int32MemoryValue(int32(t.Blackboard.Data)))
	t.Blackboard.SetNodeStateValue(fmt.Sprint(l.id), "calls", *bt.Int32MemoryValue(int32(l.count)))
	if l.id%2 == 0 {
		e.events = append(e.events, x)
	} else {
		e.intents = append(e.intents, l.id)
	}
	// Special leaves cover panic, interruption and alternating outcomes.
	if l.id == -1 {
		panic("leaf panic")
	}
	if l.id == -2 {
		return bt.Running
	}
	if l.id == -3 {
		return bt.Status(1 + t.Number%2)
	}
	// Include an out-of-range result to exercise each parent’s default case.
	return bt.Status((x + l.count) % 4)
}

func approved(n oracleNode) bool { _, ok := n.(*oracleLeaf); return ok }

func generated(seed uint64) oracleNode {
	r := rand.New(rand.NewPCG(seed, 42))
	var grow func(int) oracleNode
	id := 0
	grow = func(depth int) oracleNode {
		if depth == 0 || r.IntN(5) == 0 {
			id++
			return &oracleLeaf{id: id}
		}
		switch r.IntN(4) {
		case 0:
			return &bt.Not[int, *logEnv]{Child: grow(depth - 1)}
		case 1:
			return &bt.Succeeder[int, *logEnv]{Child: grow(depth - 1)}
		}
		children := make([]oracleNode, r.IntN(5))
		for i := range children {
			children[i] = grow(depth - 1)
		}
		if r.IntN(2) == 0 {
			return &bt.Sequence[int, *logEnv]{Children: children}
		}
		return &bt.Selector[int, *logEnv]{Children: children}
	}
	return &bt.Selector[int, *logEnv]{Children: []oracleNode{grow(7), grow(5), grow(4)}}
}

func oracleInput() *oracleTick {
	return &oracleTick{Blackboard: &bt.Blackboard[int]{}, Env: &logEnv{rng: rand.New(rand.NewPCG(42, 11))}}
}

func compareTicks(t *testing.T, makeTree func() oracleNode) {
	t.Helper()
	a := makeTree()
	b, ok := bt.CompileReactive(makeTree(), approved)
	require.True(t, ok)
	x, y := oracleInput(), oracleInput()
	for i := range 24 {
		x.Number = int64(i)
		y.Number = int64(i)
		require.Equal(t, a.Tick(x), b.Tick(y))
		require.Equal(t, x.Blackboard, y.Blackboard)
		require.Equal(t, x.Env, y.Env)
	}
}

func TestCompileReactiveDifferential(t *testing.T) {
	for seed := range uint64(128) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { t.Parallel(); compareTicks(t, func() oracleNode { return generated(seed) }) })
	}
	for _, shape := range []string{"empty", "wide", "deep", "interrupt"} {
		t.Run(shape, func(t *testing.T) {
			compareTicks(t, func() oracleNode {
				s := &bt.Sequence[int, *logEnv]{}
				switch shape {
				case "deep":
					var n oracleNode = &oracleLeaf{}
					for range 128 {
						n = &bt.Not[int, *logEnv]{Child: n}
					}
					return n
				case "wide":
					for range 256 {
						s.Children = append(s.Children, &bt.Succeeder[int, *logEnv]{Child: &oracleLeaf{id: -3}})
					}
				case "interrupt":
					s.Children = []oracleNode{&oracleLeaf{id: -3}, &oracleLeaf{id: -2}}
					return &bt.Selector[int, *logEnv]{Children: []oracleNode{s, &oracleLeaf{id: 1}}}
				}
				return s
			})
		})
	}
}

type retaining struct{ stored []*oracleTick }

func (r *retaining) Tick(t *oracleTick) bt.Status { r.stored = append(r.stored, t); return bt.Success }

type holder struct {
	retaining
	child oracleNode
}

func (h *holder) UnwrapNode() oracleNode { return h.child }

func TestCompileReactiveRetention(t *testing.T) {
	h := &holder{child: &oracleLeaf{}}
	for _, n := range []oracleNode{h, &h.retaining} {
		s := &bt.Sequence[int, *logEnv]{Children: []oracleNode{n}}
		p, ok := bt.CompileReactive(s, approved)
		require.False(t, ok)
		require.Same(t, s, p)
		x, y := oracleInput(), oracleInput()
		p.Tick(x)
		p.Tick(y)
		require.Same(t, x, h.stored[0])
		require.Same(t, y, h.stored[1])
		h.stored = nil
	}
	for _, n := range []oracleNode{&oracleLeaf{id: -1}, nil} {
		root := &bt.Sequence[int, *logEnv]{Children: []oracleNode{n}}
		candidate, ok := bt.CompileReactive(root, approved)
		if n == nil {
			require.False(t, ok)
		} else {
			require.True(t, ok)
		}
		for _, r := range []oracleNode{root, candidate} {
			require.Panics(t, func() { r.Tick(oracleInput()) })
		}
	}
}

func TestCompileReactiveBindings(t *testing.T) {
	reg := newTestRegistry(t)
	doc := []byte(`{"schema_version":1,"name":"guard","root":{"type":"Sequence","label":"check","children":[{"type":"IsHealthBelow","bind":{"threshold":"fleeThreshold"},"include_when":"fleeEnabled"}]}}`)
	base, err := reg.CompileTreeSet(map[string][]byte{}, bt.CompileOptions{})
	require.NoError(t, err)
	set, err := base.Overlay(map[string][]byte{"guard.json": doc}, bt.CompileOptions{})
	require.NoError(t, err)
	_, err = set.Build("guard", testParams{})
	require.Error(t, err)
	labels, err := set.Labels("guard")
	require.NoError(t, err)
	require.Equal(t, "check", labels[0].Label)
	for _, v := range []int32{5, 30} {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			t.Parallel()
			params := testParams{Threshold: v, FleeEnabled: true}
			approve := func(n bt.Node[testBoard, *testEnv]) bool { _, ok := n.(*isHealthBelowNode); return ok }
			for _, trace := range []bool{false, true} {
				var logs [2][]string
				var results [2]bt.Status
				for i := range 2 {
					n := set.MustBuild("guard", params)
					if trace {
						var buildErr error
						n, buildErr = set.BuildTraced("guard", params, func(path string, status bt.Status, _ *bt.Tick[testBoard, *testEnv]) {
							if path == labels[0].Path {
								path += labels[0].Label
							}
							logs[i] = append(logs[i], path+status.String())
						})
						require.NoError(t, buildErr)
					}
					if i == 1 {
						var ok bool
						n, ok = bt.CompileReactive(n, approve)
						if trace {
							require.False(t, ok)
						} else {
							require.True(t, ok)
						}
					}
					results[i] = n.Tick(&bt.Tick[testBoard, *testEnv]{Blackboard: &bt.Blackboard[testBoard]{Data: testBoard{Health: 10}}})
				}
				require.Equal(t, logs[0], logs[1])
				require.Equal(t, results[0], results[1])
			}
		})
	}
}

type mixedProbe struct{}

func (*mixedProbe) Tick(tick *bt.Tick[ecsBlackboard, *ecsEnv]) bt.Status {
	tick.Env.Emitted = append(tick.Env.Emitted, "before Lua")
	return bt.Success
}

func TestCompileReactiveLua(t *testing.T) {
	for _, suffix := range []string{`return "success"`, `error("boom")`, `while true do end`} {
		desc := bt.LuaLeafDescriptor{Type: "lua:change", APIVersion: bt.LuaLeafAPIVersion, Source: []byte("return function(ctx,args) ctx.blackboard.set(\"waypoint\",55) " + suffix + " end")}
		registry := newECSRegistry(t).MustRegisterNode(&mixedProbe{})
		doc := []byte(`{
 "schema_version":1,"name":"mixed",
 "root":{"type":"Sequence","children":[
 {"type":"mixedProbe"},
 {"type":"Succeeder","child":{"type":"Selector","children":[{"type":"lua:change"}]}}
 ]}}`)
		set, err := registry.CompileTreeSet(map[string][]byte{"mixed.json": doc}, bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{desc}})
		require.NoError(t, err)
		var boards [2]bt.Blackboard[ecsBlackboard]
		var envs [2]ecsEnv
		var faults [2][]bt.LuaFault
		for i := range 2 {
			root := set.MustBuild("mixed", bt.Empty{})
			if i == 1 {
				candidate, ok := bt.CompileReactive(root, func(bt.Node[ecsBlackboard, *ecsEnv]) bool { return true })
				require.False(t, ok)
				require.Same(t, root, candidate)
				root = candidate
			}
			require.True(t, bt.ContainsLuaLeaf(root))
			limits := bt.DefaultLuaLimits()
			limits.MaxExecutionUnitsPerCall = 3000
			vm, err := bt.NewLuaRuntime(limits)
			require.NoError(t, err)
			for tick := range int64(3) {
				require.Equal(t, bt.Success, root.Tick(&bt.Tick[ecsBlackboard, *ecsEnv]{Blackboard: &boards[i], Env: &envs[i], Lua: vm, Number: tick + 1}))
			}
			faults[i] = vm.Faults()
		}
		require.Equal(t, boards[0], boards[1])
		require.Equal(t, envs[0], envs[1])
		require.Len(t, envs[0].Emitted, 3)
		require.Equal(t, faults[0], faults[1])
		if suffix == `return "success"` {
			require.Equal(t, int32(55), boards[0].Data.Waypoint)
		} else {
			require.Len(t, faults[0], 3)
			require.Zero(t, boards[0].Data.Waypoint)
		}
	}
}

func TestCompileReactiveLimits(t *testing.T) {
	leaf := &oracleLeaf{}
	children := make([]oracleNode, 32767)
	for i := range children {
		children[i] = leaf
	}
	root := &bt.Selector[int, *logEnv]{Children: children}
	fallback, ok := bt.CompileReactive(root, approved)
	require.False(t, ok)
	require.Same(t, root, fallback)
	root.Children = children[:32766]
	_, ok = bt.CompileReactive(root, approved)
	require.True(t, ok)
	_, ok = bt.CompileReactive(root, nil)
	require.False(t, ok)
	root.Children = []oracleNode{(*bt.Not[int, *logEnv])(nil)}
	_, ok = bt.CompileReactive(root, approved)
	require.False(t, ok)
	root.Children = []oracleNode{&holder{child: leaf}}
	_, ok = bt.CompileReactive(root, func(oracleNode) bool { return true })
	require.False(t, ok)
}

func TestCompileReactiveTopology(t *testing.T) {
	root := &bt.Sequence[int, *logEnv]{Children: []oracleNode{&oracleLeaf{id: -2}}}
	plan, ok := bt.CompileReactive(root, approved)
	require.True(t, ok)
	root.Children = nil
	require.Equal(t, bt.Success, root.Tick(oracleInput()))
	require.Equal(t, bt.Running, plan.Tick(oracleInput()))
}
