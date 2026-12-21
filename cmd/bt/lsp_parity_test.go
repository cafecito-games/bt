// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/cafecito-games/luascript/pkg/headless"
	"github.com/cafecito-games/luascript/pkg/lsp/lsptest"
	"github.com/stretchr/testify/require"
)

func TestLSPSentryContractParity(t *testing.T) {
	t.Parallel()

	dir := filepath.Join("..", "..", "examples", "sentry")
	manifest := filepath.Join(dir, "lua", "raise-alert.json")
	tree := filepath.Join(dir, "sentry.json")
	uri, err := luaSourceURI(manifest, "raise-alert.lua")
	require.NoError(t, err)
	profile, err := analysis.LoadProfile(describeOutput(t, nil, "--profile"))
	require.NoError(t, err)
	context, err := profile.LoadContext(describeOutput(t, nil, "--context", "--lua-leaf", manifest, "--tree", tree))
	require.NoError(t, err)

	// An unsaved typo after a non-BMP character distinguishes UTF-16 columns
	// from both rune counts and UTF-8 byte offsets.
	const source = `return function(ctx, args)
  ctx.emit("🛡", {value = args.threshol})
  if args.threshold then return "success" end
  return "failure"
end`
	diagnosis, err := analysis.Diagnose([]byte(source), context, analysis.DiagnoseOptions{})
	require.NoError(t, err)
	require.Len(t, diagnosis.Diagnostics, 1)
	typo := diagnosis.Diagnostics[0]
	require.Equal(t, analysis.CodeUnknownMember, typo.Code)
	require.Equal(t, analysis.UnknownMemberData{Name: "threshol", Receiver: "Args", Suggestion: "threshold"}, typo.Data)
	require.Equal(t, analysis.Range{
		Start: analysis.Position{Line: 1, Character: 31},
		End:   analysis.Position{Line: 1, Character: 39},
	}, typo.Range)

	headlessAnswer := func(name string) string {
		t.Helper()
		query, ok := headless.Lookup(name)
		require.True(t, ok)
		answer, err := query.Answer(headless.Input{Source: []byte(source), Context: context, URI: uri, Offset: typo.Span.Start})
		require.NoError(t, err)
		return string(answer)
	}
	client := startLeafServer(t, "--lua-leaf", manifest, "--tree", tree)
	require.NoError(t, client.Open(uri, 1, source))
	published, err := client.DiagnosticsAt(uri, 1)
	require.NoError(t, err)
	actual, err := json.Marshal(published.Diagnostics)
	require.NoError(t, err)
	expected, err := json.Marshal(diagnosis.Diagnostics)
	require.NoError(t, err)
	require.JSONEq(t, string(expected), string(actual))
	require.JSONEq(t, headlessAnswer("diagnose"), string(actual))

	actions, err := client.Call("textDocument/codeAction", map[string]any{
		"textDocument": map[string]string{"uri": uri},
		"range":        analysis.Range{Start: typo.Range.Start, End: typo.Range.Start},
		"context":      map[string]any{"diagnostics": published.Diagnostics},
	})
	require.NoError(t, err)
	require.JSONEq(t, headlessAnswer("code-actions"), string(actions))
	var fixes []struct{ Edit analysis.WorkspaceEdit }
	require.NoError(t, json.Unmarshal(actions, &fixes))
	require.Len(t, fixes, 1)
	require.Equal(t, []analysis.TextEdit{{Range: typo.Range, NewText: "threshold"}}, fixes[0].Edit.Changes[uri])

	hover, err := client.Call("textDocument/hover", lsptest.Position(uri, 2, 12))
	require.NoError(t, err)
	require.Contains(t, string(hover), "integer")
	signature, err := client.Call("textDocument/signatureHelp", lsptest.Position(uri, 1, 17))
	require.NoError(t, err)
	require.Contains(t, string(signature), "payload")
	require.Contains(t, string(signature), `"activeParameter":1`)
}
