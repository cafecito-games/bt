// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCLIRegistryProfileChecksEventsAndOpenEnvironment(t *testing.T) {
	registry, err := newCLIRegistry(false)
	require.NoError(t, err)
	profile, err := registry.LuaProfile()
	require.NoError(t, err)
	assert.Equal(t, []string{"events"}, profile.Types["Context"].Fields["emit"].Effects)
	validated, err := analysis.ValidateProfile(profile)
	require.NoError(t, err)
	context, err := validated.ValidateContext(analysis.EmptyDocumentContext())
	require.NoError(t, err)
	const source = `return function(ctx)
		if ctx.env.hp then ctx.emit("alert") end
		ctx.emit("alert", {tick = ctx.tick})
		ctx.emit("alert", nil)
		ctx.emit(123)
		return "success"
	end`
	result, err := analysis.Diagnose([]byte(source), context, analysis.DiagnoseOptions{})
	require.NoError(t, err)
	require.Len(t, result.Diagnostics, 1)
	d := result.Diagnostics[0]
	assert.Equal(t, analysis.CodeArgumentType, d.Code)
	assert.Equal(t, "123", source[d.Span.Start:d.Span.End])
}
