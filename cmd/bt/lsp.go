// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/cafecito-games/luascript/pkg/lsp"
	"github.com/spf13/cobra"

	"github.com/cafecito-games/bt/pkg/bt"
)

type lspInputs struct {
	api, dir         string
	manifests, trees []string
	dynamic          bool
}

func (app *cliApp) newLSPCommand() *cobra.Command {
	var inputs lspInputs
	command := &cobra.Command{
		Use:   "lsp",
		Short: "Serve Lua leaf editor features over stdin and stdout",
		Long: "Serve Lua leaf editor features over stdin and stdout. Select at most one tree per leaf. " +
			"Declarations are read once at startup. Restart to reload files or send luascript/setDocumentContext for an open document.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if err := inputs.validate(command); err != nil {
				return &cliError{exitCode: exitCodeUsage, message: err.Error()}
			}
			server, err := app.luaServer(inputs)
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			if err := server.Serve(command.Context(), app.stdin, app.stdout); err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			return nil
		},
	}
	flags := command.Flags()
	flags.Func("api", "host Lua leaf API `file`", singleInputPath(&inputs.api))
	flags.Func("lua-dir", "`directory` of Lua leaf JSON manifests", singleInputPath(&inputs.dir))
	flags.StringArrayVar(&inputs.manifests, "lua-leaf", nil, "path to a Lua leaf JSON manifest (repeatable)")
	flags.StringArrayVar(&inputs.trees, "tree", nil, "tree document supplying shared keys (repeatable for disjoint leaves)")
	flags.BoolVar(&inputs.dynamic, "allow-dynamic-memory", false, "enable bounded dynamic memory in the built-in host")
	return command
}

func (inputs lspInputs) validate(command *cobra.Command) error {
	flags := command.Flags()
	switch {
	case flags.Changed("json"):
		return errors.New("lsp reserves stdout for the language server protocol and does not accept --json")
	case flags.Changed("api") && flags.Changed("allow-dynamic-memory"):
		return errors.New("--api and --allow-dynamic-memory are mutually exclusive")
	case inputs.dir == "" && len(inputs.manifests) == 0:
		return errors.New("lsp requires --lua-dir or --lua-leaf")
	}
	if inputs.api == "-" || inputs.dir == "-" {
		return errors.New("lsp reserves stdin for the language server protocol")
	}
	for _, paths := range [][]string{inputs.manifests, inputs.trees} {
		if slices.Contains(paths, "") || slices.Contains(paths, "-") {
			return errors.New("--lua-leaf and --tree require file paths, stdin is reserved for the language server protocol")
		}
	}
	return nil
}

func (app *cliApp) luaServer(inputs lspInputs) (*lsp.Server, error) {
	spec, err := app.loadLuaAPI(inputs.api, inputs.dynamic)
	if err != nil {
		return nil, err
	}
	profile, err := bt.BuildLuaProfile(spec)
	if err != nil {
		return nil, err
	}
	validated, err := analysis.ValidateProfile(profile)
	if err != nil {
		return nil, err
	}
	contexts, err := app.luaWorkspace(inputs, spec)
	if err != nil {
		return nil, err
	}
	return lsp.NewServer(lsp.Options{
		Name: "bt", Version: version, Commit: commit, Log: app.stderr,
		Profile: validated, DocumentContexts: contexts,
	})
}

// Workspace bounds apply before opening the declarations. The server enforces
// its own independent limits on open buffers, queued requests and diagnostics.
const maxWorkspaceFiles = 256

func (inputs lspInputs) manifestPaths() ([]string, error) {
	if len(inputs.manifests) > maxWorkspaceFiles || len(inputs.trees) > maxWorkspaceFiles {
		return nil, fmt.Errorf("lsp accepts up to %d manifests and %d trees", maxWorkspaceFiles, maxWorkspaceFiles)
	}
	paths := slices.Clone(inputs.manifests)
	if inputs.dir != "" {
		dir, err := os.Open(inputs.dir)
		if err != nil {
			return nil, err
		}
		defer func() { _ = dir.Close() }()
		for {
			entries, err := dir.ReadDir(64)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
					continue
				}
				if len(paths) >= maxWorkspaceFiles {
					return nil, fmt.Errorf("lsp accepts up to %d manifests", maxWorkspaceFiles)
				}
				paths = append(paths, filepath.Join(inputs.dir, entry.Name()))
			}
		}
	}
	if len(paths) == 0 {
		return nil, errors.New("no Lua leaf manifests found")
	}
	slices.Sort(paths)
	return paths, nil
}

// Build URI identities only from the explicitly supplied workspace. Neither
// the source file nor any path supplied by the editor is opened by bt.
func luaSourceURI(manifest, source string) (string, error) {
	path, err := filepath.Abs(filepath.Join(filepath.Dir(manifest), source))
	if err != nil {
		return "", err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String(), nil
}

func (app *cliApp) luaWorkspace(inputs lspInputs, spec bt.LuaLeafAPISpec) (map[string]analysis.DocumentContext, error) {
	paths, err := inputs.manifestPaths()
	if err != nil {
		return nil, err
	}
	trees := make(map[string][]*bt.TreeDocument)
	unmatched := make(map[string]string)
	for _, path := range inputs.trees {
		tree, err := app.loadLuaTree(path)
		if err != nil {
			return nil, err
		}
		if prior, found := unmatched[tree.Name]; found {
			return nil, fmt.Errorf("tree %q supplied by both %s and %s", tree.Name, prior, path)
		}
		unmatched[tree.Name] = path
		for _, leaf := range tree.LuaLeafTypes() {
			trees[leaf] = append(trees[leaf], tree)
		}
	}

	contexts := make(map[string]analysis.DocumentContext, len(paths))
	sources := make(map[string]string)
	types := make(map[string]string)
	for _, path := range paths {
		leaf, err := app.loadLuaManifest(path)
		if err != nil {
			return nil, err
		}
		uri, err := luaSourceURI(path, leaf.SourceName)
		if err != nil {
			return nil, err
		}
		if prior, found := sources[uri]; found {
			return nil, fmt.Errorf("ambiguous source %s in %s and %s, select one with --lua-leaf", uri, prior, path)
		}
		if prior, found := types[leaf.Type]; found {
			return nil, fmt.Errorf("duplicate leaf type %q in %s and %s", leaf.Type, prior, path)
		}
		sources[uri], types[leaf.Type] = path, path
		var selected *bt.TreeDocument
		matches := trees[leaf.Type]
		switch len(matches) {
		case 0: // A standalone leaf has no shared declarations.
		case 1:
			selected = matches[0]
			delete(unmatched, selected.Name)
		default:
			var candidates []string
			for _, match := range matches {
				candidates = append(candidates, match.Name)
			}
			slices.Sort(candidates)
			return nil, fmt.Errorf("ambiguous trees for %s (%s), select one with --tree", leaf.Type, strings.Join(candidates, ", "))
		}
		document, err := bt.BuildLuaDocumentContext(spec, leaf, selected)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		contexts[uri] = document
	}
	// Reject an unrelated --tree instead of starting with missing shared
	// declarations. Unreferenced manifests can still be edited standalone.
	if len(unmatched) > 0 {
		unused := slices.Sorted(maps.Keys(unmatched))
		return nil, fmt.Errorf("no selected Lua leaves in tree(s) %s", strings.Join(unused, ", "))
	}
	return contexts, nil
}
