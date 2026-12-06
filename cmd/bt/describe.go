// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/bt/pkg/bt"
)

type describeCommandDoc struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
}

type describeReport struct {
	OK       bool                 `json:"ok"`
	API      bt.LuaLeafAPISpec    `json:"api"`
	Commands []describeCommandDoc `json:"commands"`
}

func (app *cliApp) newDescribeCommand() *cobra.Command {
	var allowDynamicMemory bool

	command := &cobra.Command{
		Use:   "describe",
		Short: "Describe the tree schema, built-in nodes, memory types, Lua API, and resource limits",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			registry, err := newCLIRegistry(allowDynamicMemory)
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			spec, err := registry.LuaLeafAPIMetadata()
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			report := describeReport{
				OK:  true,
				API: spec,
				Commands: []describeCommandDoc{
					{Name: "describe", Summary: "Inspect schema version, built-in nodes, memory types, Lua API, and quota limits."},
					{Name: "check", Summary: "Strictly validate behavior tree JSON documents and compile/probe Lua leaf descriptors."},
					{Name: "render", Summary: "Render a deterministic tree outline and declared branch labels."},
					{Name: "run", Summary: "Execute one or more ticks of a tree with JSON env/blackboard inputs and capture traces, events, and Lua usage."},
					{Name: "test", Summary: "Run declarative multi-tick scenario fixtures against a tree and Lua leaves."},
				},
			}
			if app.jsonOutput {
				return app.writeJSON(report)
			}
			_, _ = fmt.Fprintf(app.stdout, "Tree schema version: %d\n", spec.TreeSchemaVersion)
			_, _ = fmt.Fprintf(app.stdout, "Lua leaf API version: %d (%s)\n", spec.APIVersion, spec.LeafTypePattern)
			_, _ = fmt.Fprintf(app.stdout, "Memory policy: %s\n", spec.MemoryPolicy)
			_, _ = fmt.Fprintln(app.stdout, "Built-in nodes:")
			for _, node := range spec.Nodes {
				_, _ = fmt.Fprintf(app.stdout, "  - %s (%s)\n", node.Type, node.Shape)
			}
			_, _ = fmt.Fprintf(
				app.stdout,
				"Default Lua limits: source=%dB, exec=%d/call (%d/tick), mem=%dB/call (%dB/tick), host_calls=%d/call\n",
				spec.Limits.MaxSourceBytes,
				spec.Limits.MaxExecutionUnitsPerCall,
				spec.Limits.TickExecutionUnitBudget,
				spec.Limits.MaxMemoryBytesPerCall,
				spec.Limits.TickMemoryByteBudget,
				spec.Limits.MaxHostCallsPerInvocation,
			)
			return nil
		},
	}
	command.Flags().BoolVar(&allowDynamicMemory, "allow-dynamic-memory", false, "report bounded_dynamic memory policy instead of strict")
	return command
}
