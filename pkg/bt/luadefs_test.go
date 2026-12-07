// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata golden files")

// luaDefinitionsFixture exercises every rendering rule: scalar mapping, union
// deduplication, list<T>, nested records, list<table>, dotted method nesting,
// a method shadowing a same-named field, optional and nullable parameters, a
// table parameter with a declared shape, structured return fields, a record
// shared by several paths under one declared Class, and multi-line
// descriptions.
func luaDefinitionsFixture() bt.LuaLeafAPISpec {
	return bt.LuaLeafAPISpec{
		APIVersion: 1,
		ParameterEnums: []bt.EnumSpec{{
			Name:   "buff_modifier_stat",
			Values: []bt.EnumValue{{Value: "attack"}, {Value: "speed"}},
		}},
		ContextFields: []bt.LuaFieldDoc{
			{Name: "tick", Type: "int64", Readonly: true, Description: "Current authoritative simulation tick."},
			{Name: "distance", Type: "int32|nil", Nullable: true, Description: "Manhattan distance to the target."},
			{Name: "eligible_slots", Type: "list<int32>", Description: "Viable slot indices."},
			{
				Name: "self",
				Type: "table",
				Description: `Frozen snapshot of
				             the acting entity.`,
				Fields: []bt.LuaFieldDoc{
					{Name: "hp", Type: "int32", Description: "Current health points."},
					{Name: "ratio", Type: "float32", Description: "Health ratio."},
					{Name: "tally", Type: "int32|int64", Description: "Collapses onto one Lua type."},
				},
			},
			{
				Name:        "candidates",
				Type:        "list<table>",
				Class:       "Candidate",
				Description: "Visible candidates in deterministic order.",
				Fields:      candidateFieldDocs(),
			},
			{
				Name:        "nearest",
				Type:        "table",
				Class:       "Candidate",
				Nullable:    true,
				Description: "The closest visible candidate, or nil when none is visible.",
				Fields:      candidateFieldDocs(),
			},
			{
				Name:        "blackboard",
				Type:        "table",
				Description: "Host blackboard view.",
				Fields: []bt.LuaFieldDoc{
					{Name: "spawn_x", Type: "int32", Description: "Spawn anchor tile X."},
					// read is shadowed by the blackboard.read query below.
					{Name: "read", Type: "function() -> table", Description: "Shadowed by a method."},
					{Name: "custom", Type: "table", Description: "Tree-shared typed memory."},
				},
			},
			{Name: "state", Type: "table", Description: "Per-node-instance typed memory."},
		},
		Queries: []bt.LuaFunctionDoc{
			{
				Name:        "blackboard.read",
				Returns:     "table",
				Description: "Returns a fresh frozen snapshot.",
			},
			{
				Name:        "blackboard.custom.get",
				Parameters:  []bt.LuaFunctionParamDoc{{Name: "key", Type: "string", Description: "Declared key."}},
				Returns:     "bool|int32|string|nil",
				Description: "Reads tree-shared memory.",
			},
			{
				Name:        "state.get",
				Parameters:  []bt.LuaFunctionParamDoc{{Name: "key", Type: "string"}},
				Returns:     "bool|int32|string|nil",
				Description: "Reads per-node memory.",
			},
			{
				Name:       "observe",
				Parameters: []bt.LuaFunctionParamDoc{{Name: "ref", Type: "string", Description: "Entity reference."}},
				Returns:    "table|nil",
				ReturnFields: []bt.LuaFieldDoc{
					{Name: "ref", Type: "string", Description: "Observed entity reference."},
					{Name: "alive", Type: "bool", Description: "Whether the entity is alive."},
				},
				Description: "Observes a visible entity.",
			},
			{
				Name:         "closest",
				Returns:      "table|nil",
				ReturnClass:  "Candidate",
				ReturnFields: candidateFieldDocs(),
				Description:  "Returns the same record candidates and nearest carry.",
			},
		},
		Actions: []bt.LuaActionDoc{
			{
				Name:        "track_target",
				Parameters:  []bt.LuaFunctionParamDoc{{Name: "grace_ticks", Type: "int32", Optional: true, Description: "Grace window."}},
				Returns:     "bool",
				Description: "Refreshes target tracking.",
			},
			{
				Name: "cast_if",
				Parameters: []bt.LuaFunctionParamDoc{
					{Name: "slot", Type: "int32", Description: "Loadout slot index."},
					{
						Name:        "condition",
						Type:        "table",
						Description: "Status condition to satisfy.",
						Fields: []bt.LuaFieldDoc{
							{Name: "mode", Type: "string", Description: "Match mode."},
							{Name: "stat", Type: "buff_modifier_stat", Nullable: true, Description: "Optional stat filter."},
						},
					},
				},
				Returns:     "bool",
				Description: "Stages a conditional cast.",
			},
		},
	}
}

// candidateFieldDocs is one record declared from three places, to prove the
// three render as one shared class rather than three copies.
func candidateFieldDocs() []bt.LuaFieldDoc {
	return []bt.LuaFieldDoc{
		{Name: "ref", Type: "string", Description: "Opaque entity reference."},
		{
			Name:        "step",
			Type:        "table",
			Class:       "Step",
			Nullable:    true,
			Description: "The tile this candidate is gliding into.",
			Fields: []bt.LuaFieldDoc{
				{Name: "x", Type: "int32", Description: "Destination tile column."},
			},
		},
	}
}

func TestRenderLuaDefinitionsMatchesGolden(t *testing.T) {
	t.Parallel()

	rendered, err := bt.RenderLuaDefinitions(luaDefinitionsFixture(), bt.LuaDefinitionsOptions{
		Namespace: "DemoBT",
		Header:    []string{"Generated from a test fixture."},
	})
	require.NoError(t, err)

	goldenPath := filepath.Join("testdata", "luadefs_golden.lua")
	if *updateGolden {
		require.NoError(t, os.WriteFile(goldenPath, rendered, 0o600))
	}
	expected, err := os.ReadFile(goldenPath)
	require.NoError(t, err)
	assert.Equal(t, string(expected), string(rendered))
}

func TestRenderLuaDefinitionsIsDeterministic(t *testing.T) {
	t.Parallel()

	spec := luaDefinitionsFixture()
	first, err := bt.RenderLuaDefinitions(spec, bt.LuaDefinitionsOptions{})
	require.NoError(t, err)
	for range 8 {
		repeated, repeatErr := bt.RenderLuaDefinitions(spec, bt.LuaDefinitionsOptions{})
		require.NoError(t, repeatErr)
		require.Equal(t, string(first), string(repeated))
	}
}

func TestRenderLuaDefinitionsDefaultsNamespace(t *testing.T) {
	t.Parallel()

	rendered, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{}, bt.LuaDefinitionsOptions{})
	require.NoError(t, err)
	definitions := string(rendered)
	assert.Contains(t, definitions, "---@alias BT.Decision")
	for _, status := range []string{"success", "failure", "running"} {
		assert.Contains(t, definitions, `---| "`+status+`"`)
	}
	assert.Contains(t, definitions, "---@class BT.Context")
}

func TestRenderLuaDefinitionsRejectsInvalidNamespace(t *testing.T) {
	t.Parallel()

	for _, namespace := range []string{"1bad", "has space", "has.dot", "has-dash", "-"} {
		_, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{}, bt.LuaDefinitionsOptions{Namespace: namespace})
		require.Error(t, err, namespace)
		assert.Contains(t, err.Error(), "namespace")
	}
}

// A method nested under a context field that does not exist would be silently
// dropped from the definitions, so rendering fails closed instead.
func TestRenderLuaDefinitionsRejectsUnreachableMethodPath(t *testing.T) {
	t.Parallel()

	_, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{
		ContextFields: []bt.LuaFieldDoc{{Name: "tick", Type: "int64"}},
		Queries:       []bt.LuaFunctionDoc{{Name: "missing.get", Returns: "bool"}},
	}, bt.LuaDefinitionsOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing")
}

func TestRenderLuaDefinitionsRejectsDuplicateMethod(t *testing.T) {
	t.Parallel()

	_, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{
		Queries: []bt.LuaFunctionDoc{{Name: "observe", Returns: "bool"}},
		Actions: []bt.LuaActionDoc{{Name: "observe", Returns: "bool"}},
	}, bt.LuaDefinitionsOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "more than once")
}

func TestRegistryLuaDefinitionsDocumentsBuiltInMemorySurface(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[GuardTestBlackboard, *int]()
	registry := bt.NewRegistry[GuardTestBlackboard, *int, bt.Empty]().SetLuaBridge(bridge)

	rendered, err := registry.LuaDefinitions(bt.LuaDefinitionsOptions{})
	require.NoError(t, err)
	definitions := string(rendered)

	// The trampoline always installs these, so the definitions must show them
	// even though no host registered them.
	assert.Contains(t, definitions, "---@class BT.State")
	assert.Contains(t, definitions, "---@class BT.BlackboardCustom")
	assert.Contains(t, definitions, "---@field state BT.State")
	assert.Contains(t, definitions, "---@field custom BT.BlackboardCustom")
	// Host blackboard fields are projected from the bt struct tags.
	assert.Contains(t, definitions, "---@field waypoint integer")
	assert.Contains(t, definitions, "---@field home_x integer")
	// A writable host struct gets blackboard.read and blackboard.set.
	assert.Contains(t, definitions, "---@field read fun(): table")
	assert.Contains(t, definitions, "---@field set fun(name: string, value:")
}

// GuardTestBlackboard mirrors the guard example's host struct.
type GuardTestBlackboard struct {
	HomeX    int32  `bt:"home_x,readonly"`
	Waypoint int32  `bt:"waypoint"`
	Note     string `bt:"note,maxbytes=32"`
}

// TestRenderLuaDefinitionsRejectsRecordShadowingEnum covers a record whose
// class name is already an enum's alias. Emitting both would leave the editor
// with two declarations of one name, so the surface is refused instead.
func TestRenderLuaDefinitionsRejectsRecordShadowingEnum(t *testing.T) {
	t.Parallel()

	_, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{
		ParameterEnums: []bt.EnumSpec{{
			Name:   "stat",
			Values: []bt.EnumValue{{Value: "attack"}},
		}},
		ContextFields: []bt.LuaFieldDoc{{
			Name:   "stat",
			Type:   "table",
			Fields: []bt.LuaFieldDoc{{Name: "attack", Type: "int32"}},
		}},
	}, bt.LuaDefinitionsOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "BT.Stat")
	assert.Contains(t, err.Error(), "collides with the alias")
}

// TestRenderLuaDefinitionsRejectsSecondPathExtendingAClass covers two paths
// declaring the same class where the second also carries methods. The class is
// rendered once, so those methods would be dropped without a word.
func TestRenderLuaDefinitionsRejectsSecondPathExtendingAClass(t *testing.T) {
	t.Parallel()

	_, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{
		ContextFields: []bt.LuaFieldDoc{
			{
				Name:   "first",
				Type:   "table",
				Class:  "Shared",
				Fields: []bt.LuaFieldDoc{{Name: "ref", Type: "string"}},
			},
			{
				Name:   "second",
				Type:   "table",
				Class:  "Shared",
				Fields: []bt.LuaFieldDoc{{Name: "ref", Type: "string"}},
			},
		},
		Queries: []bt.LuaFunctionDoc{{Name: "second.refresh", Returns: "bool"}},
	}, bt.LuaDefinitionsOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "BT.Shared")
	assert.Contains(t, err.Error(), "already rendered from")
}

// TestRenderLuaDefinitionsSharesAClassBetweenPaths is the same shape without
// the second set of methods: one Go type reached from several paths is one Lua
// class, which is what lets a leaf pass a record from one call into another.
func TestRenderLuaDefinitionsSharesAClassBetweenPaths(t *testing.T) {
	t.Parallel()

	rendered, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{
		ContextFields: []bt.LuaFieldDoc{
			{
				Name:   "nearest",
				Type:   "table",
				Class:  "Candidate",
				Fields: []bt.LuaFieldDoc{{Name: "ref", Type: "string"}},
			},
			{
				Name:   "candidates",
				Type:   "list<table>",
				Class:  "Candidate",
				Fields: []bt.LuaFieldDoc{{Name: "ref", Type: "string"}},
			},
		},
	}, bt.LuaDefinitionsOptions{})
	require.NoError(t, err)
	definitions := string(rendered)
	assert.Equal(t, 1, strings.Count(definitions, "---@class BT.Candidate\n"),
		"a shared class is declared exactly once")
	assert.Contains(t, definitions, "---@field nearest BT.Candidate")
	assert.Contains(t, definitions, "---@field candidates BT.Candidate[]")
}

// TestRenderLuaDefinitionsRejectsInvalidClass covers a declared class name that
// is not a plain identifier, which could otherwise inject Lua into a class line.
func TestRenderLuaDefinitionsRejectsInvalidClass(t *testing.T) {
	t.Parallel()

	_, err := bt.RenderLuaDefinitions(bt.LuaLeafAPISpec{
		ContextFields: []bt.LuaFieldDoc{{
			Name:   "broken",
			Type:   "table",
			Class:  "Not An Identifier",
			Fields: []bt.LuaFieldDoc{{Name: "ref", Type: "string"}},
		}},
	}, bt.LuaDefinitionsOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Not An Identifier")
}

func TestRegistryLuaDefinitionsBlackboardReadWithNullaryMethods(t *testing.T) {
	t.Parallel()

	t.Run("only nullary read-only method documents read", func(t *testing.T) {
		t.Parallel()

		bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
		bridge.BlackboardMethod(
			"status_label",
			false,
			bt.LuaFunctionDoc{Returns: "string"},
			luascript.String("idle"),
			func(*bt.LuaSession[bt.Empty, bt.Empty], *bt.HostCall) (luascript.Value, error) {
				return luascript.String("idle"), nil
			},
		)
		registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)

		rendered, err := registry.LuaDefinitions(bt.LuaDefinitionsOptions{})
		require.NoError(t, err)
		definitions := string(rendered)

		assert.Contains(t, definitions, "---@field read fun(): table")
		assert.Contains(t, definitions, "read-only zero-argument blackboard method")
		assert.Contains(t, definitions, "---@field status_label fun(): string")
		assert.NotContains(t, definitions, "shortcut for ctx.blackboard.custom")
	})

	t.Run("only mutating or parameterized methods omit read", func(t *testing.T) {
		t.Parallel()

		bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
		bridge.BlackboardMethod(
			"mutate_only",
			true,
			bt.LuaFunctionDoc{Returns: "bool"},
			luascript.Bool(true),
			func(*bt.LuaSession[bt.Empty, bt.Empty], *bt.HostCall) (luascript.Value, error) {
				return luascript.Bool(true), nil
			},
		)
		bridge.BlackboardMethod(
			"lookup_key",
			false,
			bt.LuaFunctionDoc{
				Parameters: []bt.LuaFunctionParamDoc{{Name: "key", Type: "string"}},
				Returns:    "string",
			},
			luascript.String(""),
			func(*bt.LuaSession[bt.Empty, bt.Empty], *bt.HostCall) (luascript.Value, error) {
				return luascript.String(""), nil
			},
		)
		registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)

		rendered, err := registry.LuaDefinitions(bt.LuaDefinitionsOptions{})
		require.NoError(t, err)
		definitions := string(rendered)

		assert.NotContains(t, definitions, "---@field read fun(): table")
		assert.Contains(t, definitions, "shortcut for ctx.blackboard.custom")
	})
}

// namedRefCodec is a registered memory type that names the Lua type its values
// present as, which is how a host keeps the memory accessors precise.
type namedRefCodec struct{ entityRefCodec }

func (namedRefCodec) LuaType() string { return "string" }

// TestLuaDefinitionsRegisteredMemoryTypeResolves covers the Lua types the
// memory accessors render for a host-registered memory value type.
//
// A codec's Type() is a wire name in the same namespace as the built-in memory
// types, so emitting it verbatim produces a type the editor cannot resolve and
// a definitions file that does not type-check. Either the codec names a Lua
// type and the union stays precise, or the union renders as any.
func TestLuaDefinitionsRegisteredMemoryTypeResolves(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		codec    bt.MemoryTypeCodec[ecsBlackboard, *ecsEnv]
		wantType string
	}{
		{
			name:     "a codec naming no Lua type renders the union as any",
			codec:    entityRefCodec{},
			wantType: "any",
		},
		{
			name:     "a codec naming one keeps the union precise",
			codec:    namedRefCodec{},
			wantType: "boolean | integer | number | string | nil",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			bridge, err := bt.NewLuaBridge[ecsBlackboard, *ecsEnv]()
			require.NoError(t, err)
			require.NoError(t, bridge.RegisterMemoryType(testCase.codec))
			registry := bt.NewRegistry[ecsBlackboard, *ecsEnv, bt.Empty]().SetLuaBridge(bridge)

			rendered, err := registry.LuaDefinitions(bt.LuaDefinitionsOptions{Namespace: "BT"})
			require.NoError(t, err)
			definitions := string(rendered)

			// The wire name never reaches the output: it names no Lua type, and
			// nothing declares it.
			assert.NotContains(t, definitions, "entity_ref")
			assert.Contains(t, definitions, "---@field set fun(key: string, value: "+testCase.wantType+"): boolean")
			assert.Contains(t, definitions, "---@field get fun(key: string): "+testCase.wantType+" #")
			assertLuaDefinitionsDeclareEveryType(t, definitions)
		})
	}
}

// assertLuaDefinitionsDeclareEveryType checks the invariant the memory-type
// rendering exists to hold: every type a field references is either a Lua
// builtin or declared in the same file. A dangling name is what LuaLS reports
// as "Undefined type or alias".
func assertLuaDefinitionsDeclareEveryType(t *testing.T, definitions string) {
	t.Helper()

	declared := map[string]bool{}
	for line := range strings.SplitSeq(definitions, "\n") {
		for _, prefix := range []string{"---@class ", "---@alias "} {
			if name, found := strings.CutPrefix(line, prefix); found {
				declared[strings.Fields(name)[0]] = true
			}
		}
	}
	builtin := map[string]bool{
		"any": true, "boolean": true, "integer": true, "number": true,
		"string": true, "table": true, "nil": true, "function": true,
		"fun": true, "unknown": true, "self": true,
	}
	for line := range strings.SplitSeq(definitions, "\n") {
		if !strings.HasPrefix(line, "---@field ") {
			continue
		}
		// Keep the type expression: drop the @field tag, the member name, and
		// any trailing description.
		expression := strings.TrimPrefix(line, "---@field ")
		if index := strings.Index(expression, " "); index >= 0 {
			expression = expression[index+1:]
		}
		expression, _, _ = strings.Cut(expression, " # ")
		for _, token := range strings.FieldsFunc(expression, func(letter rune) bool {
			return (letter < 'a' || letter > 'z') && (letter < 'A' || letter > 'Z') &&
				(letter < '0' || letter > '9') && letter != '.' && letter != '_'
		}) {
			if builtin[token] || declared[token] {
				continue
			}
			// A parameter name reads as a token too, and only a dotted or
			// capitalised name can be one of this renderer's own types.
			if !strings.Contains(token, ".") {
				continue
			}
			t.Errorf("type %q is referenced but never declared:\n  %s", token, line)
		}
	}
}
