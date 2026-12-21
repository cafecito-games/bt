// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"

	"github.com/cafecito-games/luascript/pkg/analysis"
)

// LuaAnalysis reports one analysis pass on the original Lua source.
// OK is false for definite errors and for incomplete analysis, including
// exhausted budgets. Diagnostics retain LuaScript's severity and UTF-16 ranges.
type LuaAnalysis struct {
	OK          bool                  `json:"ok"`
	Diagnostics []analysis.Diagnostic `json:"diagnostics"`
}

// AnalyzeLua checks a leaf against a host profile and one document's declarations
// without executing the chunk. Validate the result of Registry.LuaProfile with
// analysis.ValidateProfile once and reuse it across TreeSet.LuaDocumentContext
// selections. The zero DiagnoseOptions uses LuaScript's default budgets.
//
// Invalid inputs or a failed pass return an error. Source findings and exhausted
// budgets are reported in LuaAnalysis, so callers must also check its OK field.
func AnalyzeLua(profile *analysis.ValidatedProfile, document analysis.DocumentContext, source []byte, options analysis.DiagnoseOptions) (LuaAnalysis, error) {
	if profile == nil {
		return LuaAnalysis{}, fmt.Errorf("bt: Lua analysis requires a validated profile")
	}
	context, err := profile.ValidateContext(document)
	if err != nil {
		return LuaAnalysis{}, fmt.Errorf("bt: Lua document context: %w", err)
	}
	result, err := analysis.Diagnose(source, context, options)
	if err != nil {
		return LuaAnalysis{}, fmt.Errorf("bt: Lua analysis: %w", err)
	}
	ok := result.View != nil && result.View.Complete()
	for _, finding := range result.Diagnostics {
		if finding.Severity == analysis.SeverityError {
			ok = false
		}
	}
	return LuaAnalysis{OK: ok, Diagnostics: result.Diagnostics}, nil
}
