// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

type codecMood string

func moodCodec() bt.MemoryCodec[bt.Empty, bt.Empty, codecMood] {
	valid := func(mood codecMood) bool { return mood == "calm" || mood == "angry" }
	return bt.MemoryCodec[bt.Empty, bt.Empty, codecMood]{
		Type:        "mood",
		Description: "Closed mood vocabulary.",
		LuaType:     "string",
		ToLua: func(_ *bt.LuaSession[bt.Empty, bt.Empty], mood codecMood) (luascript.Value, bool) {
			return luascript.String("mood:" + string(mood)), valid(mood)
		},
		FromLua: func(_ *bt.LuaSession[bt.Empty, bt.Empty], value luascript.Value) (codecMood, bool) {
			raw, isString := value.AsString()
			return codecMood(raw), isString && valid(codecMood(raw))
		},
		ParseDefault: func(value bt.MemoryValue) (codecMood, error) {
			if !valid(codecMood(value.StringValue)) {
				return "", errors.New("unknown mood")
			}
			return codecMood(value.StringValue), nil
		},
	}
}

func compileMoodTree(t *testing.T, codec bt.MemoryCodec[bt.Empty, bt.Empty, codecMood], declaration string, source string) (*bt.TreeSet[bt.Empty, bt.Empty, bt.Empty], error) {
	t.Helper()
	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
	require.NoError(t, bridge.RegisterMemoryCodec(codec))
	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)
	return registry.CompileTreeSet(
		map[string][]byte{"mood.json": []byte(
			`{"schema_version":1,"name":"mood","shared_blackboard_keys":[` + declaration + `],"root":{"type":"lua:mood"}}`)},
		bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{{
			Type: "lua:mood", APIVersion: bt.LuaLeafAPIVersion, Source: []byte(source),
		}}})
}

func TestMemoryCodecRoundTrip(t *testing.T) {
	t.Parallel()

	const declaration = `{"name":"mood","type":"mood","default":"calm"}`
	set, err := compileMoodTree(t, moodCodec(), declaration, `
return function(ctx)
	local memory = ctx.blackboard
	if ctx.tick == 1 then
		if memory.get("mood") ~= "mood:calm" then error("default skipped the codec") end
		if memory.set("mood", "bored") then error("accepted an unknown mood") end
		if memory.set("mood", 3) then error("accepted a number") end
		if not memory.set("mood", "angry") then error("refused a valid mood") end
	elseif ctx.tick == 2 then
		if memory.get("mood") ~= "mood:angry" then error("lost the write") end
	elseif memory.get("mood") ~= nil then
		error("exposed a value that is not a mood")
	end
	return "success"
end`)
	require.NoError(t, err)

	// The published declaration keeps the JSON default, so it serializes.
	keys, err := set.SharedBlackboardKeys("mood")
	require.NoError(t, err)
	encoded, err := json.Marshal(keys)
	require.NoError(t, err)
	assert.JSONEq(t, "["+declaration+"]", string(encoded))

	runtime, err := bt.NewLuaRuntime(bt.DefaultLuaLimits())
	require.NoError(t, err)
	blackboard := &bt.Blackboard[bt.Empty]{}
	root := set.MustBuild("mood", bt.Empty{})
	run := func(number int64) {
		t.Helper()
		status := root.Tick(&bt.Tick[bt.Empty, bt.Empty]{Number: number, Blackboard: blackboard, Lua: runtime})
		require.Equal(t, bt.Success, status, "%v", runtime.Faults())
	}
	run(1)
	stored, present := blackboard.GetSharedValue("mood")
	require.True(t, present)
	assert.Equal(t, *bt.CustomMemoryValue("mood", codecMood("angry")), stored)
	run(2)
	blackboard.SetSharedValue("mood", *bt.CustomMemoryValue("mood", 12))
	run(3)
}

func TestMemoryCodecStaticDefaults(t *testing.T) {
	t.Parallel()

	const source = `return function() return "success" end`
	var declarationError *bt.MemoryDeclarationError
	_, err := compileMoodTree(t, moodCodec(), `{"name":"mood","type":"mood","default":"bored"}`, source)
	require.ErrorAs(t, err, &declarationError)
	assert.Contains(t, err.Error(), "unknown mood")

	withoutDefaults := moodCodec()
	withoutDefaults.ParseDefault = nil
	_, err = compileMoodTree(t, withoutDefaults, `{"name":"mood","type":"mood","default":"calm"}`, source)
	require.ErrorAs(t, err, &declarationError)
	assert.Contains(t, err.Error(), "cannot declare a static default")
}

func TestMemoryCodecRegistration(t *testing.T) {
	t.Parallel()

	bridge := bt.MustNewLuaBridge[bt.Empty, bt.Empty]()
	incomplete := moodCodec()
	incomplete.FromLua = nil
	require.ErrorContains(t, bridge.RegisterMemoryCodec(incomplete), "requires both")
	require.NoError(t, bridge.RegisterMemoryCodec(moodCodec()))
	require.ErrorContains(t, bridge.RegisterMemoryCodec(moodCodec()), "already registered")

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().SetLuaBridge(bridge)
	spec, err := registry.LuaLeafAPIMetadata()
	require.NoError(t, err)
	last := spec.MemoryValueTypes[len(spec.MemoryValueTypes)-1]
	assert.Equal(t, bt.MemoryValueTypeDoc{
		Type: "mood", AllowsStaticDefault: true, Description: "Closed mood vocabulary.", LuaType: "string",
	}, last)
}
