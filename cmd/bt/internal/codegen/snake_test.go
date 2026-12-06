// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{
		"SelfHP": "self_hp", "HTTPStatus": "http_status", "Chase": "chase",
		"Int32Value": "int32_value", "RandInt": "rand_int", "X": "x", "CastIf": "cast_if",
		"LastSeenX": "last_seen_x", "ID": "id",
	} {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitParameterDocs(t *testing.T) {
	t.Parallel()

	t.Run("a line may name the parameter as Lua sees it", func(t *testing.T) {
		t.Parallel()
		description, parameters := splitParameterDocs(
			"Observe looks at one entity.\n\ngrace_ticks: how long to wait.",
			[]string{"graceTicks"})
		assert.Equal(t, "Observe looks at one entity.", description)
		assert.Equal(t, map[string]string{"graceTicks": "how long to wait."}, parameters)
	})

	t.Run("a wrapped description keeps its continuation lines", func(t *testing.T) {
		t.Parallel()
		description, parameters := splitParameterDocs(
			"Observe looks at one entity.\n\nref: the entity to look at, which must still\nbe visible this tick.",
			[]string{"ref"})
		assert.Equal(t, "Observe looks at one entity.", description,
			"a wrapped parameter line does not spill into the member's description")
		assert.Equal(t, map[string]string{
			"ref": "the entity to look at, which must still be visible this tick.",
		}, parameters)
	})

	t.Run("a colon line naming no parameter stays in the description", func(t *testing.T) {
		t.Parallel()
		description, parameters := splitParameterDocs(
			"Observe looks at one entity.\n\nNote: it charges the leaf.",
			[]string{"ref"})
		assert.Equal(t, "Observe looks at one entity. Note: it charges the leaf.", description)
		assert.Empty(t, parameters)
	})
}
