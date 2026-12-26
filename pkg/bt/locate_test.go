// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cafecito-games/luascript/pkg/analysis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

// markedRange removes the « » markers from document and returns the range they
// enclosed.
func markedRange(t *testing.T, document string) (string, analysis.Range) {
	t.Helper()
	before, rest, opened := strings.Cut(document, "«")
	marked, after, closed := strings.Cut(rest, "»")
	require.True(t, opened && closed, "document needs one marked span")
	position := func(text string) analysis.Position {
		line := text[strings.LastIndex(text, "\n")+1:]
		units := 0
		for _, character := range line {
			units++
			if character > 0xFFFF {
				units++
			}
		}
		return analysis.Position{Line: strings.Count(text, "\n"), Character: units}
	}
	return before + marked + after, analysis.Range{Start: position(before), End: position(before + marked)}
}

func requireLocated(t *testing.T, err error, want analysis.Range) {
	t.Helper()
	var located *bt.LocatedError
	require.ErrorAs(t, err, &located)
	assert.Equal(t, want, located.Range, "%v", err)
}

func TestTreeErrorsLocateTheirSource(t *testing.T) {
	t.Parallel()

	const header = "{\n  \"schema_version\": 1, \"name\": \"t\", \"comment\": \"é😀\",\n  \"root\": "
	action := `{"type":"RecordAction","params":{"name":"x"}}`
	for _, testCase := range []struct {
		name, document, message string
	}{
		{"syntax", header + `{"type" «»"x"}}`, "after object name"},
		{"truncated", header + `{"type":"x"«»`, "unexpected end of document"},
		{"trailing data", header + action + `} «{»}`, "trailing data"},
		{"surrogate", header + `{"type":"RecordAction","label":"«»\uD800"}}`, "surrogate"},
		{"duplicate key", header + `{"type":"x",«"type"»:"y"}}`, `root.type: key "type" is declared more than once`},
		{"null", header + `{"type":"x","child": «null»}}`, "root.child: explicit null"},
		{"empty string", header + `{"type":"x","label":«""»}}`, "root.label: empty string"},
		{"wrong case", header + `{«"Type"»:"x"}}`, `non-canonical field name "Type" at root.Type`},
		{"unknown field", header + `{"type":"Selector","children":[` + action + `,{"type":"x",«"typo"»:1}]}}`,
			`unknown field "typo" at root.children[1]`},
		{"wrong kind", header + `{"type":«5»}}`, "root.type: expected a string, got "},
		{"wrong container", header + `{"type":"x","children":«{»}}}`, "root.children: expected an array, got an object"},
		{"fractional version", `{"schema_version":«1.5»,"name":"t","root":` + action + `}`, "schema_version: expected an integer, got 1.5"},
		{"unsupported version", `{"schema_version":«2»,"name":"t","root":` + action + `}`, "schema_version 2"},
		{"unknown type", header + `{"type":"Selector","children":[` + action + `,{"type":«"Mystery"»}]}}`, "unknown node type"},
		{"missing type", header + `{"type":"Selector","children":[«{»}]}}`, "missing node type"},
		{"unknown param", header + `{"type":"RecordAction","params":{"name":"x","other":«1»}}}`, `"other"`},
		{"missing param", header + `«{»"type":"RecordAction"}}`, `"name"`},
		{"param value", header + `{"type":"RecordAction","params":{"name":«12»}}}`, "expected a JSON string"},
		{"unknown binding", header + `{"type":"RecordAction","bind":{"name":«"absent"»}}}`, `"absent"`},
		{"binding type", header + `{"type":"RecordAction","bind":{"name":«"fleeThreshold"»}}}`, "fleeThreshold"},
		{"unknown predicate", header + `{"type":"RecordAction","include_when":«"never"»,"params":{"name":"x"}}}`, "never"},
		{"extra child", header + `{"type":"RecordAction","params":{"name":"x"},"child":«{»"type":"x"}}}`, "child not allowed"},
		{"duplicate label", header + `{"type":"Selector","children":[
			{"type":"RecordAction","label":"a","params":{"name":"x"}},
			{"type":"RecordAction","label":«"a"»,"params":{"name":"x"}}]}}`, "claimed by both"},
		{"duplicate memory key", `{"schema_version":1,"name":"t","shared_blackboard_keys":[
			{"name":"a","type":"bool"},{"name":«"a"»,"type":"bool"}],"root":` + action + `}`, "duplicate memory key"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			document, want := markedRange(t, testCase.document)
			_, err := newTestRegistry(t).CompileTreeSet(
				map[string][]byte{"t.json": []byte(document)}, bt.CompileOptions{})
			require.ErrorContains(t, err, testCase.message)
			requireLocated(t, err, want)
		})
	}
}

func TestDeclarationErrorsLocateTheirSource(t *testing.T) {
	t.Parallel()

	document, want := markedRange(t, "{\"type\":\"lua:a\",\n \"api_version\":1, «\"source\"»:\"a.lua\"}")
	_, err := bt.DecodeLuaLeafManifest([]byte(document), "a.json")
	var descriptorError *bt.LuaLeafDescriptorError
	require.ErrorAs(t, err, &descriptorError)
	assert.Equal(t, `unknown field "source"`, descriptorError.Reason)
	requireLocated(t, err, want)

	document, want = markedRange(t, `{"limits":{"max_source_bytes":«-1.5»}}`)
	_, err = bt.DecodeLuaLeafAPISpec([]byte(document), "api.json")
	requireLocated(t, err, want)
}

func TestErrorsWithoutOneLocationStayUnlocated(t *testing.T) {
	t.Parallel()

	_, err := newTestRegistry(t).CompileTreeSet(map[string][]byte{"t.json": []byte(
		`{"schema_version":1,"name":"t"}`)}, bt.CompileOptions{})
	var missing *bt.MissingDocumentFieldError
	require.ErrorAs(t, err, &missing)
	var located *bt.LocatedError
	assert.NotErrorAs(t, err, &located)
}

func TestTreeDocumentKeepsNumberLiterals(t *testing.T) {
	t.Parallel()

	document, err := bt.DecodeLuaTreeDeclarations([]byte(
		`{"schema_version":1,"name":"t","root":{"type":"x","params":{"big":9007199254740993,"nested":[1.50]}}}`), "t.json")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"big": json.Number("9007199254740993"), "nested": []any{json.Number("1.50")},
	}, document.Root.Params)
}
