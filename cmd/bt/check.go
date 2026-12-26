// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/cafecito-games/luascript/pkg/analysis"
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
	var analyzeLua bool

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

			// Keep the familiar short labels where possible. When two paths
			// share a basename, disambiguate both regardless of input order.
			var basenames map[string]int
			if analyzeLua {
				args = slices.Clone(args)
				slices.Sort(args)
				basenames = make(map[string]int, len(args))
				for i, path := range args {
					if i > 0 && path == args[i-1] {
						return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("duplicate tree input %q", path)}
					}
					basenames[filepath.Base(path)]++
				}
			}
			documents := make(map[string][]byte, len(args))
			for _, filePath := range args {
				data, source, readErr := app.readInputBytes(filePath)
				if readErr != nil {
					return &cliError{exitCode: exitCodeUsage, message: readErr.Error()}
				}
				if analyzeLua {
					if filePath != "-" && basenames[source] > 1 {
						source = filePath
					}
					if _, exists := documents[source]; exists {
						return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("duplicate tree source %q", source)}
					}
				} else if _, exists := documents[source]; exists {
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
			leaves := treeSet.LuaLeafDescriptors()
			for _, leaf := range leaves {
				report.LuaLeaves = append(report.LuaLeaves, checkedLuaLeafSummary{
					Type:      leaf.Type,
					Source:    leaf.SourceName,
					Params:    leaf.Params,
					StateKeys: leaf.StateKeys,
				})
			}

			if analyzeLua {
				profile, err := registry.LuaProfile()
				if err != nil {
					return app.reportCheckFailure(err)
				}
				validated, err := analysis.ValidateProfile(profile)
				if err != nil {
					return app.reportCheckFailure(err)
				}
				for _, leaf := range leaves {
					report.analyzeLeaf(treeSet, validated, leaf)
				}
			}
			if app.jsonOutput {
				if err := app.writeJSON(report); err != nil {
					return err
				}
			} else {
				for _, finding := range report.Diagnostics {
					app.writeLuaFinding(finding)
				}
			}
			if !report.OK {
				return &cliError{exitCode: exitCodeFailure, reported: true}
			}
			if !app.jsonOutput {
				_, _ = fmt.Fprintf(app.stdout, "ok: %d tree(s), %d lua leaf(s) validated\n", len(report.Trees), len(report.LuaLeaves))
			}
			return nil
		},
	}

	command.Flags().BoolVar(&analyzeLua, "analyze-lua", false, "analyze Lua source against the CLI host API and each applicable tree after validation")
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
		if diag.Range != nil {
			_, _ = fmt.Fprintf(app.stderr, "%s: ", diag.location())
		}
		_, _ = fmt.Fprintln(app.stderr, diag.Message)
	}
	return &cliError{exitCode: exitCodeFailure, message: diag.Message, reported: true}
}

// analyzeLeaf runs once per distinct tree using a leaf, or once with no tree
// for standalone leaves. Both descriptors and tree names arrive in sorted order.
func (report *checkReport) analyzeLeaf(set *bt.TreeSet[bt.Empty, *cliEnv, bt.Empty], profile *analysis.ValidatedProfile, leaf bt.LuaLeafDescriptor) {
	trees := set.LuaLeafTrees(leaf.Type)
	if len(trees) == 0 {
		trees = []string{""}
	}
	for _, tree := range trees {
		document, err := set.LuaDocumentContext(leaf.Type, tree)
		var result bt.LuaAnalysis
		if err == nil {
			result, err = bt.AnalyzeLua(profile, document, leaf.Source, analysis.DiagnoseOptions{})
		}
		if err != nil {
			report.OK = false
			report.Diagnostics = append(report.Diagnostics, diagnostic{
				Code: "lua_analysis", Source: leaf.SourceName, LeafType: leaf.Type, Tree: tree,
				Severity: analysis.SeverityError, Message: err.Error(),
			})
			continue
		}
		report.OK = report.OK && result.OK
		for _, finding := range result.Diagnostics {
			report.Diagnostics = append(report.Diagnostics, diagnostic{
				Code: string(finding.Code), Source: leaf.SourceName, LeafType: leaf.Type, Tree: tree,
				Analyzer: finding.Source, Severity: finding.Severity, Range: &finding.Range,
				Message: finding.Message, Data: finding.Data,
			})
		}
	}
}

// location renders the source as file:line:column, counting from one, or as the
// bare file name when the finding has no range.
func (finding diagnostic) location() string {
	if finding.Range == nil {
		return finding.Source
	}
	start := finding.Range.Start
	return fmt.Sprintf("%s:%d:%d", finding.Source, start.Line+1, start.Character+1)
}

func (app *cliApp) writeLuaFinding(finding diagnostic) {
	selection := "standalone"
	if finding.Tree != "" {
		selection = "tree " + finding.Tree
	}
	_, _ = fmt.Fprintf(app.stderr, "%s: %s [%s] %s (%s, %s)\n", finding.location(), finding.Severity, finding.Code, finding.Message, finding.LeafType, selection)
}
