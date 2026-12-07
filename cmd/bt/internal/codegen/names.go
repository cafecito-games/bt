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

// classDirective is the escape hatch for a record's Lua class name, for hosts
// whose Go type name and designer-facing class name want to differ. The value
// is captured loosely and validated separately, so a malformed override is
// refused by name rather than silently read as no override at all.
var classDirective = regexp.MustCompile(`\bbt:class\s+(\S+)`)

// luaClassPattern bounds a //bt:class override to the same plain identifier the
// renderer accepts, so the generator refuses a name that would only fail later
// at render time with no Go declaration to point at.
var luaClassPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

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

// parseClassDirective reads a //bt:class override out of a doc comment. The
// captured value is returned unvalidated; callers check it against
// luaClassPattern so the error can name the Go type that declared it.
func parseClassDirective(doc string) (string, bool) {
	match := classDirective.FindStringSubmatch(doc)
	if match == nil {
		return "", false
	}
	return match[1], true
}

// channelDirective names the side-effect channel an action stages onto, which
// the published spec groups actions by. The value is captured loosely and
// validated separately, so a malformed channel is refused by name rather than
// silently read as no channel at all.
var channelDirective = regexp.MustCompile(`\bbt:channel\s+(\S+)`)

// luaChannelPattern bounds a //bt:channel value to the same lower_snake_case a
// //bt:name override accepts, which is how the engine's own "events" channel is
// spelled. The engine does not constrain channel names, so this is the
// generator holding a line the engine leaves open rather than an enforced one:
// a channel name is read by editor tooling, and one that does not look like the
// rest of the surface is far likelier a typo than a choice.
var luaChannelPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// parseChannelDirective reads a //bt:channel declaration out of a doc comment.
// The captured value is returned unvalidated; callers check it against
// luaChannelPattern so the error can name the method that declared it.
func parseChannelDirective(doc string) (string, bool) {
	match := channelDirective.FindStringSubmatch(doc)
	if match == nil {
		return "", false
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
	// A line may name the parameter either as Go spells it or as Lua sees it,
	// since the Lua name is what the author is documenting for designers.
	known := make(map[string]string, 2*len(parameterNames))
	for _, name := range parameterNames {
		if name == "" {
			continue
		}
		known[name] = name
		known[snakeCase(name)] = name
	}

	descriptions := map[string]string{}
	var descriptionLines []string
	// A parameter description runs until a blank line, so one too long for a
	// single comment line wraps instead of spilling into the member's own
	// description.
	continuing := ""
	for line := range strings.SplitSeq(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		if match := parameterDocLine.FindStringSubmatch(trimmed); match != nil {
			if goName, isParameter := known[match[1]]; isParameter {
				descriptions[goName] = strings.TrimSpace(match[2])
				continuing = goName
				continue
			}
		}
		if trimmed == "" {
			continuing = ""
			descriptionLines = append(descriptionLines, trimmed)
			continue
		}
		if continuing != "" {
			descriptions[continuing] += " " + trimmed
			continue
		}
		descriptionLines = append(descriptionLines, trimmed)
	}
	for name, description := range descriptions {
		descriptions[name] = strings.Join(strings.Fields(description), " ")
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
