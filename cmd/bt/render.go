// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/bt/pkg/bt"
)

type renderReport struct {
	OK          bool             `json:"ok"`
	Name        string           `json:"name,omitempty"`
	Source      string           `json:"source,omitempty"`
	Outline     []bt.OutlineNode `json:"outline,omitempty"`
	Labels      []bt.LabeledNode `json:"labels,omitempty"`
	Diagnostics []diagnostic     `json:"diagnostics,omitempty"`
}

func (app *cliApp) newRenderCommand() *cobra.Command {
	var luaDir string
	var luaLeafFiles []string

	command := &cobra.Command{
		Use:   "render <tree.json | ->",
		Short: "Compile and render a deterministic tree outline and branch labels",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			registry, err := newCLIRegistry(false)
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			luaLeaves, err := loadLuaLeavesFromFlags(luaDir, luaLeafFiles)
			if err != nil {
				return app.reportRenderFailure(err)
			}
			data, source, err := app.readInputBytes(args[0])
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: err.Error()}
			}
			treeSet, err := registry.CompileTreeSet(
				map[string][]byte{source: data},
				bt.CompileOptions{LuaLeaves: luaLeaves},
			)
			if err != nil {
				return app.reportRenderFailure(err)
			}
			name := treeSet.Names()[0]
			noopHook := func(string, bt.Status, *bt.Tick[bt.Empty, *cliEnv]) {}
			root, err := treeSet.BuildTraced(name, bt.Empty{}, noopHook)
			if err != nil {
				return app.reportRenderFailure(err)
			}
			labels, _ := treeSet.Labels(name)
			if app.jsonOutput {
				return app.writeJSON(renderReport{
					OK:      true,
					Name:    name,
					Source:  source,
					Outline: bt.TreeOutline(root),
					Labels:  labels,
				})
			}
			_, _ = fmt.Fprint(app.stdout, bt.RenderTree(root))
			return nil
		},
	}

	command.Flags().StringVar(&luaDir, "lua-dir", "", "directory containing Lua leaf JSON manifests and .lua sources")
	command.Flags().StringArrayVar(&luaLeafFiles, "lua-leaf", nil, "path to a standalone Lua leaf JSON manifest (repeatable)")
	return command
}

func (app *cliApp) reportRenderFailure(err error) error {
	diag := classifyDiagnostic(err)
	if app.jsonOutput {
		_ = app.writeJSON(renderReport{
			OK:          false,
			Diagnostics: []diagnostic{diag},
		})
	} else {
		_, _ = fmt.Fprintln(app.stderr, diag.Message)
	}
	return &cliError{exitCode: exitCodeFailure, message: diag.Message, reported: true}
}
