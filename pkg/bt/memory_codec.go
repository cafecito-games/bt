// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"

	"github.com/cafecito-games/luascript/pkg/luascript"
)

// MemoryCodec describes a host-defined memory value type whose values are held
// as T. Register it with LuaBridge.RegisterMemoryCodec, which takes care of
// boxing T into a MemoryValue and back. Implement MemoryTypeCodec directly only
// to control the stored representation.
//
// Go code seeds or replaces a stored value with CustomMemoryValue(Type, value),
// where value must be a T. A stored value of any other type reads as nil in Lua.
type MemoryCodec[B, E, T any] struct {
	// Type is the unique memory value type name, such as "entity_ref". Required.
	Type MemoryValueType
	// Description documents the type in machine-readable API metadata.
	Description string
	// LuaType optionally names the Lua type the values present as, such as
	// "string". When empty, generated definitions accept any value.
	LuaType string
	// ToLua converts a stored value for a leaf. Returning false yields nil, for
	// example when a stored entity reference is no longer live. Required.
	ToLua func(session *LuaSession[B, E], value T) (luascript.Value, bool)
	// FromLua validates and converts a value a leaf writes. Returning false
	// refuses the write without mutating. Required.
	FromLua func(session *LuaSession[B, E], value luascript.Value) (T, bool)
	// ParseDefault converts the JSON primitive a key declares as its default,
	// once, while the tree or leaf compiles. Nil forbids static defaults.
	ParseDefault func(value MemoryValue) (T, error)
}

// RegisterMemoryCodec registers a custom memory value type held as T.
func (bridge *LuaBridge[B, E]) RegisterMemoryCodec[T any](codec MemoryCodec[B, E, T]) error {
	if codec.ToLua == nil || codec.FromLua == nil {
		return fmt.Errorf("bt: memory type %q codec requires both ToLua and FromLua", codec.Type)
	}
	adapter := typedMemoryCodec[B, E, T]{codec: codec}
	if codec.LuaType != "" {
		return bridge.RegisterMemoryType(namedMemoryCodec[B, E, T]{adapter})
	}
	return bridge.RegisterMemoryType(adapter)
}

// memoryDefaultNormalizer lets a codec replace a declared default with the
// representation its own ToLua reads.
type memoryDefaultNormalizer interface {
	normalizeDefault(value *MemoryValue) (*MemoryValue, error)
}

type typedMemoryCodec[B, E, T any] struct {
	codec MemoryCodec[B, E, T]
}

func (adapter typedMemoryCodec[B, E, T]) Type() MemoryValueType { return adapter.codec.Type }

func (adapter typedMemoryCodec[B, E, T]) AllowsStaticDefault() bool {
	return adapter.codec.ParseDefault != nil
}

func (adapter typedMemoryCodec[B, E, T]) Description() string { return adapter.codec.Description }

func (adapter typedMemoryCodec[B, E, T]) ValidateDefault(value *MemoryValue) error {
	_, err := adapter.normalizeDefault(value)
	return err
}

func (adapter typedMemoryCodec[B, E, T]) normalizeDefault(value *MemoryValue) (*MemoryValue, error) {
	if value == nil {
		return nil, nil
	}
	if adapter.codec.ParseDefault == nil {
		return nil, fmt.Errorf("%s memory keys cannot declare a static default value", adapter.codec.Type)
	}
	parsed, err := adapter.codec.ParseDefault(*value)
	if err != nil {
		return nil, err
	}
	return CustomMemoryValue(adapter.codec.Type, parsed), nil
}

func (adapter typedMemoryCodec[B, E, T]) ToLua(session *LuaSession[B, E], value MemoryValue) (luascript.Value, bool) {
	typed, isExpected := value.CustomValue.(T)
	if !isExpected {
		return luascript.Nil(), false
	}
	return adapter.codec.ToLua(session, typed)
}

func (adapter typedMemoryCodec[B, E, T]) FromLua(session *LuaSession[B, E], value luascript.Value) (MemoryValue, bool) {
	typed, accepted := adapter.codec.FromLua(session, value)
	if !accepted {
		return MemoryValue{}, false
	}
	return MemoryValue{Type: adapter.codec.Type, CustomValue: typed}, true
}

// namedMemoryCodec adds LuaTypeNamer only when the host names a Lua type,
// because implementing it at all marks the type as statically known.
type namedMemoryCodec[B, E, T any] struct {
	typedMemoryCodec[B, E, T]
}

func (adapter namedMemoryCodec[B, E, T]) LuaType() string { return adapter.codec.LuaType }
