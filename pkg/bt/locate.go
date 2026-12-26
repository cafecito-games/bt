// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/cafecito-games/luascript/pkg/analysis"
)

// LocatedError adds the source range of the offending JSON to an error found
// while decoding or compiling a document. It keeps Err's message, and Err stays
// reachable through errors.As.
type LocatedError struct {
	// Range is zero-based and counts columns in UTF-16 code units, matching the
	// ranges Lua analysis reports. It covers a scalar or member name entirely,
	// and only the opening delimiter of an object or array.
	Range analysis.Range
	Err   error
}

func (err *LocatedError) Error() string { return err.Err.Error() }

func (err *LocatedError) Unwrap() error { return err.Err }

// locateTreeError attaches a source range to a tree compile error whose
// document path can be found in data, and returns any other error unchanged.
func locateTreeError(data []byte, source string, err error) error {
	if err == nil {
		return nil
	}
	if _, located := errors.AsType[*LocatedError](err); located {
		return err
	}
	var matches func(token documentToken) bool
	if declaration, isDeclaration := errors.AsType[*MemoryDeclarationError](err); isDeclaration {
		// The last match is the redundant one when the key is declared twice.
		matches = func(token documentToken) bool {
			return declaration.Key != "" && token.text == declaration.Key &&
				strings.HasPrefix(token.path, "shared_blackboard_keys[") && strings.HasSuffix(token.path, "].name")
		}
	} else {
		path := treeErrorPath(err)
		if path == "" {
			return err
		}
		matches = func(token documentToken) bool { return token.path == path }
	}
	var match *documentToken
	walkErr := walkDocument(data, source, true, func(token documentToken) error {
		if !token.isName && matches(token) {
			match = &token
		}
		return nil
	})
	if walkErr != nil || match == nil {
		return err
	}
	return &LocatedError{Range: sourceRange(data, match.start, match.end), Err: err}
}

// treeErrorPath returns the document path of the value an author would edit to
// resolve err, or an empty string when no single value is at fault.
func treeErrorPath(err error) string {
	switch typed := err.(type) {
	case *SchemaVersionError:
		return "schema_version"
	case *UnknownNodeTypeError:
		return typed.Path + ".type"
	case *MissingNodeTypeError:
		return typed.Path
	case *UnknownParamError:
		return typed.Path + "." + typed.Section + "." + typed.Key
	case *MissingParamError:
		return typed.Path
	case *ParamValueError:
		return typed.Path + ".params." + typed.Key
	case *UnknownBindingError:
		return typed.Path + ".bind." + typed.Key
	case *BindingTypeError:
		return typed.Path + ".bind." + typed.Key
	case *UnknownIncludePredicateError:
		return typed.Path + ".include_when"
	case *ChildShapeError:
		switch typed.Problem {
		case ChildrenNotAllowed:
			return typed.Path + ".children"
		case ChildNotAllowed:
			return typed.Path + ".child"
		default:
			return typed.Path
		}
	case *DuplicateLabelError:
		return typed.Second + ".label"
	case *TreeNodeCountLimitError:
		return typed.Path
	case *TreeDepthLimitError:
		return typed.Path
	default:
		return ""
	}
}

// skipSeparators advances offset past the whitespace and punctuation between
// one token and the next.
func skipSeparators(data []byte, offset int) int {
	for offset < len(data) && strings.IndexByte(" \t\r\n:,", data[offset]) >= 0 {
		offset++
	}
	return offset
}

// scalarEnd returns the end of the token starting at start: a whole string,
// number or literal, or one byte for a delimiter.
func scalarEnd(data []byte, start int) int {
	if start >= len(data) {
		return start
	}
	if data[start] == '"' {
		for index := start + 1; index < len(data); index++ {
			switch data[index] {
			case '\\':
				index++
			case '"':
				return index + 1
			}
		}
		return len(data)
	}
	end := start + 1
	if strings.IndexByte("{}[]", data[start]) >= 0 {
		return end
	}
	for end < len(data) && strings.IndexByte(" \t\r\n:,{}[]\"", data[end]) < 0 {
		end++
	}
	return end
}

func sourceRange(data []byte, start int, end int) analysis.Range {
	return analysis.Range{Start: sourcePosition(data, start), End: sourcePosition(data, end)}
}

func sourcePosition(data []byte, offset int) analysis.Position {
	var position analysis.Position
	offset = min(offset, len(data))
	for index := 0; index < offset; {
		character, size := utf8.DecodeRune(data[index:])
		index += size
		switch {
		case character == '\n':
			position.Line++
			position.Character = 0
		case character > 0xFFFF:
			position.Character += 2
		default:
			position.Character++
		}
	}
	return position
}
