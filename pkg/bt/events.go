// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

const (
	// MaxEventNameBytes caps the UTF-8 byte length of an event name staged
	// through ctx.emit.
	MaxEventNameBytes = 64

	// MaxEventPayloadDepth caps how deeply an event payload may nest lists and
	// tables. A deeper payload is rejected without staging the event.
	MaxEventPayloadDepth = 16

	// LuaEventsChannel is the name of the engine-owned side-effect channel that
	// ctx.emit stages onto. It is the value LuaActionDoc.Channel carries for the
	// built-in emit action.
	LuaEventsChannel = "events"

	// luaEmitActionName is the context action the events channel owns.
	luaEmitActionName = "emit"

	// maxRetainedEventArenaEntries bounds the capacity retained across ticks in
	// a session's reusable event payload arena.
	maxRetainedEventArenaEntries = 256
)

// Event is one event staged on the engine-owned events channel by ctx.emit.
//
// Payload holds a JSON-compatible value built from the Lua argument: nil,
// bool, int64, float64, string, []any, or map[string]any, nested to at most
// MaxEventPayloadDepth levels.
type Event struct {
	Name    string `json:"name"`
	Payload any    `json:"payload,omitempty"`
}

// EventValueKind identifies the concrete value stored in an EventValue.
type EventValueKind uint8

const (
	// EventValueNil represents an absent or nil event payload.
	EventValueNil EventValueKind = iota
	// EventValueBool represents a boolean event payload value.
	EventValueBool
	// EventValueInt represents an int64 event payload value.
	EventValueInt
	// EventValueFloat represents a finite float64 event payload value.
	EventValueFloat
	// EventValueString represents a valid UTF-8 string event payload value.
	EventValueString
	// EventValueList represents a sequence of EventValue elements.
	EventValueList
	// EventValueTable represents a collection of string-keyed EventField entries.
	EventValueTable
)

// EventField is one string-keyed entry in an EventValue of kind EventValueTable.
type EventField struct {
	Key   string
	Value EventValue
}

// EventValue is a zero-allocation read-only view of a JSON-compatible event
// payload value backed by session-owned reusable buffers. It is valid only for
// the duration of a WithEventViewSink callback; call ToAny to detach a standard
// Go value when retaining it beyond the callback.
type EventValue struct {
	kind   EventValueKind
	boolV  bool
	intV   int64
	floatV float64
	strV   string
	arena  *eventPayloadArena
	start  int
	length int
}

// Kind returns the concrete kind of this payload value.
func (value EventValue) Kind() EventValueKind { return value.kind }

// IsNil reports whether this payload value is nil.
func (value EventValue) IsNil() bool { return value.kind == EventValueNil }

// AsBool returns the boolean payload value and true if Kind() == EventValueBool.
func (value EventValue) AsBool() (bool, bool) {
	if value.kind != EventValueBool {
		return false, false
	}
	return value.boolV, true
}

// AsInt returns the int64 payload value and true if Kind() == EventValueInt.
func (value EventValue) AsInt() (int64, bool) {
	if value.kind != EventValueInt {
		return 0, false
	}
	return value.intV, true
}

// AsFloat returns the float64 payload value (widening EventValueInt) and true
// if the value is numeric.
func (value EventValue) AsFloat() (float64, bool) {
	switch value.kind {
	case EventValueFloat:
		return value.floatV, true
	case EventValueInt:
		return float64(value.intV), true
	default:
		return 0, false
	}
}

// AsString returns the string payload value and true if Kind() == EventValueString.
func (value EventValue) AsString() (string, bool) {
	if value.kind != EventValueString {
		return "", false
	}
	return value.strV, true
}

// Len returns the number of elements in a list or fields in a table, or 0 for
// scalars and nil.
func (value EventValue) Len() int {
	if value.kind == EventValueList || value.kind == EventValueTable {
		return value.length
	}
	return 0
}

// Elements returns the read-only slice of elements when Kind() == EventValueList,
// or nil otherwise. The slice is valid only during the sink callback.
func (value EventValue) Elements() []EventValue {
	if value.kind != EventValueList || value.length == 0 || value.arena == nil {
		return nil
	}
	return value.arena.values[value.start : value.start+value.length]
}

// Index returns the zero-based element of a list payload, or zero and false if
// out of range or not a list.
func (value EventValue) Index(index int) (EventValue, bool) {
	elements := value.Elements()
	if index < 0 || index >= len(elements) {
		return EventValue{}, false
	}
	return elements[index], true
}

// Fields returns the read-only slice of key-value pairs when
// Kind() == EventValueTable, or nil otherwise. The slice is valid only during
// the sink callback.
func (value EventValue) Fields() []EventField {
	if value.kind != EventValueTable || value.length == 0 || value.arena == nil {
		return nil
	}
	return value.arena.fields[value.start : value.start+value.length]
}

// Get looks up key in a table payload without allocating, returning the matching
// EventValue and true if present.
func (value EventValue) Get(key string) (EventValue, bool) {
	for _, field := range value.Fields() {
		if field.Key == key {
			return field.Value, true
		}
	}
	return EventValue{}, false
}

// ToAny detaches value into a standard JSON-compatible Go value (nil, bool,
// int64, float64, string, []any, or map[string]any) safe to retain after the
// sink callback returns.
func (value EventValue) ToAny() any {
	switch value.kind {
	case EventValueNil:
		return nil
	case EventValueBool:
		return value.boolV
	case EventValueInt:
		return value.intV
	case EventValueFloat:
		return value.floatV
	case EventValueString:
		return value.strV
	case EventValueList:
		elements := value.Elements()
		converted := make([]any, len(elements))
		for index, element := range elements {
			converted[index] = element.ToAny()
		}
		return converted
	case EventValueTable:
		fields := value.Fields()
		converted := make(map[string]any, len(fields))
		for _, field := range fields {
			converted[field.Key] = field.Value.ToAny()
		}
		return converted
	default:
		return nil
	}
}

// EventView is a read-only view of one event staged through ctx.emit, delivered
// synchronously when a leaf commits. Its payload is backed by session-owned
// reusable buffers and is valid only for the duration of the sink callback;
// call ToEvent to detach an owned Event.
type EventView struct {
	Name    string
	Payload EventValue
}

// ToEvent detaches view into an owned Event whose Payload is safe to retain
// after the sink callback returns.
func (view EventView) ToEvent() Event {
	return Event{
		Name:    view.Name,
		Payload: view.Payload.ToAny(),
	}
}

type eventPayloadArena struct {
	values []EventValue
	fields []EventField
}

func (arena *eventPayloadArena) reset() {
	if len(arena.values) > 0 {
		clear(arena.values)
		if cap(arena.values) > maxRetainedEventArenaEntries {
			arena.values = nil
		} else {
			arena.values = arena.values[:0]
		}
	}
	if len(arena.fields) > 0 {
		clear(arena.fields)
		if cap(arena.fields) > maxRetainedEventArenaEntries {
			arena.fields = nil
		} else {
			arena.fields = arena.fields[:0]
		}
	}
}

func (arena *eventPayloadArena) appendTableView(view luascript.TableView, depth int) (EventValue, bool) {
	if depth >= MaxEventPayloadDepth {
		return EventValue{}, false
	}
	length := view.Len()
	if length == 0 {
		return EventValue{kind: EventValueTable, arena: arena}, true
	}
	savedValues := len(arena.values)
	savedFields := len(arena.fields)

	if view.SeqLen() == length {
		start := len(arena.values)
		arena.values = slices.Grow(arena.values, length)[:start+length]
		for index := range length {
			var element EventValue
			var ok bool
			if childView, isTable := view.TableIndex(int64(index + 1)); isTable {
				element, ok = arena.appendTableView(childView, depth+1)
			} else {
				raw, _ := view.GetIndex(int64(index + 1))
				element, ok = arena.appendValue(raw, depth+1)
			}
			if !ok {
				arena.values = arena.values[:savedValues]
				arena.fields = arena.fields[:savedFields]
				return EventValue{}, false
			}
			arena.values[start+index] = element
		}
		return EventValue{kind: EventValueList, arena: arena, start: start, length: length}, true
	}

	start := len(arena.fields)
	arena.fields = slices.Grow(arena.fields, length)[:start+length]
	index := 0
	valid := true
	view.ForEach(func(key, item luascript.Value) bool {
		keyStr, isString := key.AsString()
		if !isString || !utf8.ValidString(keyStr) {
			valid = false
			return false
		}
		element, ok := arena.appendValue(item, depth+1)
		if !ok || index >= length {
			valid = false
			return false
		}
		arena.fields[start+index] = EventField{Key: keyStr, Value: element}
		index++
		return true
	})
	if !valid {
		arena.values = arena.values[:savedValues]
		arena.fields = arena.fields[:savedFields]
		return EventValue{}, false
	}
	return EventValue{kind: EventValueTable, arena: arena, start: start, length: index}, true
}

func (arena *eventPayloadArena) appendValue(value luascript.Value, depth int) (EventValue, bool) {
	switch value.Kind() {
	case luascript.KindNil:
		return EventValue{kind: EventValueNil}, true
	case luascript.KindBool:
		flag, _ := value.AsBool()
		return EventValue{kind: EventValueBool, boolV: flag}, true
	case luascript.KindInt:
		number, _ := value.AsInt()
		return EventValue{kind: EventValueInt, intV: number}, true
	case luascript.KindFloat:
		number, _ := value.AsFloat()
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return EventValue{}, false
		}
		return EventValue{kind: EventValueFloat, floatV: number}, true
	case luascript.KindString:
		text, _ := value.AsString()
		if !utf8.ValidString(text) {
			return EventValue{}, false
		}
		return EventValue{kind: EventValueString, strV: text}, true
	case luascript.KindList:
		if depth >= MaxEventPayloadDepth {
			return EventValue{}, false
		}
		items, _ := value.AsList()
		if len(items) == 0 {
			return EventValue{kind: EventValueList, arena: arena}, true
		}
		savedValues := len(arena.values)
		savedFields := len(arena.fields)
		start := len(arena.values)
		arena.values = slices.Grow(arena.values, len(items))[:start+len(items)]
		for index, item := range items {
			element, ok := arena.appendValue(item, depth+1)
			if !ok {
				arena.values = arena.values[:savedValues]
				arena.fields = arena.fields[:savedFields]
				return EventValue{}, false
			}
			arena.values[start+index] = element
		}
		return EventValue{kind: EventValueList, arena: arena, start: start, length: len(items)}, true
	case luascript.KindTable:
		if depth >= MaxEventPayloadDepth {
			return EventValue{}, false
		}
		length := value.TableLen()
		if length == 0 {
			return EventValue{kind: EventValueTable, arena: arena}, true
		}
		savedValues := len(arena.values)
		savedFields := len(arena.fields)
		start := len(arena.fields)
		arena.fields = slices.Grow(arena.fields, length)[:start+length]
		index := 0
		for key, item := range value.TableEntries() {
			if !utf8.ValidString(key) {
				arena.values = arena.values[:savedValues]
				arena.fields = arena.fields[:savedFields]
				return EventValue{}, false
			}
			element, ok := arena.appendValue(item, depth+1)
			if !ok {
				arena.values = arena.values[:savedValues]
				arena.fields = arena.fields[:savedFields]
				return EventValue{}, false
			}
			arena.fields[start+index] = EventField{Key: key, Value: element}
			index++
		}
		return EventValue{kind: EventValueTable, arena: arena, start: start, length: index}, true
	default:
		return EventValue{}, false
	}
}

func emitActionDoc() LuaActionDoc {
	return LuaActionDoc{
		Name:    luaEmitActionName,
		Channel: LuaEventsChannel,
		Parameters: []LuaFunctionParamDoc{
			{
				Name: "name",
				Type: "string",
				Description: fmt.Sprintf(
					"Non-empty valid UTF-8 event name of at most %d bytes.",
					MaxEventNameBytes,
				),
			},
			{
				Name:        "payload",
				Type:        "any",
				Optional:    true,
				Description: "Optional JSON-compatible scalar, list, or table payload.",
			},
		},
		Returns:     "bool",
		Description: "Stages an event emitted if the leaf returns running or success; discarded on failure or fault.",
	}
}

// WithEventSink enables the engine-owned events channel on ctx.emit(name,
// payload) and routes every staged event to sink.
//
// The engine owns the whole contract: the action name, the event name rules
// (non-empty valid UTF-8 of at most MaxEventNameBytes bytes, no NUL byte), the
// payload conversion into JSON-compatible Go values, and the commit semantics.
// An event is staged as an intent, so it reaches sink in emission order only
// when the leaf returns Running or Success, and is discarded on Failure or any
// fault. ctx.emit returns false without staging anything when the name or the
// payload is rejected.
//
// Events reach sink while the tick is still running, so a sink must not tick a
// tree or mutate the blackboard it was handed. Bounding how many events one
// tick may accumulate is the host's own policy.
func (bridge *LuaBridge[B, E]) WithEventSink(sink func(env E, event Event)) *LuaBridge[B, E] {
	if sink == nil {
		panic("bt: LuaBridge.WithEventSink requires a non-nil sink")
	}
	bridge.actions[luaEmitActionName] = luaActionBinding[B, E]{
		doc:   emitActionDoc(),
		probe: luascript.Bool(false),
		fn: func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error) {
			name, argErr := call.ArgString(0)
			if argErr != nil || !validEventName(name) {
				return luascript.Bool(false), nil
			}
			var payload any
			var ok bool
			if view, isTable := call.TableArg(1); isTable {
				payload, ok = luaTableViewToEventPayload(view, 0)
			} else {
				payload, ok = luaValueToEventPayload(call.Arg(1), 0)
			}
			if !ok {
				return luascript.Bool(false), nil
			}
			stageValueIntent(&session.intents, Event{Name: name, Payload: payload}, sink)
			return luascript.Bool(true), nil
		},
	}
	return bridge
}

// WithEventViewSink enables the engine-owned events channel on ctx.emit(name,
// payload) and routes every staged event synchronously to sink as a zero-alloc
// EventView backed by session-owned reusable buffers.
//
// It shares the exact same name validation, payload rules, API metadata, and
// commit/rollback semantics as WithEventSink, but avoids allocating a map[string]any
// or boxing scalar values when the sink consumes the event synchronously. Call
// event.ToEvent() if the host needs to retain a detached Event after sink returns.
func (bridge *LuaBridge[B, E]) WithEventViewSink(sink func(env E, event EventView)) *LuaBridge[B, E] {
	if sink == nil {
		panic("bt: LuaBridge.WithEventViewSink requires a non-nil sink")
	}
	bridge.actions[luaEmitActionName] = luaActionBinding[B, E]{
		doc:   emitActionDoc(),
		probe: luascript.Bool(false),
		fn: func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error) {
			name, argErr := call.ArgString(0)
			if argErr != nil || !validEventName(name) {
				return luascript.Bool(false), nil
			}
			var payload EventValue
			var ok bool
			if view, isTable := call.TableArg(1); isTable {
				payload, ok = session.eventArena.appendTableView(view, 0)
			} else {
				payload, ok = session.eventArena.appendValue(call.Arg(1), 0)
			}
			if !ok {
				return luascript.Bool(false), nil
			}
			stageValueIntent(&session.intents, EventView{Name: name, Payload: payload}, sink)
			return luascript.Bool(true), nil
		},
	}
	return bridge
}

// validEventName reports whether name is a staging-eligible event name. Names
// cross into JSON reports and host sinks, so they must be bounded, non-empty,
// valid UTF-8, and free of NUL bytes.
func validEventName(name string) bool {
	if name == "" || len(name) > MaxEventNameBytes {
		return false
	}
	if strings.ContainsRune(name, 0) {
		return false
	}
	return utf8.ValidString(name)
}

// luaTableViewToEventPayload converts a zero-copy Lua TableView into a
// JSON-compatible Go slice or map without first decoding it into a detached
// luascript.Value table.
func luaTableViewToEventPayload(view luascript.TableView, depth int) (any, bool) {
	if depth >= MaxEventPayloadDepth {
		return nil, false
	}
	length := view.Len()
	if length == 0 {
		return map[string]any{}, true
	}
	if view.SeqLen() == length {
		converted := make([]any, length)
		for index := range length {
			var element any
			var ok bool
			if childView, isTable := view.TableIndex(int64(index + 1)); isTable {
				element, ok = luaTableViewToEventPayload(childView, depth+1)
			} else {
				raw, _ := view.GetIndex(int64(index + 1))
				element, ok = luaValueToEventPayload(raw, depth+1)
			}
			if !ok {
				return nil, false
			}
			converted[index] = element
		}
		return converted, true
	}
	converted := make(map[string]any, length)
	valid := true
	view.ForEach(func(key, item luascript.Value) bool {
		keyStr, isString := key.AsString()
		if !isString || !utf8.ValidString(keyStr) {
			valid = false
			return false
		}
		element, ok := luaValueToEventPayload(item, depth+1)
		if !ok {
			valid = false
			return false
		}
		converted[keyStr] = element
		return true
	})
	if !valid {
		return nil, false
	}
	return converted, true
}

// luaValueToEventPayload converts a Lua event payload into a JSON-compatible Go
// value, reporting false for any value the engine will not represent: a handle,
// a function, a non-finite number, a string that is not valid UTF-8, or nesting
// deeper than MaxEventPayloadDepth.
func luaValueToEventPayload(value luascript.Value, depth int) (any, bool) {
	switch value.Kind() {
	case luascript.KindNil:
		return nil, true
	case luascript.KindBool:
		flag, _ := value.AsBool()
		return flag, true
	case luascript.KindInt:
		number, _ := value.AsInt()
		return number, true
	case luascript.KindFloat:
		number, _ := value.AsFloat()
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, false
		}
		return number, true
	case luascript.KindString:
		text, _ := value.AsString()
		if !utf8.ValidString(text) {
			return nil, false
		}
		return text, true
	case luascript.KindList:
		if depth >= MaxEventPayloadDepth {
			return nil, false
		}
		items, _ := value.AsList()
		converted := make([]any, len(items))
		for index, item := range items {
			element, ok := luaValueToEventPayload(item, depth+1)
			if !ok {
				return nil, false
			}
			converted[index] = element
		}
		return converted, true
	case luascript.KindTable:
		if depth >= MaxEventPayloadDepth {
			return nil, false
		}
		converted := make(map[string]any, value.TableLen())
		for key, item := range value.TableEntries() {
			if !utf8.ValidString(key) {
				return nil, false
			}
			element, ok := luaValueToEventPayload(item, depth+1)
			if !ok {
				return nil, false
			}
			converted[key] = element
		}
		return converted, true
	default:
		return nil, false
	}
}

// channelDocs lists every named side-effect channel the registered actions
// stage onto, with the actions that feed each one.
func (bridge *LuaBridge[B, E]) channelDocs() []LuaChannelDoc {
	byChannel := make(map[string][]string)
	for _, name := range sortedKeys(bridge.actions) {
		channel := bridge.actions[name].doc.Channel
		if channel == "" {
			continue
		}
		actionName := bridge.actions[name].doc.Name
		if actionName == "" {
			actionName = name
		}
		byChannel[channel] = append(byChannel[channel], actionName)
	}
	if len(byChannel) == 0 {
		return nil
	}
	docs := make([]LuaChannelDoc, 0, len(byChannel))
	for _, channel := range sortedKeys(byChannel) {
		actions := byChannel[channel]
		slices.Sort(actions)
		docs = append(docs, LuaChannelDoc{
			Name:        channel,
			Description: channelDescription(channel),
			Actions:     actions,
		})
	}
	return docs
}

// channelDescription documents the engine-owned channels. A host channel is
// described by the actions that stage onto it.
func channelDescription(channel string) string {
	if channel == LuaEventsChannel {
		return "Engine-owned event channel. Events are staged in emission order and " +
			"delivered to the host event sink only when the leaf returns running or success."
	}
	return ""
}
