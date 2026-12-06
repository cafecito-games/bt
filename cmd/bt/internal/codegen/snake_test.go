// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen

import "testing"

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
