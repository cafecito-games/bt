// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"context"
	"os"
	"os/exec"
	"runtime/pprof"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

type labelEnv struct{ seen []string }

type labelProbe struct{ Panic bool }

func (node *labelProbe) Tick(tick *bt.Tick[bt.Empty, *labelEnv]) bt.Status {
	if node.Panic {
		panic("probe")
	}
	tick.Env.seen = append(tick.Env.seen, goroutineLabels())
	return bt.Success
}

// goroutineLabels reads this goroutine's labels from its own profile record,
// the only place the runtime exposes them.
func goroutineLabels() string {
	var profile strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&profile, 1)
	for record := range strings.SplitSeq(profile.String(), "\n\n") {
		if !strings.Contains(record, "goroutineLabels") {
			continue
		}
		for line := range strings.SplitSeq(record, "\n") {
			if labels, found := strings.CutPrefix(line, "# labels: "); found {
				return labels
			}
		}
	}
	return ""
}

func labelTreeSet(t testing.TB, panics string) *bt.TreeSet[bt.Empty, *labelEnv, bt.Empty] {
	t.Helper()
	registry := bt.NewRegistry[bt.Empty, *labelEnv, bt.Empty]().MustRegisterNode(&labelProbe{})
	set, err := registry.CompileTreeSet(map[string][]byte{"t.json": []byte(
		`{"schema_version":1,"name":"guard","root":{"type":"Sequence","children":[
			{"type":"labelProbe","params":{"panic":false}},
			{"type":"Not","child":{"type":"labelProbe","params":{"panic":` + panics + `}}}]}}`)}, bt.CompileOptions{})
	require.NoError(t, err)
	return set
}

func TestBuildProfiledLabelsLeaves(t *testing.T) {
	set := labelTreeSet(t, "false")
	ctx := pprof.WithLabels(t.Context(), pprof.Labels("host", "sim"))
	root, err := set.BuildProfiled(ctx, "guard", bt.Empty{})
	require.NoError(t, err)

	defer pprof.SetGoroutineLabels(context.Background())
	env := &labelEnv{}
	assert.Equal(t, bt.Failure, root.Tick(&bt.Tick[bt.Empty, *labelEnv]{Env: env}))
	assert.Equal(t, []string{
		`{"bt_node":"root.children[0]", "bt_tree":"guard", "bt_type":"labelProbe", "host":"sim"}`,
		`{"bt_node":"root.children[1].child", "bt_tree":"guard", "bt_type":"labelProbe", "host":"sim"}`,
	}, env.seen)
	assert.JSONEq(t, `{"host":"sim"}`, goroutineLabels())

	assert.Equal(t, set.RenderTree(set.MustBuild("guard", bt.Empty{})), set.RenderTree(root))
	_, compiled := bt.CompileReactive(root, func(bt.Node[bt.Empty, *labelEnv]) bool { return true })
	assert.False(t, compiled)
	_, err = set.BuildProfiled(ctx, "absent", bt.Empty{})
	require.Error(t, err)
}

func TestBuildProfiledNamesThePanickingLeaf(t *testing.T) {
	const child = "BT_PROFILE_PANIC"
	if os.Getenv(child) != "" {
		root, err := labelTreeSet(t, "true").BuildProfiled(t.Context(), "guard", bt.Empty{})
		require.NoError(t, err)
		done := make(chan struct{})
		// A goroutine of its own keeps the testing package from recovering.
		go func() {
			defer close(done)
			root.Tick(&bt.Tick[bt.Empty, *labelEnv]{Env: &labelEnv{}})
		}()
		<-done
		return
	}
	t.Parallel()
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	command.Env = append(os.Environ(), child+"=1")
	output, err := command.CombinedOutput()
	require.Error(t, err)
	assert.Regexp(t, `goroutine \d+ .*root\.children\[1\]\.child`, string(output))
}

func BenchmarkProfiledTick(b *testing.B) {
	registry := newBenchmarkLabelRegistry()
	set, err := registry.CompileTreeSet(map[string][]byte{"t.json": []byte(
		`{"schema_version":1,"name":"t","root":{"type":"Sequence","children":[
			{"type":"quietLeaf"},{"type":"quietLeaf"},{"type":"quietLeaf"},{"type":"quietLeaf"}]}}`)}, bt.CompileOptions{})
	require.NoError(b, err)
	profiled, err := set.BuildProfiled(b.Context(), "t", bt.Empty{})
	require.NoError(b, err)
	defer pprof.SetGoroutineLabels(context.Background())
	for name, root := range map[string]bt.Node[bt.Empty, bt.Empty]{
		"plain": set.MustBuild("t", bt.Empty{}), "profiled": profiled,
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			tick := &bt.Tick[bt.Empty, bt.Empty]{}
			for b.Loop() {
				root.Tick(tick)
			}
		})
	}
}

type quietLeaf struct{}

func (*quietLeaf) Tick(*bt.Tick[bt.Empty, bt.Empty]) bt.Status { return bt.Success }

func newBenchmarkLabelRegistry() *bt.Registry[bt.Empty, bt.Empty, bt.Empty] {
	return bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().MustRegisterNode(&quietLeaf{})
}
