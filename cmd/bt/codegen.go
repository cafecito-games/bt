// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/bt/cmd/bt/internal/codegen"
)

type codegenReport struct {
	OK      bool   `json:"ok"`
	Package string `json:"package"`
	Output  string `json:"output,omitempty"`
	Groups  int    `json:"groups"`
	Members int    `json:"members"`
	Records int    `json:"records"`
	Enums   int    `json:"enums"`
}

func (app *cliApp) newCodegenCommand() *cobra.Command {
	var outputPath string
	var requireDocs bool

	command := &cobra.Command{
		Use:   "codegen <package-dir>",
		Short: "Generate Lua bridge registration from marked Go host surface groups",
		Long: "Derive the Lua leaf context surface from ordinary Go declarations and write the " +
			"bridge registration for it. A host struct embedding bt.FieldGroup, bt.QueryGroup, or " +
			"bt.ActionGroup opts its exported methods in; names, types, and documentation come from " +
			"the signatures and doc comments.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			packageDir := args[0]
			ignorePath := ""
			if outputPath != "" {
				ignorePath = outputPath
				if !filepath.IsAbs(ignorePath) {
					ignorePath = filepath.Join(packageDir, ignorePath)
				}
			}
			surface, err := codegen.Analyze(packageDir, ignorePath, requireDocs)
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			rendered, err := codegen.Emit(surface)
			if err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}

			members := 0
			for _, group := range surface.Groups {
				members += len(group.Members)
			}
			report := codegenReport{
				OK:      true,
				Package: surface.PackageName,
				Groups:  len(surface.Groups),
				Members: members,
				Records: len(surface.Records),
				Enums:   len(surface.Enums),
			}

			if outputPath == "" {
				_, _ = app.stdout.Write(rendered)
				return nil
			}
			resolved := outputPath
			if !filepath.IsAbs(resolved) {
				resolved = filepath.Join(packageDir, outputPath)
			}
			if err := os.WriteFile(resolved, rendered, 0o600); err != nil {
				return &cliError{exitCode: exitCodeFailure, message: err.Error()}
			}
			report.Output = resolved

			if app.jsonOutput {
				return app.writeJSON(report)
			}
			_, _ = fmt.Fprintf(app.stdout, "ok: wrote %s (%d group(s), %d member(s), %d record(s), %d enum(s))\n",
				resolved, report.Groups, report.Members, report.Records, report.Enums)
			return nil
		},
	}
	command.Flags().StringVarP(&outputPath, "out", "o", "", "write generated Go to this path (default stdout)")
	command.Flags().BoolVar(&requireDocs, "require-docs", true, "fail when an exposed member has no doc comment")
	return command
}
