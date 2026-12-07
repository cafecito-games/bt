// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLuaRuntimePinFastPaths(t *testing.T) {
	t.Parallel()

	runtime, err := NewLuaRuntime(DefaultLuaLimits())
	require.NoError(t, err)

	emptyPinned := runtime.pinEmptyArgs()
	assert.False(t, emptyPinned.IsNil())
	assert.Equal(t, emptyPinned, runtime.pinnedEmptyArgs)
	assert.Nil(t, runtime.pinnedValues, "zero-param empty args fast path should not allocate pinnedValues map")
	assert.Equal(t, emptyPinned, runtime.pinValue(emptyLuaArgsValue))

	viaPublicPin, err := runtime.Pin(emptyLuaArgsValue)
	require.NoError(t, err)
	assert.Equal(t, emptyPinned, viaPublicPin)
	assert.Nil(t, runtime.pinnedValues)

	argsA := luascript.FrozenTable(map[string]luascript.Value{"threshold": luascript.Int(10)})
	argsB := luascript.FrozenTable(map[string]luascript.Value{"threshold": luascript.Int(20)})

	pinnedA := runtime.pinValue(argsA)
	assert.Equal(t, argsA, runtime.lastPinnedKey)
	assert.Equal(t, pinnedA, runtime.lastPinnedValue)
	assert.Len(t, runtime.pinnedValues, 1)

	// Repeated lookup hits the 1-slot cache.
	assert.Equal(t, pinnedA, runtime.pinValue(argsA))

	// Switching to a second table populates pinnedValues and updates the 1-slot cache.
	pinnedB := runtime.pinValue(argsB)
	assert.Equal(t, argsB, runtime.lastPinnedKey)
	assert.Equal(t, pinnedB, runtime.lastPinnedValue)
	assert.Len(t, runtime.pinnedValues, 2)

	// Switching back to argsA finds it in pinnedValues and refreshes the 1-slot cache.
	assert.Equal(t, pinnedA, runtime.pinValue(argsA))
	assert.Equal(t, argsA, runtime.lastPinnedKey)
	assert.Equal(t, pinnedA, runtime.lastPinnedValue)

	// Public Pin reuses the same cached pinned values.
	publicPinnedA, err := runtime.Pin(argsA)
	require.NoError(t, err)
	assert.Equal(t, pinnedA, publicPinnedA)
}
