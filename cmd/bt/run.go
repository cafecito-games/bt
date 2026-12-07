// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/bt/pkg/bt"
)

type traceEntry struct {
	Path   string `json:"path"`
	Label  string `json:"label,omitempty"`
	Status string `json:"status"`
}

type tickRunResult struct {
	Tick       int64                     `json:"tick"`
	Status     string                    `json:"status"`
	Trace      []traceEntry              `json:"trace"`
	Events     []bt.Event                `json:"events,omitempty"`
	Blackboard map[string]any            `json:"blackboard,omitempty"`
	NodeState  map[string]map[string]any `json:"node_state,omitempty"`
	Faults     []bt.LuaFault             `json:"faults,omitempty"`
}

type runReport struct {
	OK          bool            `json:"ok"`
	Name        string          `json:"name,omitempty"`
	Source      string          `json:"source,omitempty"`
	Ticks       []tickRunResult `json:"ticks,omitempty"`
	Metrics     bt.LuaMetrics   `json:"metrics"`
	Diagnostics []diagnostic    `json:"diagnostics,omitempty"`
}

func (app *cliApp) newRunCommand() *cobra.Command {
	var luaDir string
	var luaLeafFiles []string
	var tickCount int
	var envInline string
	var envFile string
	var blackboardInline string
	var blackboardFile string
	var allowDynamicMemory bool
	var failOnFault bool
	var maxExecUnits uint64
	var maxMemBytes uint64
	var maxHostCalls int

	command := &cobra.Command{
		Use:   "run <tree.json | ->",
		Short: "Tick a behavior tree with JSON env and blackboard inputs and inspect traces",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if tickCount <= 0 {
				return &cliError{exitCode: exitCodeUsage, message: "--ticks must be positive"}
			}
			if envInline != "" && envFile != "" {
				return &cliError{exitCode: exitCodeUsage, message: "specify at most one of --env or --env-file"}
			}
			if blackboardInline != "" && blackboardFile != "" {
				return &cliError{exitCode: exitCodeUsage, message: "specify at most one of --blackboard or --blackboard-file"}
			}

			registry, err := newCLIRegistry(allowDynamicMemory)
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			luaLeaves, err := loadLuaLeavesFromFlags(luaDir, luaLeafFiles)
			if err != nil {
				return app.reportRunFailure(err)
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
				return app.reportRunFailure(err)
			}

			envRaw, err := loadJSONFlag(envInline, envFile)
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("invalid env JSON: %v", err)}
			}
			envLua, err := jsonToLuaValue(envRaw)
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("converting env JSON: %v", err)}
			}

			bbRaw, err := loadJSONFlag(blackboardInline, blackboardFile)
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("invalid blackboard JSON: %v", err)}
			}
			blackboard := bt.NewSimpleBlackboard()
			if err := seedBlackboardFromJSON(blackboard, bbRaw); err != nil {
				return &cliError{exitCode: exitCodeUsage, message: err.Error()}
			}

			limits := bt.DefaultLuaLimits()
			if maxExecUnits > 0 {
				limits.MaxExecutionUnitsPerCall = maxExecUnits
			}
			if maxMemBytes > 0 {
				limits.MaxMemoryBytesPerCall = maxMemBytes
			}
			if maxHostCalls > 0 {
				limits.MaxHostCallsPerCall = maxHostCalls
			}
			luaRuntime, err := bt.NewLuaRuntime(limits)
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: err.Error()}
			}

			name := treeSet.Names()[0]
			labels, _ := treeSet.Labels(name)
			labelByPath := make(map[string]string, len(labels))
			for _, label := range labels {
				labelByPath[label.Path] = label.Label
			}

			var currentTrace []traceEntry
			root, err := treeSet.BuildTraced(name, bt.Empty{}, func(nodePath string, status bt.Status, _ *bt.Tick[bt.Empty, *cliEnv]) {
				currentTrace = append(currentTrace, traceEntry{
					Path:   nodePath,
					Label:  labelByPath[nodePath],
					Status: status.String(),
				})
			})
			if err != nil {
				return app.reportRunFailure(err)
			}

			tickResults := make([]tickRunResult, 0, tickCount)
			hadFault := false
			for tickIndex := 1; tickIndex <= tickCount; tickIndex++ {
				currentTrace = nil
				luaRuntime.ResetFaults()
				env := &cliEnv{input: envLua}
				tick := bt.Tick[bt.Empty, *cliEnv]{
					Number:     int64(tickIndex),
					Blackboard: blackboard,
					Env:        env,
					Lua:        luaRuntime,
				}
				status := root.Tick(&tick)
				faults := luaRuntime.Faults()
				if len(faults) > 0 {
					hadFault = true
				}
				tickResults = append(tickResults, tickRunResult{
					Tick:       int64(tickIndex),
					Status:     status.String(),
					Trace:      currentTrace,
					Events:     env.events,
					Blackboard: memorySnapshotToJSON(blackboard.SharedSnapshot()),
					NodeState:  nodeStateSnapshotToJSON(blackboard.NodeStateSnapshot()),
					Faults:     faults,
				})
			}

			ok := !failOnFault || !hadFault
			report := runReport{
				OK:      ok,
				Name:    name,
				Source:  source,
				Ticks:   tickResults,
				Metrics: luaRuntime.Metrics(),
			}
			if app.jsonOutput {
				if err := app.writeJSON(report); err != nil {
					return err
				}
			} else {
				for _, entry := range tickResults {
					_, _ = fmt.Fprintf(app.stdout, "tick %d: %s (events=%d, faults=%d)\n", entry.Tick, entry.Status, len(entry.Events), len(entry.Faults))
					for _, fault := range entry.Faults {
						_, _ = fmt.Fprintf(app.stdout, "  fault [%s] %s (%s): %s\n", fault.Reason, fault.LeafType, fault.NodePath, fault.Detail)
					}
				}
			}
			if !ok {
				return &cliError{exitCode: exitCodeFailure, message: "lua fault encountered", reported: true}
			}
			return nil
		},
	}

	command.Flags().StringVar(&luaDir, "lua-dir", "", "directory containing Lua leaf JSON manifests and .lua sources")
	command.Flags().StringArrayVar(&luaLeafFiles, "lua-leaf", nil, "path to a standalone Lua leaf JSON manifest (repeatable)")
	command.Flags().IntVar(&tickCount, "ticks", 1, "number of simulation ticks to execute")
	command.Flags().StringVar(&envInline, "env", "", "JSON object exposed as read-only ctx.env")
	command.Flags().StringVar(&envFile, "env-file", "", "path to a JSON object file exposed as read-only ctx.env")
	command.Flags().StringVar(&blackboardInline, "blackboard", "", "initial shared blackboard JSON object")
	command.Flags().StringVar(&blackboardFile, "blackboard-file", "", "path to initial shared blackboard JSON object file")
	command.Flags().BoolVar(&allowDynamicMemory, "allow-dynamic-memory", false, "enable bounded dynamic memory keys in Lua leaves")
	command.Flags().BoolVar(&failOnFault, "fail-on-fault", false, "exit with code 1 if any Lua leaf faults")
	command.Flags().Uint64Var(&maxExecUnits, "max-execution-units", 0, "override per-call Lua execution unit limit")
	command.Flags().Uint64Var(&maxMemBytes, "max-memory-bytes", 0, "override per-call Lua memory byte limit")
	command.Flags().IntVar(&maxHostCalls, "max-host-calls", 0, "override per-call Lua host call limit")
	return command
}

func loadJSONFlag(inlineValue, filePath string) (map[string]any, error) {
	if inlineValue != "" {
		return decodeJSONObject([]byte(inlineValue))
	}
	if filePath != "" {
		data, err := os.ReadFile(filePath)
		if err != nil {
			return nil, err
		}
		return decodeJSONObject(data)
	}
	return map[string]any{}, nil
}

func (app *cliApp) reportRunFailure(err error) error {
	diag := classifyDiagnostic(err)
	if app.jsonOutput {
		_ = app.writeJSON(runReport{
			OK:          false,
			Diagnostics: []diagnostic{diag},
		})
	} else {
		_, _ = fmt.Fprintln(app.stderr, diag.Message)
	}
	return &cliError{exitCode: exitCodeFailure, message: diag.Message, reported: true}
}
