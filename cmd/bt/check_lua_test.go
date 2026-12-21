// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runAnalysisCheck(t *testing.T, wantCode int, args ...string) (checkReport, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	code := runCLI(append([]string{"check", "--json"}, args...), strings.NewReader(""), &out, &stderr)
	require.Equal(t, wantCode, code, out.String()+stderr.String())
	assert.Empty(t, stderr.String())
	var report checkReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	assert.Equal(t, wantCode == exitCodeOK, report.OK)
	return report, out.String()
}

func TestCheckLuaAnalysisOptInAndSourcePositions(t *testing.T) {
	sentry := filepath.Join("..", "..", "examples", "sentry")
	runAnalysisCheck(t, exitCodeOK, "--analyze-lua", "--lua-dir", filepath.Join(sentry, "lua"), filepath.Join(sentry, "sentry.json"))
	runAnalysisCheck(t, exitCodeUsage, "--analyze-lua")

	tree, dir, _ := writeCLIFixture(t)
	const source = `return function(ctx, args)
  if ctx.tick < 0 then
    local x = "🧭" .. ctx.staet
    local y = args.threshol
    math.flor(1)
    os.exit()
    ctx.state.get("steps")
    return "succes"
  end
  return "success"
end`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "hp_check.lua"), []byte(source), 0o600))
	plain, _ := runAnalysisCheck(t, exitCodeOK, "--lua-dir", dir, tree)
	assert.Empty(t, plain.Diagnostics)
	report, _ := runAnalysisCheck(t, exitCodeFailure, "--analyze-lua", "--lua-dir", dir, tree)
	expected := []string{"unknown-member", "unknown-member", "unknown-member", "unknown-global", "argument-type", "return-type"}
	require.Len(t, report.Diagnostics, len(expected))
	for i, finding := range report.Diagnostics {
		assert.Equal(t, expected[i], finding.Code)
		assert.Equal(t, "hp_check.lua", finding.Source)
		assert.Equal(t, "lua:hp-check", finding.LeafType)
		assert.Equal(t, "scout", finding.Tree)
		assert.Equal(t, analysis.DiagnosticSource, finding.Analyzer)
		assert.Equal(t, analysis.SeverityError, finding.Severity)
		require.NotNil(t, finding.Range)
		assert.Equal(t, i+2, finding.Range.Start.Line)
	}
	first := report.Diagnostics[0]
	assert.Equal(t, 26, first.Range.Start.Character)
	assert.Equal(t, 31, first.Range.End.Character)
	assert.Equal(t, "state", first.Data.(map[string]any)["suggestion"])

	var out, stderr bytes.Buffer
	code := runCLI([]string{"check", "--analyze-lua", "--lua-dir", dir, tree}, strings.NewReader(""), &out, &stderr)
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, out.String())
	assert.Contains(t, stderr.String(), "hp_check.lua:3:27: error [unknown-member]")
	assert.Contains(t, stderr.String(), "lua:hp-check, tree scout")
	assert.Contains(t, stderr.String(), "return-type")
}

func TestCheckLuaAnalysisDistinctTreesAndStandaloneLeaves(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "guard.json")
	require.NoError(t, os.WriteFile(manifest, []byte(`{"type":"lua:guard","api_version":1,"source_file":"guard.lua"}`), 0o600))
	source := `return function(ctx) ctx.blackboard.set("level", 1) return "success" end`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "guard.lua"), []byte(source), 0o600))
	tree := func(name, kind string) string {
		require.NoError(t, os.Mkdir(filepath.Join(dir, name), 0o700))
		file := filepath.Join(dir, name, "tree.json")
		doc := fmt.Sprintf(`{"schema_version":1,"name":%q,
			"shared_blackboard_keys":[{"name":"level","type":%q}],
			"root":{"type":"Sequence","children":[{"type":"lua:guard"},{"type":"lua:guard"}]}}`, name, kind)
		require.NoError(t, os.WriteFile(file, []byte(doc), 0o600))
		return file
	}
	a, b := tree("a", "string"), tree("b", "int32")
	report, first := runAnalysisCheck(t, exitCodeFailure, "--analyze-lua", "--lua-leaf", manifest, b, a)
	require.Len(t, report.Trees, 2)
	assert.Equal(t, a, report.Trees[0].Source)
	assert.Equal(t, b, report.Trees[1].Source)
	require.Len(t, report.Diagnostics, 1)
	assert.Equal(t, "a", report.Diagnostics[0].Tree)
	assert.Equal(t, "argument-type", report.Diagnostics[0].Code)
	_, reversed := runAnalysisCheck(t, exitCodeFailure, "--analyze-lua", "--lua-leaf", manifest, a, b)
	assert.Equal(t, first, reversed)
	runAnalysisCheck(t, exitCodeUsage, "--analyze-lua", "--lua-leaf", manifest, a, a)
	runAnalysisCheck(t, exitCodeOK, "--analyze-lua", "--lua-leaf", manifest, b)
	standalone, _ := runAnalysisCheck(t, exitCodeFailure, "--analyze-lua", "--lua-leaf", manifest)
	require.Len(t, standalone.Diagnostics, 1)
	assert.Empty(t, standalone.Diagnostics[0].Tree)
	assert.Contains(t, standalone.Diagnostics[0].Message, "Shared")
	runAnalysisCheck(t, exitCodeOK, "--analyze-lua", "--allow-dynamic-memory", "--lua-leaf", manifest)
}

func TestCheckLuaAnalysisBudgetWarningFailsCheck(t *testing.T) {
	_, dir, _ := writeCLIFixture(t)
	// A chain longer than the inference pass budget leaves the view incomplete.
	var source strings.Builder
	source.WriteString("local function f0(v) return v end\n")
	for i := 1; i <= analysis.DefaultMaxInferencePasses; i++ {
		fmt.Fprintf(&source, "local function f%d(v) return f%d(v) end\n", i, i-1)
	}
	fmt.Fprintf(&source, `return function(ctx) f%d(ctx) return "success" end`, analysis.DefaultMaxInferencePasses)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "idle.lua"), []byte(source.String()), 0o600))
	report, _ := runAnalysisCheck(t, exitCodeFailure, "--analyze-lua", "--lua-leaf", filepath.Join(dir, "idle.json"))
	require.Len(t, report.Diagnostics, 1)
	assert.Equal(t, "analysis-limit", report.Diagnostics[0].Code)
	assert.Equal(t, analysis.SeverityWarning, report.Diagnostics[0].Severity)
	assert.Contains(t, report.Diagnostics[0].Message, "incomplete")
}

func TestCheckLuaAnalysisPreservesCompileFailure(t *testing.T) {
	_, dir, _ := writeCLIFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "idle.lua"), []byte("return 1"), 0o600))
	_, plain := runAnalysisCheck(t, exitCodeFailure, "--lua-dir", dir)
	_, analyzed := runAnalysisCheck(t, exitCodeFailure, "--analyze-lua", "--lua-dir", dir)
	assert.Equal(t, plain, analyzed)
}
