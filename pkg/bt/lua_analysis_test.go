// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func TestAnalyzeLuaUsesHostSurfaceAndFailsClosed(t *testing.T) {
	registry := profileRegistry(t, "health")
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	validated, err := analysis.ValidateProfile(profile)
	require.NoError(t, err)
	document, err := registry.LuaDocumentContext(bt.LuaLeafDescriptor{
		Type: "lua:guard", APIVersion: bt.LuaLeafAPIVersion,
	}, nil)
	require.NoError(t, err)
	source := []byte(`return function(w) if w.health == 0 then return "failure" end return "running" end`)
	result, err := bt.AnalyzeLua(validated, document, source, analysis.DiagnoseOptions{})
	require.NoError(t, err)
	assert.True(t, result.OK)
	assert.Empty(t, result.Diagnostics)

	for _, tc := range []struct {
		options  analysis.DiagnoseOptions
		code     analysis.DiagnosticCode
		severity analysis.DiagnosticSeverity
	}{
		{analysis.DiagnoseOptions{Semantic: analysis.SemanticOptions{MaxSteps: 1}}, analysis.CodeAnalysisLimit, analysis.SeverityWarning},
		{analysis.DiagnoseOptions{MaxSourceBytes: 1}, analysis.CodeSourceLimit, analysis.SeverityError},
	} {
		result, err := bt.AnalyzeLua(validated, document, source, tc.options)
		require.NoError(t, err)
		assert.False(t, result.OK)
		require.Len(t, result.Diagnostics, 1)
		assert.Equal(t, tc.code, result.Diagnostics[0].Code)
		assert.Equal(t, tc.severity, result.Diagnostics[0].Severity)
	}

	_, err = bt.AnalyzeLua(nil, document, source, analysis.DiagnoseOptions{})
	require.Error(t, err)
	_, err = bt.AnalyzeLua(validated, document, []byte{0xff}, analysis.DiagnoseOptions{})
	require.ErrorIs(t, err, analysis.ErrSourceNotUTF8)
	_, err = bt.AnalyzeLua(validated, analysis.DocumentContext{}, source, analysis.DiagnoseOptions{})
	require.Error(t, err)
}
