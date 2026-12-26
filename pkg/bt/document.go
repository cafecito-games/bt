// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
)

// decodeStrict validates data's structure and decodes it into target. wrap
// builds the error for a value that is well formed but does not fit target.
func decodeStrict(data []byte, source string, isTreeDocument bool, target any, wrap func(error) error) error {
	if err := validateDocument(data, source, isTreeDocument); err != nil {
		return err
	}
	err := json.Unmarshal(data, target,
		json.RejectUnknownMembers(true),
		json.WithUnmarshalers(json.UnmarshalFromFunc(decodeNumberLiteral)),
	)
	if err == nil {
		return nil
	}
	semantic, isSemantic := errors.AsType[*json.SemanticError](err)
	if !isSemantic {
		return wrap(err)
	}
	start := skipSeparators(data, int(semantic.ByteOffset))
	return &LocatedError{
		Range: sourceRange(data, start, scalarEnd(data, start)),
		Err:   wrap(&decodeFailure{message: describeSemanticError(semantic), cause: semantic}),
	}
}

// decodeNumberLiteral keeps an untyped number as its literal text. The default
// float64 would silently round a large int64 parameter.
func decodeNumberLiteral(decoder *jsontext.Decoder, target *any) error {
	if decoder.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	literal, err := decoder.ReadValue()
	if err != nil {
		return err
	}
	*target = jsonv1.Number(literal.String())
	return nil
}

// decodeFailure replaces a JSON package error's text, which that package does
// not keep stable, while leaving the original reachable through Unwrap.
type decodeFailure struct {
	message string
	cause   error
}

func (failure *decodeFailure) Error() string { return failure.message }
func (failure *decodeFailure) Unwrap() error { return failure.cause }

func describeSemanticError(err *json.SemanticError) string {
	if errors.Is(err, json.ErrUnknownName) {
		message := fmt.Sprintf("unknown field %q", err.JSONPointer.LastToken())
		if parent := err.JSONPointer.Parent(); parent != "" {
			message += " at " + pointerPath(parent)
		}
		return message
	}
	location := pointerPath(err.JSONPointer)
	expected := expectedJSONKind(err.GoType)
	if expected == "" || err.JSONKind == 0 {
		if err.Err != nil {
			return fmt.Sprintf("%s: %v", location, err.Err)
		}
		return fmt.Sprintf("%s: unexpected JSON value", location)
	}
	if len(err.JSONValue) > 0 {
		return fmt.Sprintf("%s: expected %s, got %s", location, expected, err.JSONValue)
	}
	return fmt.Sprintf("%s: expected %s, got %s", location, expected, describeJSONKind(err.JSONKind))
}

func expectedJSONKind(goType reflect.Type) string {
	if goType == nil || goType == reflect.TypeFor[MemoryValue]() {
		return ""
	}
	switch goType.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "a boolean"
	case reflect.Int, reflect.Int32, reflect.Int64:
		return "an integer"
	case reflect.Uint, reflect.Uint32, reflect.Uint64:
		return "a non-negative integer"
	case reflect.Slice:
		return "an array"
	case reflect.Map, reflect.Struct, reflect.Pointer:
		return "an object"
	default:
		return ""
	}
}

func describeJSONKind(kind jsontext.Kind) string {
	switch kind {
	case 't', 'f':
		return "a boolean"
	case '"':
		return "a string"
	case '0':
		return "a number"
	case '[':
		return "an array"
	case '{':
		return "an object"
	default:
		return "an unexpected value"
	}
}

// pointerPath renders a JSON Pointer in the "root.children[0]" form the rest of
// the package reports.
func pointerPath(pointer jsontext.Pointer) string {
	var path strings.Builder
	for token := range pointer.Tokens() {
		if _, err := strconv.ParseUint(token, 10, 64); err == nil {
			path.WriteString("[" + token + "]")
			continue
		}
		if path.Len() > 0 {
			path.WriteByte('.')
		}
		path.WriteString(token)
	}
	return shapePath(path.String())
}

type shapeObjectKind uint8

const (
	shapeObjectStruct shapeObjectKind = iota
	shapeObjectParamsMap
	shapeObjectBindMap
	shapeObjectOpaque
)

// documentToken is one object member name or one value of a document. An object
// or array is visited once, at its opening delimiter.
type documentToken struct {
	path       string
	start, end int
	isName     bool
	kind       jsontext.Kind
	text       string
	// object is the kind of the object holding a name.
	object shapeObjectKind
	// allowEmpty reports whether an empty string is meaningful as this value.
	allowEmpty bool
}

// documentWalker visits every token of a document in order. The decoder
// underneath enforces the grammar, valid Unicode and unique member names.
type documentWalker struct {
	data           []byte
	source         string
	isTreeDocument bool
	decoder        *jsontext.Decoder
	visit          func(token documentToken) error
}

func walkDocument(data []byte, source string, isTreeDocument bool, visit func(token documentToken) error) error {
	walker := documentWalker{
		data:           data,
		source:         source,
		isTreeDocument: isTreeDocument,
		decoder:        jsontext.NewDecoder(bytes.NewReader(data)),
		visit:          visit,
	}
	if err := walker.value("", shapeObjectStruct, false); err != nil {
		return err
	}
	start := skipSeparators(data, int(walker.decoder.InputOffset()))
	if _, err := walker.decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return &LocatedError{
			Range: sourceRange(data, start, scalarEnd(data, start)),
			Err:   &DocumentDecodeError{Source: source, Err: errors.New("trailing data after the document")},
		}
	}
	return nil
}

func (walker *documentWalker) value(path string, objectKind shapeObjectKind, allowEmpty bool) error {
	start := skipSeparators(walker.data, int(walker.decoder.InputOffset()))
	token, err := walker.decoder.ReadToken()
	if err != nil {
		return walker.syntaxError(err)
	}
	visited := documentToken{
		path:       path,
		start:      start,
		end:        int(walker.decoder.InputOffset()),
		kind:       token.Kind(),
		allowEmpty: allowEmpty,
	}
	if visited.kind == '"' {
		visited.text = token.String()
	}
	if err := walker.visit(visited); err != nil {
		return err
	}
	switch visited.kind {
	case '{':
		return walker.object(path, objectKind)
	case '[':
		elementKind := shapeObjectOpaque
		if objectKind == shapeObjectStruct {
			elementKind = shapeObjectStruct
		}
		return walker.array(path, elementKind)
	}
	return nil
}

func (walker *documentWalker) object(path string, objectKind shapeObjectKind) error {
	for walker.decoder.PeekKind() != '}' {
		start := skipSeparators(walker.data, int(walker.decoder.InputOffset()))
		token, err := walker.decoder.ReadToken()
		if err != nil {
			if syntactic, isSyntactic := errors.AsType[*jsontext.SyntacticError](err); isSyntactic &&
				errors.Is(err, jsontext.ErrDuplicateName) {
				key := syntactic.JSONPointer.LastToken()
				return &LocatedError{
					Range: sourceRange(walker.data, start, scalarEnd(walker.data, start)),
					Err:   &DuplicateKeyError{Source: walker.source, Path: memberPath(path, key), Key: key},
				}
			}
			return walker.syntaxError(err)
		}
		key := token.String()
		childPath := memberPath(path, key)
		if err := walker.visit(documentToken{
			path:   childPath,
			start:  start,
			end:    int(walker.decoder.InputOffset()),
			isName: true,
			kind:   '"',
			text:   key,
			object: objectKind,
		}); err != nil {
			return err
		}
		childKind, allowEmpty := walker.memberRules(objectKind, key)
		if err := walker.value(childPath, childKind, allowEmpty); err != nil {
			return err
		}
	}
	return walker.closeDelimiter()
}

func (walker *documentWalker) memberRules(objectKind shapeObjectKind, key string) (shapeObjectKind, bool) {
	if objectKind != shapeObjectStruct {
		return shapeObjectOpaque, objectKind == shapeObjectParamsMap
	}
	if walker.isTreeDocument {
		switch key {
		case "params":
			return shapeObjectParamsMap, false
		case "bind":
			return shapeObjectBindMap, false
		}
	}
	// Custom memory codecs may publish an empty description.
	return shapeObjectStruct, key == "default" || key == "description"
}

func (walker *documentWalker) array(path string, elementKind shapeObjectKind) error {
	for index := 0; walker.decoder.PeekKind() != ']'; index++ {
		if err := walker.value(fmt.Sprintf("%s[%d]", path, index), elementKind, false); err != nil {
			return err
		}
	}
	return walker.closeDelimiter()
}

func (walker *documentWalker) closeDelimiter() error {
	if _, err := walker.decoder.ReadToken(); err != nil {
		return walker.syntaxError(err)
	}
	return nil
}

func (walker *documentWalker) syntaxError(err error) error {
	start := len(walker.data)
	message := "unexpected end of document"
	if syntactic, isSyntactic := errors.AsType[*jsontext.SyntacticError](err); isSyntactic &&
		!errors.Is(err, io.ErrUnexpectedEOF) {
		start = int(syntactic.ByteOffset)
		message = syntactic.Err.Error()
	}
	return &LocatedError{
		Range: sourceRange(walker.data, start, start),
		Err:   &DocumentDecodeError{Source: walker.source, Err: &decodeFailure{message: message, cause: err}},
	}
}

// validateDocument rejects what typed decoding would accept or misreport:
// explicit nulls, meaningless empty strings and non-canonical field names.
func validateDocument(data []byte, source string, isTreeDocument bool) error {
	return walkDocument(data, source, isTreeDocument, func(token documentToken) error {
		var err error
		switch {
		case token.isName:
			if token.object == shapeObjectStruct && !isCanonicalStructKey(token.text) {
				err = &DocumentDecodeError{
					Source: source,
					Err:    fmt.Errorf("non-canonical field name %q at %s; struct keys must be lowercase ASCII", token.text, token.path),
				}
			}
		case token.kind == 'n':
			err = &NullValueError{Source: source, Path: shapePath(token.path)}
		case token.kind == '"' && token.text == "" && !token.allowEmpty:
			err = &EmptyStringError{Source: source, Path: shapePath(token.path)}
		}
		if err == nil {
			return nil
		}
		return &LocatedError{Range: sourceRange(data, token.start, token.end), Err: err}
	})
}

func isCanonicalStructKey(key string) bool {
	if key == "" {
		return false
	}
	for index := range len(key) {
		currentByte := key[index]
		if (currentByte < 'a' || currentByte > 'z') && currentByte != '_' {
			return false
		}
	}
	return true
}

func memberPath(path string, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func shapePath(valuePath string) string {
	if valuePath == "" {
		return "document"
	}
	return valuePath
}
