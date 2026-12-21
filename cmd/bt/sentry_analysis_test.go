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
	"github.com/cafecito-games/luascript/pkg/headless"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func TestSentryAnalysisParity(t *testing.T) {
	t.Parallel()
	sentry := filepath.Join("..", "..", "examples", "sentry")
	tree := filepath.Join(sentry, "sentry.json")
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Join(sentry, "lua"))))
	leaves, err := bt.LoadLuaLeafDescriptors(os.DirFS(dir), ".")
	require.NoError(t, err)
	require.Len(t, leaves, 2)

	profile, err := analysis.LoadProfile(describeOutput(t, nil, "--profile"))
	require.NoError(t, err)
	client := startLeafServer(t, "--lua-dir", dir, "--tree", tree)
	query, ok := headless.Lookup("diagnose")
	require.True(t, ok)
	runAnalysisCheck(t, exitCodeOK, "--analyze-lua", "--lua-dir", dir, tree)

	// Each edit is made on a copy. All four paths see exactly the same bytes.
	for _, leaf := range leaves {
		name := leaf.SourceName
		manifest := filepath.Join(dir, strings.TrimSuffix(name, ".lua")+".json")
		document, err := profile.LoadContext(describeOutput(t, nil, "--context", "--lua-leaf", manifest, "--tree", tree))
		require.NoError(t, err)
		uri, err := luaSourceURI(manifest, name)
		require.NoError(t, err)
		require.NoError(t, client.Open(uri, 1, string(leaf.Source)))
		clean, err := client.DiagnosticsAt(uri, 1)
		require.NoError(t, err)
		require.Empty(t, clean.Diagnostics)

		key, typo := "steps", "stepz"
		if leaf.Type == "lua:raise-alert" {
			key, typo = "alert_level", "alert_levl"
		}
		edited := bytes.Replace(leaf.Source, []byte(`"`+key+`"`), []byte(`"`+typo+`"`), 1)
		result, err := bt.AnalyzeLua(profile, document.Context(), edited, analysis.DiagnoseOptions{})
		require.NoError(t, err)
		require.False(t, result.OK)
		require.Len(t, result.Diagnostics, 1)
		finding := result.Diagnostics[0]
		require.Equal(t, analysis.CodeArgumentType, finding.Code)
		require.Equal(t, key, finding.Data.(analysis.ArgumentTypeData).Suggestion)
		require.Equal(t, `"`+typo+`"`, string(edited[finding.Span.Start:finding.Span.End]))

		wire, err := json.Marshal(result.Diagnostics)
		require.NoError(t, err)
		headlessJSON, err := query.Answer(headless.Input{Source: edited, Context: document})
		require.NoError(t, err)
		require.JSONEq(t, string(wire), string(headlessJSON))
		require.NoError(t, client.Change(uri, 2, string(edited)))
		published, err := client.DiagnosticsAt(uri, 2)
		require.NoError(t, err)
		lspJSON, err := json.Marshal(published.Diagnostics)
		require.NoError(t, err)
		require.JSONEq(t, string(wire), string(lspJSON))

		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, edited, 0o600))
		report, _ := runAnalysisCheck(t, exitCodeFailure, "--analyze-lua", "--lua-dir", dir, tree)
		require.NoError(t, os.WriteFile(path, leaf.Source, 0o600))
		require.Len(t, report.Diagnostics, 1)
		got := report.Diagnostics[0]
		require.Equal(t, leaf.Type, got.LeafType)
		require.Equal(t, name, got.Source)
		require.Equal(t, "sentry", got.Tree)
		require.NotNil(t, got.Range)
		checkJSON, err := json.Marshal([]analysis.Diagnostic{{
			Range: *got.Range, Severity: got.Severity, Code: analysis.DiagnosticCode(got.Code),
			Source: got.Analyzer, Message: got.Message, Data: got.Data,
		}})
		require.NoError(t, err)
		require.JSONEq(t, string(wire), string(checkJSON))
	}
}
