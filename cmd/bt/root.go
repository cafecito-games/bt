// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

const (
	exitCodeOK      = 0
	exitCodeFailure = 1
	exitCodeUsage   = 2
)

type cliError struct {
	exitCode int
	message  string
	reported bool
}

func (err *cliError) Error() string {
	return err.message
}

type cliApp struct {
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	jsonOutput bool
}

func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	app := &cliApp{
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}
	root := app.newRootCommand()
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)

	command, err := root.ExecuteC()
	if command != nil && command.Name() == "lsp" {
		app.jsonOutput = false
	}
	if err == nil {
		return exitCodeOK
	}
	if coded, ok := errors.AsType[*cliError](err); ok {
		if !coded.reported && coded.message != "" {
			if app.jsonOutput {
				_ = app.writeJSON(map[string]any{
					"ok": false,
					"diagnostics": []diagnostic{
						{Code: "invalid_invocation", Message: coded.message},
					},
				})
			} else {
				_, _ = fmt.Fprintln(stderr, coded.message)
			}
		}
		return coded.exitCode
	}
	if app.jsonOutput {
		_ = app.writeJSON(map[string]any{
			"ok": false,
			"diagnostics": []diagnostic{
				{Code: "invalid_invocation", Message: err.Error()},
			},
		})
	} else {
		_, _ = fmt.Fprintln(stderr, err.Error())
	}
	return exitCodeUsage
}

func (app *cliApp) newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "bt",
		Short:         "Validate, inspect, run, and test behavior trees with sandboxed Lua leaves",
		Version:       fmt.Sprintf("%s (commit %s, built %s)", version, commit, date),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&app.jsonOutput, "json", false, "emit machine-readable JSON output")

	root.AddCommand(
		app.newDescribeCommand(),
		app.newLSPCommand(),
		app.newCodegenCommand(),
		app.newCheckCommand(),
		app.newRenderCommand(),
		app.newRunCommand(),
		app.newTestCommand(),
	)
	return root
}

func (app *cliApp) writeJSON(payload any) error {
	encoder := json.NewEncoder(app.stdout)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(payload)
}
