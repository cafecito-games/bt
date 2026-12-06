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

// parameterDocLine matches a per-parameter documentation line, the convention
// for describing a parameter Go itself has no place to document:
//
//	// Boost stages a buff on stat for the acting entity.
//	//
//	// stat: which statistic to modify.
var parameterDocLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*):\s+(\S.*)$`)

// splitParameterDocs separates a method's description from the per-parameter
// lines in its doc comment. A line naming a real parameter documents it; every
// other line belongs to the description.
func splitParameterDocs(doc string, parameterNames []string) (string, map[string]string) {
	known := make(map[string]bool, len(parameterNames))
	for _, name := range parameterNames {
		if name != "" {
			known[name] = true
		}
	}

	descriptions := map[string]string{}
	var descriptionLines []string
	for line := range strings.SplitSeq(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		match := parameterDocLine.FindStringSubmatch(trimmed)
		if match != nil && known[match[1]] {
			descriptions[match[1]] = strings.TrimSpace(match[2])
			continue
		}
		descriptionLines = append(descriptionLines, trimmed)
	}
	return strings.Join(strings.Fields(strings.Join(descriptionLines, " ")), " "), descriptions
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
