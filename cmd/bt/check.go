// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/bt/pkg/bt"
)

type checkedTreeSummary struct {
	Name                 string                    `json:"name"`
	Source               string                    `json:"source"`
	Labels               []bt.LabeledNode          `json:"labels,omitempty"`
	SharedBlackboardKeys []bt.MemoryKeyDeclaration `json:"shared_blackboard_keys,omitempty"`
}

type checkedLuaLeafSummary struct {
	Type      string                      `json:"type"`
	Source    string                      `json:"source"`
	Params    []bt.LuaLeafParamDescriptor `json:"params,omitempty"`
	StateKeys []bt.MemoryKeyDeclaration   `json:"state_keys,omitempty"`
}

type checkReport struct {
	OK          bool                    `json:"ok"`
	Trees       []checkedTreeSummary    `json:"trees,omitempty"`
	LuaLeaves   []checkedLuaLeafSummary `json:"lua_leaves,omitempty"`
	Diagnostics []diagnostic            `json:"diagnostics,omitempty"`
}

func (app *cliApp) newCheckCommand() *cobra.Command {
	var luaDir string
	var luaLeafFiles []string
	var maxNodes int
	var maxDepth int
	var allowDynamicMemory bool

	command := &cobra.Command{
		Use:   "check [tree.json | - ...]",
		Short: "Strictly validate behavior tree JSON documents and Lua leaf descriptors",
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 && luaDir == "" && len(luaLeafFiles) == 0 {
				return &cliError{
					exitCode: exitCodeUsage,
					message:  "check requires at least one tree file, --lua-dir, or --lua-leaf",
				}
			}
			registry, err := newCLIRegistry(allowDynamicMemory)
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			luaLeaves, err := loadLuaLeavesFromFlags(luaDir, luaLeafFiles)
			if err != nil {
				return app.reportCheckFailure(err)
			}

			documents := make(map[string][]byte, len(args))
			for _, filePath := range args {
				data, source, readErr := app.readInputBytes(filePath)
				if readErr != nil {
					return &cliError{exitCode: exitCodeUsage, message: readErr.Error()}
				}
				if _, exists := documents[source]; exists {
					source = filePath
				}
				documents[source] = data
			}

			treeSet, err := registry.CompileTreeSet(documents, bt.CompileOptions{
				LuaLeaves: luaLeaves,
				Limits: bt.TreeCompileLimits{
					MaxNodes: maxNodes,
					MaxDepth: maxDepth,
				},
			})
			if err != nil {
				return app.reportCheckFailure(err)
			}

			// Verify every tree can be instantiated cleanly as well.
			report := checkReport{OK: true}
			for _, name := range treeSet.Names() {
				if _, buildErr := treeSet.Build(name, bt.Empty{}); buildErr != nil {
					return app.reportCheckFailure(buildErr)
				}
				source, _ := treeSet.Source(name)
				labels, _ := treeSet.Labels(name)
				sharedKeys, _ := treeSet.SharedBlackboardKeys(name)
				report.Trees = append(report.Trees, checkedTreeSummary{
					Name:                 name,
					Source:               source,
					Labels:               labels,
					SharedBlackboardKeys: sharedKeys,
				})
			}
			for _, leaf := range treeSet.LuaLeafDescriptors() {
				report.LuaLeaves = append(report.LuaLeaves, checkedLuaLeafSummary{
					Type:      leaf.Type,
					Source:    leaf.SourceName,
					Params:    leaf.Params,
					StateKeys: leaf.StateKeys,
				})
			}

			if app.jsonOutput {
				return app.writeJSON(report)
			}
			_, _ = fmt.Fprintf(app.stdout, "ok: %d tree(s), %d lua leaf(s) validated\n", len(report.Trees), len(report.LuaLeaves))
			return nil
		},
	}

	command.Flags().StringVar(&luaDir, "lua-dir", "", "directory containing Lua leaf JSON manifests and .lua sources")
	command.Flags().StringArrayVar(&luaLeafFiles, "lua-leaf", nil, "path to a standalone Lua leaf JSON manifest (repeatable)")
	command.Flags().IntVar(&maxNodes, "max-nodes", 0, "maximum allowed nodes per tree (0 disables limit)")
	command.Flags().IntVar(&maxDepth, "max-depth", 0, "maximum allowed nesting depth per tree (0 disables limit)")
	command.Flags().BoolVar(&allowDynamicMemory, "allow-dynamic-memory", false, "enable bounded dynamic memory keys in Lua leaves")
	return command
}

func (app *cliApp) reportCheckFailure(err error) error {
	diag := classifyDiagnostic(err)
	if app.jsonOutput {
		_ = app.writeJSON(checkReport{
			OK:          false,
			Diagnostics: []diagnostic{diag},
		})
	} else {
		_, _ = fmt.Fprintln(app.stderr, diag.Message)
	}
	return &cliError{exitCode: exitCodeFailure, message: diag.Message, reported: true}
}
