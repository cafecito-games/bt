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
		doc: LuaActionDoc{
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
		},
		probe: luascript.Bool(false),
		fn: func(session *LuaSession[B, E], call *HostCall) (luascript.Value, error) {
			name, argErr := call.ArgString(0)
			if argErr != nil || !validEventName(name) {
				return luascript.Bool(false), nil
			}
			payload, ok := luaValueToEventPayload(call.Arg(1), 0)
			if !ok {
				return luascript.Bool(false), nil
			}
			event := Event{Name: name, Payload: payload}
			session.StageIntent(func(env E) {
				sink(env, event)
			})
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
		fields, _ := value.AsTable()
		converted := make(map[string]any, len(fields))
		for key, item := range fields {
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
