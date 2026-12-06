// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen

import (
	"regexp"
	"strings"
	"unicode"
)

// nameDirective is the escape hatch for a Lua name that camel-to-snake cannot
// produce. Everything else is derived.
var nameDirective = regexp.MustCompile(`(?m)^\s*//?\s*bt:name\s+([a-z][a-z0-9_]*)\s*$`)

// directiveLine matches any bt: directive so it can be stripped from the text
// that becomes hover documentation.
var directiveLine = regexp.MustCompile(`(?m)\s*\bbt:[a-z]+\s+\S+`)

// parseNameDirective reads a //bt:name override out of a doc comment.
func parseNameDirective(doc string) (string, bool) {
	match := nameDirective.FindStringSubmatch(doc)
	if match == nil {
		// The comment text arrives already joined onto one line.
		inline := regexp.MustCompile(`\bbt:name\s+([a-z][a-z0-9_]*)`).FindStringSubmatch(doc)
		if inline == nil {
			return "", false
		}
		return inline[1], true
	}
	return match[1], true
}

func stripDirectives(doc string) string {
	return strings.TrimSpace(directiveLine.ReplaceAllString(doc, ""))
}

// snakeCase converts a Go identifier to the lower_snake_case the Lua surface
// uses, keeping digit-adjacent runs and acronyms readable: SelfHP becomes
// self_hp, HTTPStatus becomes http_status, Int32Value becomes int32_value.
func snakeCase(name string) string {
	runes := []rune(name)
	var builder strings.Builder
	for index, letter := range runes {
		isUpper := unicode.IsUpper(letter)
		if isUpper && index > 0 {
			previous := runes[index-1]
			nextIsLower := index+1 < len(runes) && unicode.IsLower(runes[index+1])
			if unicode.IsLower(previous) || unicode.IsDigit(previous) || nextIsLower {
				builder.WriteByte('_')
			}
		}
		builder.WriteRune(unicode.ToLower(letter))
	}
	return builder.String()
}
