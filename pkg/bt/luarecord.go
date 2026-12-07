// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"iter"
	"math"
	"slices"
	"strings"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

// LuaRecord is a validated read-only view of a Lua table matching a declared
// record shape.
type LuaRecord struct {
	value luascript.Value
}

// Get returns the member stored under key and whether it is present, reading
// directly from the underlying table without cloning.
func (record LuaRecord) Get(key string) (luascript.Value, bool) {
	return record.value.TableGet(key)
}

// Len returns the number of entries in the underlying table.
func (record LuaRecord) Len() int {
	return record.value.TableLen()
}

// Entries iterates over the key-value entries in the underlying table without
// cloning. Iteration order is unspecified.
func (record LuaRecord) Entries() iter.Seq2[string, luascript.Value] {
	return record.value.TableEntries()
}

// LuaRecordError reports a table a leaf passed to a host call that does not
// match the parameter's declared shape.
type LuaRecordError struct {
	// Class names the declared record, such as "CastCondition".
	Class string
	// Field names the offending member, empty when the value itself is wrong.
	Field string
	// Reason states what the declaration required.
	Reason string
}

func (err *LuaRecordError) Error() string {
	if err.Field == "" {
		return fmt.Sprintf("bt: %s: %s", err.Class, err.Reason)
	}
	return fmt.Sprintf("bt: %s.%s: %s", err.Class, err.Field, err.Reason)
}

// LuaRecordFields validates a Lua table a leaf authored against a declared
// field list and returns a read-only view of its members without cloning the
// underlying table.
//
// It checks the structure only: the value is a table, and every key it carries
// is a string naming a declared field. Member types, and which members are
// required, are checked by the caller, which knows the Go shape it is filling.
// Semantic rules ("mode is one of present or absent", "compare requires
// value") belong to the host's own validation, after the record is assembled.
func LuaRecordFields(
	value luascript.Value,
	class string,
	declared []LuaFieldDoc,
) (LuaRecord, error) {
	if value.Kind() != luascript.KindTable {
		return LuaRecord{}, &LuaRecordError{
			Class:  class,
			Reason: fmt.Sprintf("expected a table, got %s", value.Kind()),
		}
	}
	if value.TableLen() > 0 {
		const linearFieldLimit = 16
		var allowed map[string]struct{}
		if len(declared) > linearFieldLimit {
			allowed = make(map[string]struct{}, len(declared))
			for _, field := range declared {
				allowed[field.Name] = struct{}{}
			}
		}
		var unknownKey string
		hasUnknown := false
		for key := range value.TableEntries() {
			var known bool
			if allowed != nil {
				_, known = allowed[key]
			} else {
				known = isDeclaredField(declared, key)
			}
			if !known && (!hasUnknown || key < unknownKey) {
				unknownKey = key
				hasUnknown = true
			}
		}
		if hasUnknown {
			return LuaRecord{}, &LuaRecordError{
				Class:  class,
				Field:  unknownKey,
				Reason: "no such field; declared fields are " + declaredFieldNames(declared),
			}
		}
	}
	return LuaRecord{value: value}, nil
}

func isDeclaredField(declared []LuaFieldDoc, name string) bool {
	for _, field := range declared {
		if field.Name == name {
			return true
		}
	}
	return false
}

func declaredFieldNames(declared []LuaFieldDoc) string {
	if len(declared) == 0 {
		return "(none)"
	}
	names := make([]string, 0, len(declared))
	for _, field := range declared {
		names = append(names, field.Name)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// LuaRecordMissing reports a declared member the table left out. A member the
// Go field cannot represent as absent is required, so the editor's class and
// the decoder agree on which keys a leaf may omit.
func LuaRecordMissing(class, field string) error {
	return &LuaRecordError{Class: class, Field: field, Reason: "required, and the table omits it"}
}

// LuaRecordString reads a declared string member.
func LuaRecordString(class, field string, value luascript.Value) (string, error) {
	text, ok := value.AsString()
	if !ok {
		return "", &LuaRecordError{Class: class, Field: field, Reason: luaRecordWanted("a string", value)}
	}
	return text, nil
}

// LuaRecordBool reads a declared boolean member.
func LuaRecordBool(class, field string, value luascript.Value) (bool, error) {
	flag, ok := value.AsBool()
	if !ok {
		return false, &LuaRecordError{Class: class, Field: field, Reason: luaRecordWanted("a boolean", value)}
	}
	return flag, nil
}

// LuaRecordInt reads a declared integer member and bounds it to [minimum,
// maximum], so a Go field narrower than int64 cannot be filled by truncation.
func LuaRecordInt(class, field string, value luascript.Value, minimum, maximum int64) (int64, error) {
	number, ok := value.AsInt()
	if !ok {
		return 0, &LuaRecordError{Class: class, Field: field, Reason: luaRecordWanted("an integer", value)}
	}
	if number < minimum || number > maximum {
		return 0, &LuaRecordError{
			Class:  class,
			Field:  field,
			Reason: fmt.Sprintf("integer %d is outside [%d, %d]", number, minimum, maximum),
		}
	}
	return number, nil
}

// LuaRecordFloat reads a declared numeric member, refusing NaN and infinities
// so a host never stores a value its own comparisons cannot order.
func LuaRecordFloat(class, field string, value luascript.Value) (float64, error) {
	number, ok := value.AsFloat()
	if !ok {
		if integer, isInt := value.AsInt(); isInt {
			return float64(integer), nil
		}
		return 0, &LuaRecordError{Class: class, Field: field, Reason: luaRecordWanted("a number", value)}
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, &LuaRecordError{Class: class, Field: field, Reason: "expected a finite number"}
	}
	return number, nil
}

func luaRecordWanted(want string, got luascript.Value) string {
	return fmt.Sprintf("expected %s, got %s", want, got.Kind())
}

// ArgRecordFields validates a table argument at zero-based index against a
// declared field list. It is LuaRecordFields applied to one argument.
func (call *HostCall) ArgRecordFields(
	index int,
	class string,
	declared []LuaFieldDoc,
) (LuaRecord, error) {
	fields, err := LuaRecordFields(call.Arg(index), class, declared)
	if err != nil {
		return LuaRecord{}, fmt.Errorf("argument #%d: %w", index+1, err)
	}
	return fields, nil
}
