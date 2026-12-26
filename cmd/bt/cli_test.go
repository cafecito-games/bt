// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func writeCLIFixture(t *testing.T) (treePath, luaDir, casesPath string) {
	t.Helper()
	dir := t.TempDir()
	luaDir = filepath.Join(dir, "lua")
	require.NoError(t, os.MkdirAll(luaDir, 0o755))

	leafManifest := `{
		"type": "lua:hp-check",
		"api_version": 1,
		"params": [{"name": "threshold", "kind": "int32"}],
		"state_keys": [{"name": "alerts", "type": "int32", "default": 0}],
		"source_file": "hp_check.lua"
	}`
	leafSource := `return function(ctx, args)
		if ctx.env.hp == nil or ctx.env.hp >= args.threshold then
			return "failure"
		end
		local alerts = ctx.state.get("alerts") + 1
		ctx.state.set("alerts", alerts)
		ctx.blackboard.set("alert_count", alerts)
		ctx.emit("low_hp", { hp = ctx.env.hp, alerts = alerts })
		return "running"
	end`

	require.NoError(t, os.WriteFile(filepath.Join(luaDir, "hp_check.json"), []byte(leafManifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(luaDir, "hp_check.lua"), []byte(leafSource), 0o600))

	idleManifest := `{
		"type": "lua:idle",
		"api_version": 1,
		"source_file": "idle.lua"
	}`
	idleSource := `return function(ctx, args)
		ctx.emit("idle")
		return "success"
	end`
	require.NoError(t, os.WriteFile(filepath.Join(luaDir, "idle.json"), []byte(idleManifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(luaDir, "idle.lua"), []byte(idleSource), 0o600))

	treeJSON := `{
		"schema_version": 1,
		"name": "scout",
		"shared_blackboard_keys": [
			{"name": "alert_count", "type": "int32", "default": 0}
		],
		"root": {
			"type": "Selector",
			"children": [
				{
					"type": "lua:hp-check",
					"label": "flee",
					"params": {"threshold": 30}
				},
				{
					"type": "lua:idle",
					"label": "idle"
				}
			]
		}
	}`
	treePath = filepath.Join(dir, "scout.json")
	require.NoError(t, os.WriteFile(treePath, []byte(treeJSON), 0o600))

	casesJSON := `{
		"cases": [
			{
				"name": "low hp triggers flee then recovers to idle",
				"ticks": [
					{
						"env": {"hp": 15},
						"expect_status": "running",
						"expect_active_labels": ["flee"],
						"expect_events": [{"name": "low_hp", "payload": {"hp": 15, "alerts": 1}}],
						"expect_blackboard": {"alert_count": 1},
						"expect_no_faults": true
					},
					{
						"env": {"hp": 80},
						"expect_status": "success",
						"expect_active_labels": ["idle"],
						"expect_events": [{"name": "idle"}],
						"expect_blackboard": {"alert_count": 1},
						"expect_no_faults": true
					}
				]
			}
		]
	}`
	casesPath = filepath.Join(dir, "cases.json")
	require.NoError(t, os.WriteFile(casesPath, []byte(casesJSON), 0o600))
	return treePath, luaDir, casesPath
}

func TestCLIDescribeCheckRenderRunAndTest(t *testing.T) {
	t.Parallel()

	treePath, luaDir, casesPath := writeCLIFixture(t)

	// describe --json
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"describe", "--json"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	var desc describeReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &desc))
	assert.True(t, desc.OK)
	assert.Equal(t, 1, desc.API.TreeSchemaVersion)
	assert.NotEmpty(t, desc.Commands)

	// check --json
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"check", "--json", "--lua-dir", luaDir, treePath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	var checked checkReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &checked))
	assert.True(t, checked.OK)
	require.Len(t, checked.Trees, 1)
	assert.Equal(t, "scout", checked.Trees[0].Name)
	assert.Len(t, checked.LuaLeaves, 2)

	// check --json on invalid tree returns exit code 1 with structured diagnostic.
	stdout.Reset()
	stderr.Reset()
	badTree := `{"schema_version": 99, "name": "bad", "root": {"type": "Selector", "children": []}}`
	code = runCLI([]string{"check", "--json", "-"}, strings.NewReader(badTree), &stdout, &stderr)
	assert.Equal(t, exitCodeFailure, code)
	var badChecked checkReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &badChecked))
	assert.False(t, badChecked.OK)
	require.Len(t, badChecked.Diagnostics, 1)
	assert.Equal(t, "schema_version", badChecked.Diagnostics[0].Code)

	// render --json
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"render", "--json", "--lua-dir", luaDir, treePath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	var rendered renderReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &rendered))
	assert.True(t, rendered.OK)
	assert.Len(t, rendered.Outline, 3)
	assert.Len(t, rendered.Labels, 2)

	// run --json
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{
		"run", "--json",
		"--lua-dir", luaDir,
		"--ticks", "2",
		"--env", `{"hp": 10}`,
		"--fail-on-fault",
		treePath,
	}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	var runOut runReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &runOut))
	assert.True(t, runOut.OK)
	require.Len(t, runOut.Ticks, 2)
	assert.Equal(t, "running", runOut.Ticks[0].Status)
	assert.InDelta(t, float64(2), runOut.Ticks[1].Blackboard["alert_count"], 1e-9)

	// test --json --cases
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{
		"test", "--json",
		"--lua-dir", luaDir,
		"--cases", casesPath,
		treePath,
	}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	var testOut testReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &testOut))
	assert.True(t, testOut.OK)
	assert.Equal(t, 1, testOut.Passed)
	assert.Equal(t, 0, testOut.Failed)
}

func TestCLIDescribeDefinitions(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"describe", "--definitions"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())

	definitions := stdout.String()
	assert.True(t, strings.HasPrefix(definitions, "---@meta _\n"), definitions)
	assert.Contains(t, definitions, "---@alias BT.Decision")
	for _, status := range []string{"success", "failure", "running"} {
		assert.Contains(t, definitions, `---| "`+status+`"`)
	}
	assert.Contains(t, definitions, "---@class BT.Context")
	assert.Contains(t, definitions, "---@field tick integer")
	assert.Contains(t, definitions, "---@field emit fun(name: string, payload?: any): boolean")

	// --namespace renames every generated class and alias.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--namespace", "WorldBT"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	assert.Contains(t, stdout.String(), "---@class WorldBT.Context")
	assert.NotContains(t, stdout.String(), "---@class BT.Context")

	// An invalid namespace is a usage error, not a malformed definitions file.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--namespace", "not valid"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeFailure, code)

	// --definitions and --json ask for two different documents on stdout.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--json"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeUsage, code)
}

func TestCLIDescribeDefinitionsFromAPI(t *testing.T) {
	t.Parallel()

	// Capture the built-in definitions output and the published API spec JSON.
	var builtinDefs, builtinStderr bytes.Buffer
	code := runCLI([]string{"describe", "--definitions"}, strings.NewReader(""), &builtinDefs, &builtinStderr)
	require.Equal(t, exitCodeOK, code, builtinStderr.String())
	require.Empty(t, builtinStderr.String())

	var describeJSON, describeStderr bytes.Buffer
	code = runCLI([]string{"describe", "--json"}, strings.NewReader(""), &describeJSON, &describeStderr)
	require.Equal(t, exitCodeOK, code, describeStderr.String())

	var envelope struct {
		API json.RawMessage `json:"api"`
	}
	require.NoError(t, json.Unmarshal(describeJSON.Bytes(), &envelope))
	require.NotEmpty(t, envelope.API)

	tempDir := t.TempDir()
	specPath := filepath.Join(tempDir, "lua-leaf-api.json")
	require.NoError(t, os.WriteFile(specPath, envelope.API, 0o600))

	// Round trip from a file must be byte-identical and omit the input path.
	var stdout, stderr bytes.Buffer
	code = runCLI([]string{"describe", "--definitions", "--api", specPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	assert.Empty(t, stderr.String())
	assert.Equal(t, builtinDefs.String(), stdout.String())
	assert.NotContains(t, stdout.String(), specPath)

	// Round trip from stdin via --api - must also be byte-identical.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--api", "-"}, bytes.NewReader(envelope.API), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	assert.Empty(t, stderr.String())
	assert.Equal(t, builtinDefs.String(), stdout.String())

	// --namespace applies to a caller-supplied spec.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--api", specPath, "--namespace", "WorldBT"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	assert.Empty(t, stderr.String())
	assert.Contains(t, stdout.String(), "---@class WorldBT.Context")
	assert.NotContains(t, stdout.String(), "---@class BT.Context")

	// Unknown top-level keys are tolerated so newer published specs still render.
	var specMap map[string]any
	require.NoError(t, json.Unmarshal(envelope.API, &specMap))
	specMap["future_extension"] = map[string]any{"enabled": true}
	unknownKeyBytes, err := json.Marshal(specMap)
	require.NoError(t, err)

	unknownKeyPath := filepath.Join(tempDir, "unknown-key.json")
	require.NoError(t, os.WriteFile(unknownKeyPath, unknownKeyBytes, 0o600))

	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--api", unknownKeyPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	assert.Empty(t, stderr.String())
	assert.Equal(t, builtinDefs.String(), stdout.String())

	// A skewed api_version warns on stderr and still renders.
	specMap["api_version"] = 99
	skewedBytes, err := json.Marshal(specMap)
	require.NoError(t, err)

	skewedPath := filepath.Join(tempDir, "skewed.json")
	require.NoError(t, os.WriteFile(skewedPath, skewedBytes, 0o600))

	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--api", skewedPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	assert.Equal(t, builtinDefs.String(), stdout.String())
	assert.Contains(t, stderr.String(), "api_version")
	assert.Contains(t, stderr.String(), "99")

	// --api without --definitions is a usage error.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--api", specPath}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeUsage, code)

	// --api with --allow-dynamic-memory is a usage error.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--api", specPath, "--allow-dynamic-memory"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeUsage, code)

	// Malformed JSON exits with exitCodeFailure.
	malformedPath := filepath.Join(tempDir, "malformed.json")
	require.NoError(t, os.WriteFile(malformedPath, []byte(`{"api_version":`), 0o600))

	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--api", malformedPath}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeFailure, code)
	assert.NotEmpty(t, stderr.String())

	// A missing file exits with exitCodeFailure.
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"describe", "--definitions", "--api", filepath.Join(tempDir, "missing.json")}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeFailure, code)
	assert.NotEmpty(t, stderr.String())
}

// The sentry example commits generated definitions so editors work on a fresh
// checkout. Regenerate with:
//
//	go run ./cmd/bt describe --definitions > examples/sentry/tools/lua/bt.d.lua
func TestSentryExampleDefinitionsAreCurrent(t *testing.T) {
	t.Parallel()

	committedPath := filepath.Join("..", "..", "examples", "sentry", "tools", "lua", "bt.d.lua")
	committed, err := os.ReadFile(committedPath)
	require.NoError(t, err)

	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"describe", "--definitions"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())

	assert.Equal(t, string(committed), stdout.String(),
		"examples/sentry/tools/lua/bt.d.lua is stale; regenerate it with "+
			"`go run ./cmd/bt describe --definitions > examples/sentry/tools/lua/bt.d.lua`")
}

// The codegen example commits generated bridge registration. Regenerate with:
//
//	go generate ./examples/codegen
func TestCodegenExampleIsCurrent(t *testing.T) {
	t.Parallel()

	packageDir := filepath.Join("..", "..", "examples", "codegen")
	committed, err := os.ReadFile(filepath.Join(packageDir, "surface_gen.go"))
	require.NoError(t, err)

	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"codegen", packageDir}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())

	assert.Equal(t, string(committed), stdout.String(),
		"examples/codegen/surface_gen.go is stale; regenerate it with `go generate ./examples/codegen`")
}

func describeOutput(t *testing.T, stdin []byte, flags ...string) []byte {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runCLI(append([]string{"describe"}, flags...), bytes.NewReader(stdin), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, stderr.String())
	require.Empty(t, stderr.String())
	return stdout.Bytes()
}

func TestCLIDescribeLuaContracts(t *testing.T) {
	t.Parallel()

	var report describeReport
	require.NoError(t, json.Unmarshal(describeOutput(t, nil, "--json"), &report))
	api, err := json.Marshal(report.API)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "api.json")
	require.NoError(t, os.WriteFile(path, api, 0o600))

	sentry := filepath.Join("..", "..", "examples", "sentry")
	tree := filepath.Join(sentry, "sentry.json")
	leaf := filepath.Join(sentry, "lua", "raise-alert.json")
	for _, flags := range [][]string{{"--profile"}, {"--context", "--lua-leaf", leaf, "--tree", tree}} {
		expected := describeOutput(t, nil, flags...)
		assert.Equal(t, expected, describeOutput(t, nil, flags...))
		assert.Equal(t, expected, describeOutput(t, nil, append(flags, "--api", path)...))
		assert.Equal(t, expected, describeOutput(t, api, append(flags, "--api", "-")...))
	}

	profile, err := analysis.LoadProfile(describeOutput(t, nil, "--profile"))
	require.NoError(t, err)
	manifest, err := os.ReadFile(leaf)
	require.NoError(t, err)
	context, err := profile.LoadContext(describeOutput(t, manifest, "--context", "--lua-leaf", "-", "--tree", tree))
	require.NoError(t, err)
	assert.Equal(t, analysis.NamedType(analysis.TypeInteger), context.Context().Fields["Args"]["threshold"].Type)
	assert.Equal(t, analysis.NamedType(analysis.TypeInteger), context.Context().Keys["Shared"]["alert_level"])

	treeData, err := os.ReadFile(tree)
	require.NoError(t, err)
	patrol := filepath.Join(sentry, "lua", "patrol.json")
	context, err = profile.LoadContext(describeOutput(t, treeData, "--context", "--lua-leaf", patrol, "--tree", "-"))
	require.NoError(t, err)
	assert.Empty(t, context.Context().Fields["Args"])
	assert.Contains(t, context.Context().Keys["State"], "steps")
	assert.Contains(t, context.Context().Keys["Shared"], "alert_level")
}

func TestCLIDescribeLuaContractsFromHost(t *testing.T) {
	t.Parallel()

	registry, err := newCLIRegistry(false)
	require.NoError(t, err)
	require.NoError(t, registry.RegisterEnum(bt.EnumSpec{
		Name: "stance", Values: []bt.EnumValue{{Value: "advance"}, {Value: "hold"}},
	}))
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	spec.MemoryValueTypes = append(spec.MemoryValueTypes, bt.MemoryValueTypeDoc{Type: "entity_ref", LuaType: "string"})
	api, err := json.Marshal(spec)
	require.NoError(t, err)
	profile, err := analysis.LoadProfile(describeOutput(t, api, "--profile", "--api", "-"))
	require.NoError(t, err)

	// There is no Lua source, and this private-only leaf has no tree.
	manifest := filepath.Join(t.TempDir(), "order.json")
	require.NoError(t, os.WriteFile(manifest, []byte(`{
		"type":"lua:order","api_version":1,"source_file":"missing.lua",
		"params":[{"name":"order","kind":"enum","enum_ref":"stance"}],
		"state_keys":[{"name":"target","type":"entity_ref"}]
	}`), 0o600))
	context, err := profile.LoadContext(describeOutput(t, api, "--context", "--api", "-", "--lua-leaf", manifest))
	require.NoError(t, err)
	assert.Equal(t, analysis.UnionType(analysis.LiteralType("advance"), analysis.LiteralType("hold")), context.Context().Fields["Args"]["order"].Type)
	assert.Equal(t, analysis.NamedType(analysis.TypeString), context.Context().Keys["State"]["target"])
	assert.NotContains(t, context.Context().Keys, "Shared")
}

func TestCLIDescribeLuaContractUsage(t *testing.T) {
	t.Parallel()

	for _, flags := range [][]string{
		{"--profile", "--json"}, {"--profile", "--definitions"}, {"--profile", "--context"},
		{"--profile", "--namespace", "Game"}, {"--profile", "--api", "-", "--allow-dynamic-memory"},
		{"--profile", "--tree", "-"}, {"--lua-leaf", "-"}, {"--context"}, {"--context", "--lua-leaf="},
		{"--context", "--lua-leaf", "-", "--api", "-"}, {"--context", "--lua-leaf", "-", "--tree", "-"},
		{"--context", "--lua-leaf", "a", "--tree", "-", "--api", "-"},
		{"--context", "--lua-leaf", "-", "--lua-leaf", "b"},
		{"--context", "--lua-leaf", "-", "--tree", "a", "--tree", "b"},
		{"--profile", "--api", "-", "--api", "b"}, {"--profile", "--api="},
	} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			stdin := strings.NewReader("untouched")
			code := runCLI(append([]string{"describe"}, flags...), stdin, &stdout, &stderr)
			assert.Equal(t, exitCodeUsage, code)
			assert.Empty(t, stdout.String())
			assert.NotEmpty(t, stderr.String())
			assert.Equal(t, len("untouched"), stdin.Len())
		})
	}
}

func TestCLICheckLocatesTreeErrors(t *testing.T) {
	t.Parallel()

	const tree = "{\"schema_version\":1,\"name\":\"t\",\n  \"root\":{\"type\":\"Mystery\"}}"
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"check", "--json", "-"}, strings.NewReader(tree), &stdout, &stderr)
	require.Equal(t, exitCodeFailure, code)
	var report checkReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Len(t, report.Diagnostics, 1)
	assert.Equal(t, "unknown_node_type", report.Diagnostics[0].Code)
	assert.Equal(t, &analysis.Range{
		Start: analysis.Position{Line: 1, Character: 17},
		End:   analysis.Position{Line: 1, Character: 26},
	}, report.Diagnostics[0].Range)

	stdout.Reset()
	code = runCLI([]string{"check", "-"}, strings.NewReader(tree), &stdout, &stderr)
	require.Equal(t, exitCodeFailure, code)
	assert.True(t, strings.HasPrefix(stderr.String(), "<stdin>:2:18: bt: "), stderr.String())
}

func TestCLIDescribeLuaContractFailures(t *testing.T) {
	t.Parallel()

	leaf := filepath.Join("..", "..", "examples", "sentry", "lua", "patrol.json")
	for _, test := range []struct {
		name, input, want string
		flags             []string
	}{
		{"unknown field", `{"limits":{"other":1}}`, "other", nil},
		{"duplicate field", `{"api_version":99,"api_version":1}`, "more than once", nil},
		{"wrong case", `{"API_VERSION":1}`, "non-canonical", nil},
		{"unsupported version", `{"api_version":99}`, "99", nil},
		{"incomplete API", `{"api_version":1,"tree_schema_version":1,"memory_policy":"strict","limits":{"max_source_bytes":1024}}`, "context_fields", nil},
		{"trailing document", `{} {}`, "trailing", nil},
		{"bad Unicode", `{"memory_policy":"\uD800"}`, "surrogate", nil},
		{"oversize", strings.Repeat(" ", maxLuaDeclarationBytes+1), "exceeds", nil},
		{"deep", strings.Repeat("[", maxLuaDeclarationDepth+1), "nesting", nil},
		{"missing API", "", "missing.json", []string{"--profile", "--api", filepath.Join(t.TempDir(), "missing.json")}},
		{"bad manifest", `{"type":"lua:a","api_version":1,"source_file":"../a.lua"}`, "source_file", []string{"--context", "--lua-leaf", "-"}},
		{"unknown leaf", `{"schema_version":1,"name":"other","root":{"type":"lua:other"}}`, "lua:patrol", []string{"--context", "--lua-leaf", leaf, "--tree", "-"}},
		{"bad tree", `{"schema_version":1,"name":"bad","root":{"type":"lua:patrol"},"shared_blackboard_keys":[{"name":"alert","type":"missing"}]}`, "missing", []string{"--context", "--lua-leaf", leaf, "--tree", "-"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			flags := test.flags
			if flags == nil {
				flags = []string{"--profile", "--api", "-"}
			}
			var stdout, stderr bytes.Buffer
			code := runCLI(append([]string{"describe"}, flags...), strings.NewReader(test.input), &stdout, &stderr)
			assert.Equal(t, exitCodeFailure, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), test.want)
		})
	}
}
