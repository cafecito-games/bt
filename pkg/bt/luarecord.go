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
	value  luascript.Value
	view   luascript.TableView
	isView bool
}

// Get returns the member stored under key and whether it is present, reading
// directly from the underlying table without cloning.
func (record LuaRecord) Get(key string) (luascript.Value, bool) {
	if record.isView {
		return record.view.Get(key)
	}
	return record.value.TableGet(key)
}

// Len returns the number of entries in the underlying table.
func (record LuaRecord) Len() int {
	if record.isView {
		return record.view.Len()
	}
	return record.value.TableLen()
}

// Entries iterates over the key-value entries in the underlying table without
// cloning. Iteration order is unspecified.
func (record LuaRecord) Entries() iter.Seq2[string, luascript.Value] {
	if record.isView {
		return func(yield func(string, luascript.Value) bool) {
			record.view.ForEachString(yield)
		}
	}
	return record.value.TableEntries()
}

// TableView returns the underlying zero-copy luascript.TableView when this
// record was validated directly from a HostCall table argument.
func (record LuaRecord) TableView() (luascript.TableView, bool) {
	return record.view, record.isView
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

// LuaRecordTableView validates a zero-copy luascript.TableView against a
// declared field list without decoding the table into a detached map or slice.
func LuaRecordTableView(
	view luascript.TableView,
	class string,
	declared []LuaFieldDoc,
) (LuaRecord, error) {
	if !view.Valid() {
		return LuaRecord{}, &LuaRecordError{
			Class:  class,
			Reason: "expected a table, got nil",
		}
	}
	if err := validateLuaRecordTableView(view, class, declared); err != nil {
		return LuaRecord{}, err
	}
	return LuaRecord{view: view, isView: true}, nil
}

// LuaRecordCheckUnknownKeys validates that every key in view is a string naming
// a declared field, wrapping any mismatch with the one-based argument position.
// Generated decoders call it only when the matched field count differs from
// view.Len() or before reporting a field-level error, keeping the happy path
// free of table iteration.
func LuaRecordCheckUnknownKeys(
	view luascript.TableView,
	argument int,
	class string,
	declared []LuaFieldDoc,
) error {
	if err := validateLuaRecordTableView(view, class, declared); err != nil {
		return fmt.Errorf("argument #%d: %w", argument+1, err)
	}
	return nil
}

func validateLuaRecordTableView(
	view luascript.TableView,
	class string,
	declared []LuaFieldDoc,
) error {
	length := view.Len()
	if length == 0 {
		return nil
	}
	if view.SeqLen() == length {
		return &LuaRecordError{
			Class:  class,
			Reason: "expected a table, got list",
		}
	}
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
	var nonStringKind string
	hasNonString := false
	view.ForEach(func(key, _ luascript.Value) bool {
		keyStr, isString := key.AsString()
		if !isString {
			nonStringKind = key.Kind().String()
			hasNonString = true
			return false
		}
		var known bool
		if allowed != nil {
			_, known = allowed[keyStr]
		} else {
			known = isDeclaredField(declared, keyStr)
		}
		if !known && (!hasUnknown || keyStr < unknownKey) {
			unknownKey = keyStr
			hasUnknown = true
		}
		return true
	})
	if hasNonString {
		return &LuaRecordError{
			Class:  class,
			Reason: fmt.Sprintf("expected string keys, got %s", nonStringKind),
		}
	}
	if hasUnknown {
		return &LuaRecordError{
			Class:  class,
			Field:  unknownKey,
			Reason: "no such field; declared fields are " + declaredFieldNames(declared),
		}
	}
	return nil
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

// LuaRecordExpectedTableError reports a non-table value passed where a declared
// record table was expected.
func LuaRecordExpectedTableError(class string, got luascript.Value) error {
	return &LuaRecordError{
		Class:  class,
		Reason: fmt.Sprintf("expected a table, got %s", got.Kind()),
	}
}

// LuaRecordTypeError reports a declared member whose Lua value has the wrong
// type.
func LuaRecordTypeError(class, field, want string, got luascript.Value) error {
	return &LuaRecordError{
		Class:  class,
		Field:  field,
		Reason: luaRecordWanted(want, got),
	}
}

// LuaRecordIntRangeError reports an integer member outside its Go type's bounds.
func LuaRecordIntRangeError(class, field string, number, minimum, maximum int64) error {
	return &LuaRecordError{
		Class:  class,
		Field:  field,
		Reason: fmt.Sprintf("integer %d is outside [%d, %d]", number, minimum, maximum),
	}
}

// LuaRecordCheckFiniteFloat rejects NaN and infinite floating-point members.
func LuaRecordCheckFiniteFloat(class, field string, number float64) error {
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return &LuaRecordError{Class: class, Field: field, Reason: "expected a finite number"}
	}
	return nil
}

// ArgRecordFields validates a table argument at zero-based index against a
// declared field list without decoding the table into a detached map. It is
// LuaRecordTableView applied to one argument.
func (call *HostCall) ArgRecordFields(
	index int,
	class string,
	declared []LuaFieldDoc,
) (LuaRecord, error) {
	if view, ok := call.TableArg(index); ok {
		fields, err := LuaRecordTableView(view, class, declared)
		if err != nil {
			return LuaRecord{}, fmt.Errorf("argument #%d: %w", index+1, err)
		}
		return fields, nil
	}
	return LuaRecord{}, fmt.Errorf("argument #%d: %w", index+1, LuaRecordExpectedTableError(class, call.Arg(index)))
}
