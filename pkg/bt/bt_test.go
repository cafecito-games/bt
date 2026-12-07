// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

type testBoard struct {
	Health int32
	Hits   int32
}

type testEnv struct {
	Actions []string
}

type testParams struct {
	Threshold   int32
	FleeEnabled bool
}

type isHealthBelowNode struct {
	Threshold int32
}

func (node *isHealthBelowNode) Tick(tick *bt.Tick[testBoard, *testEnv]) bt.Status {
	if tick.Blackboard.Data.Health < node.Threshold {
		return bt.Success
	}
	return bt.Failure
}

type recordActionNode struct {
	Name string
}

func (node *recordActionNode) Tick(tick *bt.Tick[testBoard, *testEnv]) bt.Status {
	tick.Env.Actions = append(tick.Env.Actions, node.Name)
	tick.Blackboard.Data.Hits++
	return bt.Running
}

func newTestRegistry(t *testing.T) *bt.Registry[testBoard, *testEnv, testParams] {
	t.Helper()
	registry := bt.NewRegistry[testBoard, *testEnv, testParams]()
	require.NoError(t, registry.RegisterNodeNamed("IsHealthBelow", &isHealthBelowNode{}))
	require.NoError(t, registry.RegisterNodeNamed("RecordAction", &recordActionNode{}))
	require.NoError(t, registry.RegisterInt32Binding("fleeThreshold", func(params testParams) int32 {
		return params.Threshold
	}))
	require.NoError(t, registry.RegisterIncludePredicate("fleeEnabled", func(params testParams) bool {
		return params.FleeEnabled
	}))
	return registry
}

func TestCompositesAndDecorators(t *testing.T) {
	t.Parallel()

	env := &testEnv{}
	blackboard := &bt.Blackboard[testBoard]{Data: testBoard{Health: 20}}
	tick := &bt.Tick[testBoard, *testEnv]{
		Number:     1,
		Blackboard: blackboard,
		Env:        env,
	}

	root := &bt.Selector[testBoard, *testEnv]{
		Children: []bt.Node[testBoard, *testEnv]{
			&bt.Sequence[testBoard, *testEnv]{
				Children: []bt.Node[testBoard, *testEnv]{
					&bt.Not[testBoard, *testEnv]{Child: &isHealthBelowNode{Threshold: 10}},
					&isHealthBelowNode{Threshold: 30},
					&bt.Succeeder[testBoard, *testEnv]{Child: &isHealthBelowNode{Threshold: 5}},
					&recordActionNode{Name: "flee"},
				},
			},
			&recordActionNode{Name: "fight"},
		},
	}

	assert.Equal(t, bt.Running, root.Tick(tick))
	assert.Equal(t, []string{"flee"}, env.Actions)
	assert.Equal(t, int32(1), blackboard.Data.Hits)

	// Reactive re-evaluation: raise health above threshold and tick again.
	blackboard.Data.Health = 80
	assert.Equal(t, bt.Running, root.Tick(tick))
	assert.Equal(t, []string{"flee", "fight"}, env.Actions)
}

func TestCompileBuildTraceRenderAndOverlay(t *testing.T) {
	t.Parallel()

	registry := newTestRegistry(t)
	treeJSON := []byte(`{
		"schema_version": 1,
		"name": "guard",
		"comment": "Guard behavior tree",
		"root": {
			"type": "Selector",
			"children": [
				{
					"type": "Sequence",
					"label": "flee",
					"include_when": "fleeEnabled",
					"children": [
						{ "type": "IsHealthBelow", "bind": { "threshold": "fleeThreshold" } },
						{ "type": "RecordAction", "params": { "name": "retreat" } }
					]
				},
				{
					"type": "RecordAction",
					"label": "patrol",
					"params": { "name": "patrol" }
				}
			]
		}
	}`)

	set, err := registry.CompileTreeSet(map[string][]byte{"guard.json": treeJSON}, bt.CompileOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"guard"}, set.Names())

	labels, err := set.Labels("guard")
	require.NoError(t, err)
	assert.Equal(t, []bt.LabeledNode{
		{Label: "flee", Path: "root.children[0]", NodeType: "Sequence"},
		{Label: "patrol", Path: "root.children[1]", NodeType: "RecordAction"},
	}, labels)

	// Build with flee enabled and trace execution.
	var tracePaths []string
	var traceStatuses []bt.Status
	traced, err := set.BuildTraced("guard", testParams{Threshold: 30, FleeEnabled: true}, func(path string, status bt.Status, _ *bt.Tick[testBoard, *testEnv]) {
		tracePaths = append(tracePaths, path)
		traceStatuses = append(traceStatuses, status)
	})
	require.NoError(t, err)

	rendered := set.RenderTree(traced)
	assert.Equal(t, "Selector\n  Sequence\n    IsHealthBelow(threshold=30)\n    RecordAction(name=\"retreat\")\n  RecordAction(name=\"patrol\")\n", rendered)

	env := &testEnv{}
	blackboard := &bt.Blackboard[testBoard]{Data: testBoard{Health: 15}}
	status := traced.Tick(&bt.Tick[testBoard, *testEnv]{
		Number:     1,
		Blackboard: blackboard,
		Env:        env,
	})
	assert.Equal(t, bt.Running, status)
	assert.Equal(t, []string{"retreat"}, env.Actions)
	assert.Equal(t, []string{
		"root.children[0].children[0]",
		"root.children[0].children[1]",
		"root.children[0]",
		"root",
	}, tracePaths)
	assert.Equal(t, []bt.Status{bt.Success, bt.Running, bt.Running, bt.Running}, traceStatuses)

	// Build with flee disabled: flee branch is omitted.
	noFlee, err := set.Build("guard", testParams{Threshold: 30, FleeEnabled: false})
	require.NoError(t, err)
	assert.Equal(t, "Selector\n  RecordAction(name=\"patrol\")\n", set.RenderTree(noFlee))

	// StrictAuthored overlay refuses shadowing base tree name and mismatched names.
	_, err = set.Overlay(map[string][]byte{"guard": treeJSON}, bt.CompileOptions{StrictAuthored: true})
	var reservedErr *bt.ReservedTreeNameError
	require.ErrorAs(t, err, &reservedErr)

	_, err = set.Overlay(map[string][]byte{
		"wrong-key": []byte(`{"schema_version":1,"name":"actual-name","root":{"type":"RecordAction","params":{"name":"a"}}}`),
	}, bt.CompileOptions{StrictAuthored: true})
	var mismatchErr *bt.TreeNameMismatchError
	require.ErrorAs(t, err, &mismatchErr)

	// Valid StrictAuthored overlay succeeds and preserves base tree.
	overlaid, err := set.Overlay(map[string][]byte{
		"custom": []byte(`{"schema_version":1,"name":"custom","root":{"type":"RecordAction","params":{"name":""}}}`),
	}, bt.CompileOptions{StrictAuthored: true})
	require.NoError(t, err)
	assert.Equal(t, []string{"custom", "guard"}, overlaid.Names())
}

func TestStrictLoaderValidationErrors(t *testing.T) {
	t.Parallel()

	registry := newTestRegistry(t)

	cases := []struct {
		name      string
		document  string
		limits    bt.TreeCompileLimits
		wantError func(t *testing.T, err error)
	}{
		{
			name:     "explicit null rejected",
			document: `{"schema_version":1,"name":"t","root":{"type":"RecordAction","include_when":null,"params":{"name":"x"}}}`,
			wantError: func(t *testing.T, err error) {
				var target *bt.NullValueError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:     "duplicate object key rejected",
			document: `{"schema_version":1,"name":"t","name":"t2","root":{"type":"RecordAction","params":{"name":"x"}}}`,
			wantError: func(t *testing.T, err error) {
				var target *bt.DuplicateKeyError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:     "non-canonical struct key casing rejected",
			document: `{"schema_version":1,"Name":"t","root":{"type":"RecordAction","params":{"name":"x"}}}`,
			wantError: func(t *testing.T, err error) {
				var target *bt.DocumentDecodeError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:     "unpaired utf16 surrogate rejected",
			document: "{\"schema_version\":1,\"name\":\"t\",\"root\":{\"type\":\"RecordAction\",\"params\":{\"name\":\"\\uD800\"}}}",
			wantError: func(t *testing.T, err error) {
				var target *bt.DocumentDecodeError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:     "missing required parameter rejected",
			document: `{"schema_version":1,"name":"t","root":{"type":"RecordAction"}}`,
			wantError: func(t *testing.T, err error) {
				var target *bt.MissingParamError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:     "duplicate label rejected",
			document: `{"schema_version":1,"name":"t","root":{"type":"Selector","children":[{"type":"RecordAction","label":"dup","params":{"name":"a"}},{"type":"RecordAction","label":"dup","params":{"name":"b"}}]}}`,
			wantError: func(t *testing.T, err error) {
				var target *bt.DuplicateLabelError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:     "max nodes limit enforced",
			document: `{"schema_version":1,"name":"t","root":{"type":"Selector","children":[{"type":"RecordAction","params":{"name":"a"}},{"type":"RecordAction","params":{"name":"b"}}]}}`,
			limits:   bt.TreeCompileLimits{MaxNodes: 2},
			wantError: func(t *testing.T, err error) {
				var target *bt.TreeNodeCountLimitError
				require.ErrorAs(t, err, &target)
			},
		},
		{
			name:     "max depth limit enforced",
			document: `{"schema_version":1,"name":"t","root":{"type":"Selector","children":[{"type":"Succeeder","child":{"type":"RecordAction","params":{"name":"a"}}}]}}`,
			limits:   bt.TreeCompileLimits{MaxDepth: 2},
			wantError: func(t *testing.T, err error) {
				var target *bt.TreeDepthLimitError
				require.ErrorAs(t, err, &target)
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := registry.CompileTreeSet(
				map[string][]byte{"doc.json": []byte(testCase.document)},
				bt.CompileOptions{Limits: testCase.limits},
			)
			require.Error(t, err)
			testCase.wantError(t, err)
		})
	}
}

func TestLoadTreeSetFromFS(t *testing.T) {
	t.Parallel()

	registry := newTestRegistry(t)
	fsys := fstest.MapFS{
		"trees/alpha.json": {Data: []byte(`{"schema_version":1,"name":"alpha","root":{"type":"RecordAction","params":{"name":"go"}}}`)},
		"trees/notes.txt":  {Data: []byte("ignored")},
	}
	set, err := registry.LoadTreeSet(fsys, "trees", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha"}, set.Names())
}

func TestTypedBlackboardKeys(t *testing.T) {
	t.Parallel()

	phaseKey := bt.NewKeyWithDefault[int32]("phase", 1)
	noteKey := bt.NewKey[string]("note")

	blackboard := bt.NewSimpleBlackboard()
	phase, ok := bt.Get(blackboard, phaseKey)
	assert.True(t, ok)
	assert.Equal(t, int32(1), phase)

	_, ok = bt.Get(blackboard, noteKey)
	assert.False(t, ok)

	bt.Set(blackboard, phaseKey, 4)
	bt.Set(blackboard, noteKey, "alerted")

	phase, ok = bt.Get(blackboard, phaseKey)
	assert.True(t, ok)
	assert.Equal(t, int32(4), phase)

	note, ok := bt.Get(blackboard, noteKey)
	assert.True(t, ok)
	assert.Equal(t, "alerted", note)

	bt.Clear(blackboard, noteKey)
	_, ok = bt.Get(blackboard, noteKey)
	assert.False(t, ok)

	declaration := phaseKey.Declaration()
	assert.Equal(t, "phase", declaration.Name)
	assert.Equal(t, bt.MemoryValueTypeInt32, declaration.Type)
	require.NotNil(t, declaration.Default)
	assert.Equal(t, int64(1), declaration.Default.Int64Value)
}

// TestHostBlackboardIsLiveState pins why native nodes should reach the host
// blackboard through Tick.HostBlackboard: Blackboard.Data is held by value, so
// a local taken from it is a copy that silently discards writes.
func TestHostBlackboardIsLiveState(t *testing.T) {
	t.Parallel()

	type squad struct{ Alerts int32 }
	blackboard := &bt.Blackboard[squad]{}
	tick := &bt.Tick[squad, bt.Empty]{Blackboard: blackboard}

	// Field access through the blackboard pointer lands.
	tick.Blackboard.Data.Alerts = 7
	require.Equal(t, int32(7), blackboard.Data.Alerts)

	// A local taken by value compiles and loses the write.
	copied := tick.Blackboard.Data
	copied.Alerts = 99
	assert.Equal(t, int32(7), blackboard.Data.Alerts, "the write went to a copy")

	// HostBlackboard hands back live state, so the same line is correct.
	host := tick.HostBlackboard()
	host.Alerts = 42
	assert.Equal(t, int32(42), blackboard.Data.Alerts)
	assert.Same(t, &blackboard.Data, tick.HostBlackboard())
}

// TestIntentsReadSeesLiveEnvironment pins the asymmetry an action group depends
// on: a read happens now, so a method can decide whether to stage anything,
// while the staged mutation still waits for the leaf to return cleanly.
func TestIntentsReadSeesLiveEnvironment(t *testing.T) {
	t.Parallel()

	type world struct{ moves []string }

	t.Run("zero value reads nothing", func(t *testing.T) {
		t.Parallel()
		called := false
		bt.Intents[*world]{}.Read(func(*world) { called = true })
		assert.False(t, called, "an unbound handle keeps a group usable in a unit test")
	})

	t.Run("a bound handle reads the environment the session holds", func(t *testing.T) {
		t.Parallel()
		runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, err)

		registry := bt.NewRegistry[bt.Empty, *world, bt.Empty]()
		bridge, err := bt.NewLuaBridge[bt.Empty, *world]()
		require.NoError(t, err)

		var seen []string
		var staged []string
		bridge.Action("probe",
			bt.LuaActionDoc{Name: "probe", Description: "Reads then stages.", Returns: "bool"},
			luascript.Bool(false),
			func(session *bt.LuaSession[bt.Empty, *world], _ *bt.HostCall) (luascript.Value, error) {
				intents := bt.SessionIntents(session)
				intents.Read(func(live *world) { seen = append(seen, live.moves...) })
				intents.Do(func(live *world) { staged = append(staged, live.moves...) })
				return luascript.Bool(true), nil
			})
		registry.SetLuaBridge(bridge)

		treeSet, err := registry.CompileTreeSet(
			map[string][]byte{"t.json": []byte(`{"schema_version":1,"name":"t","root":{"type":"lua:p"}}`)},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{{
				Type: "lua:p", APIVersion: bt.LuaLeafAPIVersion,
				Source: []byte("return function(ctx)\n\tctx.probe()\n\treturn \"success\"\nend"),
			}}})
		require.NoError(t, err)

		live := &world{moves: []string{"already here"}}
		status := treeSet.MustBuild("t", bt.Empty{}).Tick(&bt.Tick[bt.Empty, *world]{
			Number: 1, Blackboard: &bt.Blackboard[bt.Empty]{}, Env: live, Lua: runtime,
		})
		assert.Equal(t, bt.Success, status)
		assert.Equal(t, []string{"already here"}, seen, "the read happened during the call")
		assert.Equal(t, []string{"already here"}, staged, "and the staged change ran after it")
	})
}

// TestDocumentFieldsCarryDescriptions keeps the tree-document types usable as
// the source of a generated editor schema: a host that publishes one reads the
// doc tag, so a field without one silently ships an undocumented schema entry.
func TestDocumentFieldsCarryDescriptions(t *testing.T) {
	t.Parallel()

	for _, documented := range []any{
		bt.TreeDocument{},
		bt.NodeSpec{},
		bt.MemoryKeyDeclaration{},
		bt.EnumSpec{},
		bt.EnumValue{},
	} {
		structType := reflect.TypeOf(documented)
		t.Run(structType.Name(), func(t *testing.T) {
			t.Parallel()
			for field := range structType.Fields() {
				assert.NotEmpty(t, field.Tag.Get("doc"),
					"%s.%s has no doc tag, so a generated schema would not describe it",
					structType.Name(), field.Name)
			}
		})
	}
}

// TestOverlayBaseReplacement covers overlaying a document onto a base tree of
// the same name.
//
// A host whose committed set is a default its own content is meant to override
// needs the replacement StrictAuthored forbids, without giving up the rule that
// a document's name match the key it was supplied under. The resulting set must
// serve the replacement and report what it took over, so an override is
// recorded rather than discovered from behavior.
func TestOverlayBaseReplacement(t *testing.T) {
	t.Parallel()

	registry := newTestRegistry(t)
	base, err := registry.CompileTreeSet(map[string][]byte{
		"guard": []byte(`{"schema_version":1,"name":"guard","root":{"type":"RecordAction","params":{"name":"committed"}}}`),
	}, bt.CompileOptions{})
	require.NoError(t, err)

	replacement := map[string][]byte{
		"guard": []byte(`{"schema_version":1,"name":"guard","root":{"type":"RecordAction","params":{"name":"authored"}}}`),
	}

	t.Run("refused without the option", func(t *testing.T) {
		t.Parallel()

		_, overlayErr := base.Overlay(replacement, bt.CompileOptions{StrictAuthored: true})
		var reservedErr *bt.ReservedTreeNameError
		require.ErrorAs(t, overlayErr, &reservedErr)
	})

	t.Run("the name rule still applies", func(t *testing.T) {
		t.Parallel()

		_, overlayErr := base.Overlay(map[string][]byte{
			"guard": []byte(`{"schema_version":1,"name":"other","root":{"type":"RecordAction","params":{"name":"authored"}}}`),
		}, bt.CompileOptions{StrictAuthored: true, AllowBaseReplacement: true})
		var mismatchErr *bt.TreeNameMismatchError
		require.ErrorAs(t, overlayErr, &mismatchErr)
	})

	t.Run("the replacement is served and reported", func(t *testing.T) {
		t.Parallel()

		overlaid, overlayErr := base.Overlay(replacement,
			bt.CompileOptions{StrictAuthored: true, AllowBaseReplacement: true})
		require.NoError(t, overlayErr)
		assert.Equal(t, []string{"guard"}, overlaid.Names())
		assert.Equal(t, []string{"guard"}, overlaid.ReplacedNames())

		// The tree that runs is the authored one, not the committed one it
		// stands in for.
		environment := &testEnv{}
		root, buildErr := overlaid.Build("guard", testParams{})
		require.NoError(t, buildErr)
		root.Tick(&bt.Tick[testBoard, *testEnv]{
			Number:     1,
			Blackboard: &bt.Blackboard[testBoard]{},
			Env:        environment,
		})
		assert.Equal(t, []string{"authored"}, environment.Actions)

		// The base set is untouched: a TreeSet is immutable, so a host that
		// keeps both can still build the default it replaced.
		baseEnvironment := &testEnv{}
		baseRoot, baseBuildErr := base.Build("guard", testParams{})
		require.NoError(t, baseBuildErr)
		baseRoot.Tick(&bt.Tick[testBoard, *testEnv]{
			Number:     1,
			Blackboard: &bt.Blackboard[testBoard]{},
			Env:        baseEnvironment,
		})
		assert.Equal(t, []string{"committed"}, baseEnvironment.Actions)
		assert.Empty(t, base.ReplacedNames())
	})

	t.Run("an added name is not a replacement", func(t *testing.T) {
		t.Parallel()

		overlaid, overlayErr := base.Overlay(map[string][]byte{
			"extra": []byte(`{"schema_version":1,"name":"extra","root":{"type":"RecordAction","params":{"name":"extra"}}}`),
		}, bt.CompileOptions{StrictAuthored: true, AllowBaseReplacement: true})
		require.NoError(t, overlayErr)
		assert.Equal(t, []string{"extra", "guard"}, overlaid.Names())
		assert.Empty(t, overlaid.ReplacedNames())
	})
}
