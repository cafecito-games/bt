// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/bt/pkg/bt"
)

type testCaseFile struct {
	Cases []testCaseSpec `json:"cases"`
}

type testCaseSpec struct {
	Name               string         `json:"name"`
	InitialBlackboard  map[string]any `json:"initial_blackboard,omitempty"`
	AllowDynamicMemory bool           `json:"allow_dynamic_memory,omitempty"`
	Limits             *bt.LuaLimits  `json:"limits,omitempty"`
	Ticks              []testTickSpec `json:"ticks"`
}

type testTickSpec struct {
	Env                map[string]any    `json:"env,omitempty"`
	ExpectStatus       string            `json:"expect_status"`
	ExpectActiveLabels []string          `json:"expect_active_labels,omitempty"`
	ExpectActivePaths  []string          `json:"expect_active_paths,omitempty"`
	ExpectEvents       []emittedEvent    `json:"expect_events,omitempty"`
	ExpectBlackboard   map[string]any    `json:"expect_blackboard,omitempty"`
	ExpectFaultReasons []string          `json:"expect_fault_reasons,omitempty"`
	ExpectNodeState    map[string]any    `json:"expect_node_state,omitempty"`
	ExpectNoFaults     bool              `json:"expect_no_faults,omitempty"`
	Comments           map[string]string `json:"-"`
}

type testCaseResult struct {
	Name        string          `json:"name"`
	OK          bool            `json:"ok"`
	Metrics     bt.LuaMetrics   `json:"metrics"`
	Ticks       []tickRunResult `json:"ticks,omitempty"`
	Diagnostics []diagnostic    `json:"diagnostics,omitempty"`
}

type testReport struct {
	OK          bool             `json:"ok"`
	Tree        string           `json:"tree,omitempty"`
	Passed      int              `json:"passed"`
	Failed      int              `json:"failed"`
	Cases       []testCaseResult `json:"cases,omitempty"`
	Diagnostics []diagnostic     `json:"diagnostics,omitempty"`
}

func (app *cliApp) newTestCommand() *cobra.Command {
	var luaDir string
	var luaLeafFiles []string
	var casesPath string

	command := &cobra.Command{
		Use:   "test <tree.json | ->",
		Short: "Run declarative multi-tick scenario fixtures against a behavior tree",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if casesPath == "" {
				return &cliError{exitCode: exitCodeUsage, message: "--cases is required"}
			}
			if args[0] == "-" && casesPath == "-" {
				return &cliError{exitCode: exitCodeUsage, message: "cannot read both tree and --cases from stdin"}
			}
			luaLeaves, err := loadLuaLeavesFromFlags(luaDir, luaLeafFiles)
			if err != nil {
				return app.reportTestFailure(err)
			}
			treeData, treeSource, err := app.readInputBytes(args[0])
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: err.Error()}
			}
			casesData, err := app.readCasesBytes(casesPath)
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: err.Error()}
			}
			suite, err := decodeTestCaseFile(casesData)
			if err != nil {
				return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("invalid cases JSON: %v", err)}
			}

			report := testReport{OK: true}
			seenNames := make(map[string]struct{}, len(suite.Cases))
			for index, testCase := range suite.Cases {
				if testCase.Name == "" {
					return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("case[%d] must have a non-empty name", index)}
				}
				if _, dup := seenNames[testCase.Name]; dup {
					return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("duplicate test case name %q", testCase.Name)}
				}
				seenNames[testCase.Name] = struct{}{}
				if len(testCase.Ticks) == 0 {
					return &cliError{exitCode: exitCodeUsage, message: fmt.Sprintf("case %q must declare at least one tick", testCase.Name)}
				}

				caseResult, treeName, compileErr := runSingleTestCase(treeData, treeSource, luaLeaves, testCase)
				if compileErr != nil {
					return app.reportTestFailure(compileErr)
				}
				if report.Tree == "" {
					report.Tree = treeName
				}
				if caseResult.OK {
					report.Passed++
				} else {
					report.Failed++
					report.OK = false
				}
				report.Cases = append(report.Cases, caseResult)
			}

			if app.jsonOutput {
				if err := app.writeJSON(report); err != nil {
					return err
				}
			} else {
				for _, entry := range report.Cases {
					status := "PASS"
					if !entry.OK {
						status = "FAIL"
					}
					_, _ = fmt.Fprintf(app.stdout, "%s %s\n", status, entry.Name)
					for _, diag := range entry.Diagnostics {
						_, _ = fmt.Fprintf(app.stdout, "  - [%s] %s\n", diag.Code, diag.Message)
					}
				}
				_, _ = fmt.Fprintf(app.stdout, "summary: %d passed, %d failed\n", report.Passed, report.Failed)
			}

			if !report.OK {
				return &cliError{exitCode: exitCodeFailure, message: "one or more test cases failed", reported: true}
			}
			return nil
		},
	}

	command.Flags().StringVar(&luaDir, "lua-dir", "", "directory containing Lua leaf JSON manifests and .lua sources")
	command.Flags().StringArrayVar(&luaLeafFiles, "lua-leaf", nil, "path to a standalone Lua leaf JSON manifest (repeatable)")
	command.Flags().StringVar(&casesPath, "cases", "", "path to scenario test fixture JSON file (or - for stdin)")
	return command
}

func (app *cliApp) readCasesBytes(casesPath string) ([]byte, error) {
	if casesPath == "-" {
		return io.ReadAll(app.stdin)
	}
	return os.ReadFile(casesPath)
}

func decodeTestCaseFile(data []byte) (*testCaseFile, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var suite testCaseFile
	if err := decoder.Decode(&suite); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after cases JSON")
	}
	if len(suite.Cases) == 0 {
		return nil, errors.New("cases array must not be empty")
	}
	return &suite, nil
}

func runSingleTestCase(
	treeData []byte,
	treeSource string,
	luaLeaves []bt.LuaLeafDescriptor,
	testCase testCaseSpec,
) (testCaseResult, string, error) {
	registry, err := newCLIRegistry(testCase.AllowDynamicMemory)
	if err != nil {
		return testCaseResult{}, "", err
	}
	treeSet, err := registry.CompileTreeSet(
		map[string][]byte{treeSource: treeData},
		bt.CompileOptions{LuaLeaves: luaLeaves},
	)
	if err != nil {
		return testCaseResult{}, "", err
	}
	treeName := treeSet.Names()[0]

	limits := bt.DefaultLuaLimits()
	if testCase.Limits != nil {
		if testCase.Limits.MaxSourceBytes > 0 {
			limits.MaxSourceBytes = testCase.Limits.MaxSourceBytes
		}
		if testCase.Limits.MaxExecutionUnitsPerCall > 0 {
			limits.MaxExecutionUnitsPerCall = testCase.Limits.MaxExecutionUnitsPerCall
		}
		if testCase.Limits.MaxMemoryBytesPerCall > 0 {
			limits.MaxMemoryBytesPerCall = testCase.Limits.MaxMemoryBytesPerCall
		}
		if testCase.Limits.MaxHostCallsPerCall > 0 {
			limits.MaxHostCallsPerCall = testCase.Limits.MaxHostCallsPerCall
		}
		if testCase.Limits.TickExecutionUnitBudget > 0 {
			limits.TickExecutionUnitBudget = testCase.Limits.TickExecutionUnitBudget
		}
		if testCase.Limits.TickMemoryByteBudget > 0 {
			limits.TickMemoryByteBudget = testCase.Limits.TickMemoryByteBudget
		}
	}
	luaRuntime, err := bt.NewLuaRuntime(limits)
	if err != nil {
		return testCaseResult{}, "", err
	}

	blackboard := bt.NewSimpleBlackboard()
	if len(testCase.InitialBlackboard) > 0 {
		if seedErr := seedBlackboardFromJSON(blackboard, testCase.InitialBlackboard); seedErr != nil {
			return testCaseResult{
				Name:        testCase.Name,
				OK:          false,
				Diagnostics: []diagnostic{{Code: "invalid_fixture", Message: seedErr.Error()}},
			}, treeName, nil
		}
	}

	labels, _ := treeSet.Labels(treeName)
	labelByPath := make(map[string]string, len(labels))
	for _, label := range labels {
		labelByPath[label.Path] = label.Label
	}

	var currentTrace []traceEntry
	root, err := treeSet.BuildTraced(treeName, bt.Empty{}, func(nodePath string, status bt.Status, _ *bt.Tick[bt.Empty, *cliEnv]) {
		currentTrace = append(currentTrace, traceEntry{
			Path:   nodePath,
			Label:  labelByPath[nodePath],
			Status: status.String(),
		})
	})
	if err != nil {
		return testCaseResult{}, "", err
	}

	result := testCaseResult{
		Name:  testCase.Name,
		OK:    true,
		Ticks: make([]tickRunResult, 0, len(testCase.Ticks)),
	}

	for index, tickSpec := range testCase.Ticks {
		tickNum := int64(index + 1)
		envLua, convErr := jsonToLuaValue(tickSpec.Env)
		if convErr != nil {
			result.OK = false
			result.Diagnostics = append(result.Diagnostics, diagnostic{
				Code:    "invalid_fixture",
				Path:    fmt.Sprintf("ticks[%d].env", index),
				Message: convErr.Error(),
			})
			break
		}

		currentTrace = nil
		luaRuntime.ResetFaults()
		env := &cliEnv{input: envLua}
		tick := bt.Tick[bt.Empty, *cliEnv]{
			Number:     tickNum,
			Blackboard: blackboard,
			Env:        env,
			Lua:        luaRuntime,
		}
		status := root.Tick(&tick)
		faults := luaRuntime.Faults()
		bbSnapshot := memorySnapshotToJSON(blackboard.SharedSnapshot())
		nodeStateSnapshot := nodeStateSnapshotToJSON(blackboard.NodeStateSnapshot())

		result.Ticks = append(result.Ticks, tickRunResult{
			Tick:       tickNum,
			Status:     status.String(),
			Trace:      currentTrace,
			Events:     env.events,
			Blackboard: bbSnapshot,
			NodeState:  nodeStateSnapshot,
			Faults:     faults,
		})

		tickPath := fmt.Sprintf("ticks[%d]", index)
		if tickSpec.ExpectStatus != "" && status.String() != tickSpec.ExpectStatus {
			result.OK = false
			result.Diagnostics = append(result.Diagnostics, diagnostic{
				Code:    "status_mismatch",
				Path:    tickPath,
				Message: fmt.Sprintf("expected status %q, got %q", tickSpec.ExpectStatus, status.String()),
			})
		}

		if len(tickSpec.ExpectActiveLabels) > 0 {
			activeLabels := make(map[string]struct{}, len(currentTrace))
			for _, entry := range currentTrace {
				if entry.Label != "" {
					activeLabels[entry.Label] = struct{}{}
				}
			}
			for _, expectedLabel := range tickSpec.ExpectActiveLabels {
				if _, seen := activeLabels[expectedLabel]; !seen {
					result.OK = false
					result.Diagnostics = append(result.Diagnostics, diagnostic{
						Code:    "missing_active_label",
						Path:    tickPath,
						Message: fmt.Sprintf("expected labeled node %q to be active in tick %d", expectedLabel, tickNum),
					})
				}
			}
		}

		if len(tickSpec.ExpectActivePaths) > 0 {
			activePaths := make(map[string]struct{}, len(currentTrace))
			for _, entry := range currentTrace {
				activePaths[entry.Path] = struct{}{}
			}
			for _, expectedPath := range tickSpec.ExpectActivePaths {
				if _, seen := activePaths[expectedPath]; !seen {
					result.OK = false
					result.Diagnostics = append(result.Diagnostics, diagnostic{
						Code:    "missing_active_path",
						Path:    tickPath,
						Message: fmt.Sprintf("expected node path %q to be active in tick %d", expectedPath, tickNum),
					})
				}
			}
		}

		if tickSpec.ExpectEvents != nil {
			if !eventsEqual(tickSpec.ExpectEvents, env.events) {
				result.OK = false
				result.Diagnostics = append(result.Diagnostics, diagnostic{
					Code:    "events_mismatch",
					Path:    tickPath,
					Message: fmt.Sprintf("expected events %v, got %v", tickSpec.ExpectEvents, env.events),
				})
			}
		}

		if len(tickSpec.ExpectBlackboard) > 0 {
			for key, expectedRaw := range tickSpec.ExpectBlackboard {
				actual, present := bbSnapshot[key]
				if expectedRaw == nil {
					if present {
						result.OK = false
						result.Diagnostics = append(result.Diagnostics, diagnostic{
							Code:    "blackboard_mismatch",
							Path:    tickPath + ".blackboard." + key,
							Message: fmt.Sprintf("expected blackboard key %q to be absent, got %v", key, actual),
						})
					}
					continue
				}
				if !present || !jsonValuesEqual(expectedRaw, actual) {
					result.OK = false
					result.Diagnostics = append(result.Diagnostics, diagnostic{
						Code:    "blackboard_mismatch",
						Path:    tickPath + ".blackboard." + key,
						Message: fmt.Sprintf("expected blackboard[%q] = %v, got %v (present=%t)", key, expectedRaw, actual, present),
					})
				}
			}
		}

		if tickSpec.ExpectNoFaults && len(faults) > 0 {
			result.OK = false
			result.Diagnostics = append(result.Diagnostics, diagnostic{
				Code:    "unexpected_fault",
				Path:    tickPath,
				Message: fmt.Sprintf("expected no Lua faults, got %d (%s)", len(faults), faults[0].Reason),
			})
		}

		if len(tickSpec.ExpectFaultReasons) > 0 {
			actualReasons := make([]string, len(faults))
			for faultIndex, fault := range faults {
				actualReasons[faultIndex] = string(fault.Reason)
			}
			if !slices.Equal(tickSpec.ExpectFaultReasons, actualReasons) {
				result.OK = false
				result.Diagnostics = append(result.Diagnostics, diagnostic{
					Code:    "fault_mismatch",
					Path:    tickPath,
					Message: fmt.Sprintf("expected fault reasons %v, got %v", tickSpec.ExpectFaultReasons, actualReasons),
				})
			}
		}
	}

	result.Metrics = luaRuntime.Metrics()
	return result, treeName, nil
}

func eventsEqual(expected, actual []emittedEvent) bool {
	if len(expected) != len(actual) {
		return false
	}
	for index := range expected {
		if expected[index].Name != actual[index].Name {
			return false
		}
		if !jsonValuesEqual(expected[index].Payload, actual[index].Payload) {
			return false
		}
	}
	return true
}

func jsonValuesEqual(expected, actual any) bool {
	expectedNorm := normalizeJSONNumber(expected)
	actualNorm := normalizeJSONNumber(actual)
	return reflect.DeepEqual(expectedNorm, actualNorm)
}

func normalizeJSONNumber(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if parsedInt, err := typed.Int64(); err == nil {
			return parsedInt
		}
		if parsedFloat, err := typed.Float64(); err == nil {
			return parsedFloat
		}
		return typed.String()
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	case int64:
		return typed
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = normalizeJSONNumber(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = normalizeJSONNumber(item)
		}
		return out
	default:
		return value
	}
}

func (app *cliApp) reportTestFailure(err error) error {
	diag := classifyDiagnostic(err)
	if app.jsonOutput {
		_ = app.writeJSON(testReport{
			OK:          false,
			Diagnostics: []diagnostic{diag},
		})
	} else {
		_, _ = fmt.Fprintln(app.stderr, diag.Message)
	}
	return &cliError{exitCode: exitCodeFailure, message: diag.Message, reported: true}
}
