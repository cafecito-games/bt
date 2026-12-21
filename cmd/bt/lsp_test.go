// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/cafecito-games/luascript/pkg/lsp/lsptest"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func startLeafServer(t *testing.T, args ...string) *lsptest.Client {
	t.Helper()
	input, send := io.Pipe()
	receive, output := io.Pipe()
	var log bytes.Buffer
	done := make(chan int, 1)
	go func() {
		code := runCLI(append([]string{"lsp"}, args...), input, output, &log)
		_ = input.Close()
		_ = output.Close()
		done <- code
	}()
	client := lsptest.NewClient(receive, send)
	client.SetTimeout(5 * time.Second)
	t.Cleanup(func() {
		_ = send.Close()
		_ = receive.Close()
		select {
		case code := <-done:
			require.Equal(t, exitCodeOK, code, log.String())
		case <-time.After(5 * time.Second):
			t.Error("language server did not stop")
		}
	})
	result, err := client.Initialize(nil)
	require.NoError(t, err)
	require.Contains(t, string(result), `"name":"bt"`)
	return client
}

func TestLSPSentryDocuments(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("..", "..", "examples", "sentry", "lua")
	client := startLeafServer(t, "--lua-dir", dir, "--tree", filepath.Join(dir, "..", "sentry.json"))
	alert, err := luaSourceURI(filepath.Join(dir, "raise-alert.json"), "raise-alert.lua")
	require.NoError(t, err)
	patrol, err := luaSourceURI(filepath.Join(dir, "patrol.json"), "patrol.lua")
	require.NoError(t, err)
	outside, err := luaSourceURI(filepath.Join(t.TempDir(), "raise-alert.json"), "raise-alert.lua")
	require.NoError(t, err)

	const draft = `return function(world, options)
  world.blackboard.custom.set("alert_level", 2)
  world.state.set("steps", 1)
  if options.threshold then return "running" end
  return "success"
end`
	for _, uri := range []string{alert, patrol, outside} {
		require.NoError(t, client.Open(uri, 1, draft))
	}
	for _, tc := range []struct {
		uri   string
		lines []int
	}{{alert, []int{2}}, {patrol, []int{3}}, {outside, []int{1, 2, 3}}} {
		published, err := client.DiagnosticsAt(tc.uri, 1)
		require.NoError(t, err)
		var lines []int
		for _, raw := range published.Diagnostics {
			var diagnostic analysis.Diagnostic
			require.NoError(t, json.Unmarshal(raw, &diagnostic))
			lines = append(lines, diagnostic.Range.Start.Line)
		}
		require.Equal(t, tc.lines, lines, "%s: %s", tc.uri, published.Diagnostics)
	}

	// Requests must see even an incomplete, unsaved replacement.
	for _, uri := range []string{alert, patrol} {
		require.NoError(t, client.Change(uri, 2, "return function(c, opts)\n  if opts."))
		response, err := client.Call("textDocument/completion", lsptest.Position(uri, 1, len("  if opts.")))
		require.NoError(t, err)
		require.Equal(t, uri == alert, strings.Contains(string(response), `"label":"threshold"`), "%s", response)
	}
	_, err = client.Call("shutdown", nil)
	require.NoError(t, err)
	require.NoError(t, client.Notify("exit", nil))
	require.NoError(t, client.Wait())
}

func TestLSPContextChanges(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "new files #1")
	require.NoError(t, os.Mkdir(dir, 0o700))
	manifest := filepath.Join(dir, "draft.json")
	require.NoError(t, os.WriteFile(manifest, []byte(`{"type":"lua:draft","api_version":1,"source_file":"absent.lua"}`), 0o600))
	uri, err := luaSourceURI(manifest, "absent.lua")
	require.NoError(t, err)
	require.Contains(t, uri, "new%20files%20%231/absent.lua")
	client := startLeafServer(t, "--lua-leaf", manifest)
	const source = `return function(ctx, args) if args.goal then return "failure" end return "success" end`
	require.NoError(t, client.Open(uri, 1, source))
	expect := func(version, count int) {
		t.Helper()
		published, err := client.DiagnosticsAt(uri, version)
		require.NoError(t, err)
		require.Len(t, published.Diagnostics, count, "%s", published.Diagnostics)
	}
	expect(1, 1)
	document := analysis.EmptyDocumentContext()
	document.Fields = map[string]map[string]analysis.ContextField{"Args": {"goal": {Type: analysis.NamedType("integer")}}}
	require.NoError(t, client.SetContext(uri, document))
	expect(1, 0)
	require.NoError(t, client.SetContext(uri, analysis.DocumentContext{}))
	message, err := client.Await("window/showMessage", nil)
	require.NoError(t, err)
	require.Contains(t, string(message), "invalid")
	require.NoError(t, client.Change(uri, 2, source+" "))
	expect(2, 0)
	require.NoError(t, client.CloseDocument(uri))
	closed, err := client.Diagnostics(uri)
	require.NoError(t, err)
	require.Nil(t, closed.Version)
	require.NoError(t, client.Open(uri, 1, source))
	expect(1, 1)
	require.NoError(t, client.Change(uri, 2, strings.Repeat(" ", bt.DefaultLuaMaxSourceBytes+1)))
	large, err := client.DiagnosticsAt(uri, 2)
	require.NoError(t, err)
	require.Len(t, large.Diagnostics, 1)
	require.Contains(t, string(large.Diagnostics[0]), string(analysis.CodeSourceLimit))
}

func TestLSPInvalidWorkspace(t *testing.T) {
	t.Parallel()
	tree, dir, _ := writeCLIFixture(t)
	tmp := t.TempDir()
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(tmp, name)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		return path
	}
	other := write("other.json", `{"schema_version":1,"name":"other","root":{"type":"lua:idle"}}`)
	one := write("a.json", `{"type":"lua:a","api_version":1,"source_file":"x.lua"}`)
	two := write("b.json", `{"type":"lua:b","api_version":1,"source_file":"x.lua"}`)
	badAPI := write("api.json", `{"api_version":2}`)
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 2, "--lua-dir"},
		{[]string{"--json", "--lua-dir", dir}, 2, "--json"},
		{[]string{"--api", "-", "--lua-dir", dir}, 2, "stdin"},
		{[]string{"--lua-leaf", "-"}, 2, "stdin"},
		{[]string{"--lua-dir", dir, "--tree", "-"}, 2, "stdin"},
		{[]string{"--lua-dir", dir, "--api", badAPI}, 1, "api_version"},
		{[]string{"--lua-dir", dir, "--tree", tree, "--tree", other}, 1, "other, scout"},
		{[]string{"--lua-leaf", one, "--tree", tree}, 1, "no selected Lua leaves"},
		{[]string{"--lua-leaf", two, "--lua-leaf", one}, 1, "ambiguous source"},
		{[]string{"--lua-dir", t.TempDir()}, 1, "no Lua leaf manifests"},
	} {
		var stdout, stderr bytes.Buffer
		code := runCLI(append([]string{"lsp"}, tc.args...), strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, tc.code, code, "%v: %s", tc.args, stderr.String())
		require.Empty(t, stdout.String())
		require.Contains(t, stderr.String(), tc.want)
	}
	_, err := (lspInputs{manifests: make([]string, maxWorkspaceFiles+1)}).manifestPaths()
	require.ErrorContains(t, err, "manifests")
}

func TestLSPCommandCancellation(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("..", "..", "examples", "sentry", "lua")
	input, send := io.Pipe()
	defer func() { _ = send.Close() }()
	var stdout bytes.Buffer
	app := cliApp{stdin: input, stdout: &stdout, stderr: io.Discard}
	command := app.newRootCommand()
	command.SetArgs([]string{"lsp", "--lua-dir", dir})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := command.ExecuteContext(ctx)
	require.ErrorContains(t, err, context.Canceled.Error())
	require.Empty(t, stdout.String())
}

func TestLSPPublishedHostContext(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	registry, err := newCLIRegistry(false)
	require.NoError(t, err)
	require.NoError(t, registry.RegisterEnum(bt.EnumSpec{
		Name: "tone", Values: []bt.EnumValue{{Value: "quiet"}, {Value: "loud"}},
	}))
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	api, err := json.Marshal(spec)
	require.NoError(t, err)
	path := filepath.Join(dir, "api.json")
	require.NoError(t, os.WriteFile(path, api, 0o600))
	manifest := filepath.Join(dir, "say.json")
	require.NoError(t, os.WriteFile(manifest, []byte(`{"api_version":1,"type":"lua:say","source_file":"say.lua",
		"params":[{"name":"tone","kind":"enum","enum_ref":"tone"}]}`), 0o600))
	client := startLeafServer(t, "--api", path, "--lua-leaf", manifest)
	uri, err := luaSourceURI(manifest, "say.lua")
	require.NoError(t, err)
	require.NoError(t, client.Open(uri, 1, `return function(_, opts)
		if opts.tone == "quieet" then return "running" end
		return "success"
	end`))
	published, err := client.DiagnosticsAt(uri, 1)
	require.NoError(t, err)
	require.Len(t, published.Diagnostics, 1)
	require.Contains(t, string(published.Diagnostics[0]), string(analysis.CodeComparisonType))
	require.Contains(t, string(published.Diagnostics[0]), `"suggestion":"quiet"`)
}
