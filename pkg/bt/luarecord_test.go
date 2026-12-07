// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"fmt"
	"maps"
	"math"
	"testing"

	"github.com/cafecito-games/luascript/pkg/luascript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

func TestLuaRecordFieldsReadsTableWithoutCloning(t *testing.T) {
	t.Parallel()

	declared := []bt.LuaFieldDoc{
		{Name: "stance", Type: "string"},
		{Name: "range", Type: "int32", Nullable: true},
	}

	table := luascript.Table(map[string]luascript.Value{
		"stance": luascript.String("defend"),
		"range":  luascript.Int(12),
	})

	record, err := bt.LuaRecordFields(table, "SignalRequest", declared)
	require.NoError(t, err)
	assert.Equal(t, 2, record.Len())

	stanceValue, present := record.Get("stance")
	require.True(t, present)
	stance, err := bt.LuaRecordString("SignalRequest", "stance", stanceValue)
	require.NoError(t, err)
	assert.Equal(t, "defend", stance)

	rangeValue, present := record.Get("range")
	require.True(t, present)
	rangeInt, err := bt.LuaRecordInt("SignalRequest", "range", rangeValue, 0, 100)
	require.NoError(t, err)
	assert.Equal(t, int64(12), rangeInt)

	_, present = record.Get("missing")
	assert.False(t, present)

	seen := maps.Collect(record.Entries())
	assert.Equal(t, map[string]luascript.Value{
		"stance": luascript.String("defend"),
		"range":  luascript.Int(12),
	}, seen)
}

func TestLuaRecordFieldsAcceptsEmptyAndFrozenTables(t *testing.T) {
	t.Parallel()

	declared := []bt.LuaFieldDoc{{Name: "id", Type: "string", Nullable: true}}

	emptyRecord, err := bt.LuaRecordFields(luascript.Table(nil), "Filter", declared)
	require.NoError(t, err)
	assert.Equal(t, 0, emptyRecord.Len())

	frozen := luascript.FrozenTable(map[string]luascript.Value{
		"id": luascript.String("burn"),
	})
	frozenRecord, err := bt.LuaRecordFields(frozen, "Filter", declared)
	require.NoError(t, err)
	assert.Equal(t, 1, frozenRecord.Len())
	idValue, present := frozenRecord.Get("id")
	require.True(t, present)
	id, err := bt.LuaRecordString("Filter", "id", idValue)
	require.NoError(t, err)
	assert.Equal(t, "burn", id)
}

func TestLuaRecordFieldsHandlesLargeDeclaredFieldList(t *testing.T) {
	t.Parallel()

	declared := make([]bt.LuaFieldDoc, 24)
	for index := range declared {
		declared[index] = bt.LuaFieldDoc{Name: fmt.Sprintf("field_%02d", index), Type: "int64"}
	}

	valid := luascript.Table(map[string]luascript.Value{
		"field_00": luascript.Int(1),
		"field_23": luascript.Int(2),
	})
	record, err := bt.LuaRecordFields(valid, "WideRecord", declared)
	require.NoError(t, err)
	assert.Equal(t, 2, record.Len())

	invalid := luascript.Table(map[string]luascript.Value{
		"field_00": luascript.Int(1),
		"extra":    luascript.Int(9),
	})
	_, err = bt.LuaRecordFields(invalid, "WideRecord", declared)
	var recordErr *bt.LuaRecordError
	require.ErrorAs(t, err, &recordErr)
	assert.Equal(t, "WideRecord", recordErr.Class)
	assert.Equal(t, "extra", recordErr.Field)
}

func TestLuaRecordFieldsRejectsNonTablesAndUnknownKeys(t *testing.T) {
	t.Parallel()

	declared := []bt.LuaFieldDoc{
		{Name: "stance", Type: "string"},
		{Name: "range", Type: "int32"},
	}

	for _, nonTable := range []struct {
		name  string
		value luascript.Value
	}{
		{name: "nil", value: luascript.Nil()},
		{name: "string", value: luascript.String("defend")},
		{name: "int", value: luascript.Int(3)},
		{name: "list", value: luascript.List([]luascript.Value{luascript.Int(1)})},
	} {
		t.Run(nonTable.name, func(t *testing.T) {
			t.Parallel()
			_, err := bt.LuaRecordFields(nonTable.value, "SignalRequest", declared)
			var recordErr *bt.LuaRecordError
			require.ErrorAs(t, err, &recordErr)
			assert.Equal(t, "SignalRequest", recordErr.Class)
			assert.Empty(t, recordErr.Field)
			assert.Contains(t, recordErr.Reason, "expected a table")
		})
	}

	// Multiple unknown keys always report the lexicographically smallest key.
	multipleUnknown := luascript.Table(map[string]luascript.Value{
		"stance": luascript.String("hold"),
		"zeta":   luascript.Int(1),
		"alpha":  luascript.Int(2),
	})
	_, err := bt.LuaRecordFields(multipleUnknown, "SignalRequest", declared)
	var recordErr *bt.LuaRecordError
	require.ErrorAs(t, err, &recordErr)
	assert.Equal(t, "SignalRequest", recordErr.Class)
	assert.Equal(t, "alpha", recordErr.Field)
	assert.Contains(t, recordErr.Reason, "range, stance")

	// An empty-string key is rejected when not declared.
	emptyKey := luascript.Table(map[string]luascript.Value{
		"": luascript.Int(1),
	})
	_, err = bt.LuaRecordFields(emptyKey, "SignalRequest", declared)
	require.ErrorAs(t, err, &recordErr)
	assert.Equal(t, "SignalRequest", recordErr.Class)
	assert.Empty(t, recordErr.Field)
	assert.Contains(t, recordErr.Reason, "no such field")

	// No declared fields reports "(none)".
	_, err = bt.LuaRecordFields(luascript.Table(map[string]luascript.Value{"x": luascript.Int(1)}), "EmptyRecord", nil)
	require.ErrorAs(t, err, &recordErr)
	assert.Contains(t, recordErr.Reason, "(none)")
}

func TestLuaRecordScalarDecodersAndMissing(t *testing.T) {
	t.Parallel()

	err := bt.LuaRecordMissing("SignalRequest", "stance")
	var recordErr *bt.LuaRecordError
	require.ErrorAs(t, err, &recordErr)
	assert.Equal(t, "bt: SignalRequest.stance: required, and the table omits it", err.Error())

	flag, err := bt.LuaRecordBool("Record", "active", luascript.Bool(true))
	require.NoError(t, err)
	assert.True(t, flag)
	_, err = bt.LuaRecordBool("Record", "active", luascript.Int(1))
	require.ErrorAs(t, err, &recordErr)

	_, err = bt.LuaRecordInt("Record", "count", luascript.Int(200), 0, 100)
	require.ErrorAs(t, err, &recordErr)
	assert.Contains(t, recordErr.Reason, "outside [0, 100]")

	fromInt, err := bt.LuaRecordFloat("Record", "ratio", luascript.Int(5))
	require.NoError(t, err)
	assert.InDelta(t, 5.0, fromInt, 0)

	_, err = bt.LuaRecordFloat("Record", "ratio", luascript.Float(math.NaN()))
	require.ErrorAs(t, err, &recordErr)
	_, err = bt.LuaRecordFloat("Record", "ratio", luascript.Float(math.Inf(1)))
	require.ErrorAs(t, err, &recordErr)
}

func TestHostCallArgRecordFieldsValidatesArgument(t *testing.T) {
	t.Parallel()

	declared := []bt.LuaFieldDoc{
		{Name: "stance", Type: "string"},
	}

	bridge, err := bt.NewLuaBridge[bt.Empty, bt.Empty]()
	require.NoError(t, err)

	var observedStance string
	bridge.Query(
		"check_signal",
		bt.LuaFunctionDoc{
			Parameters: []bt.LuaFunctionParamDoc{{Name: "request", Type: "table"}},
			Returns:    "bool",
		},
		luascript.Bool(false),
		func(_ *bt.LuaSession[bt.Empty, bt.Empty], call *bt.HostCall) (luascript.Value, error) {
			record, recordErr := call.ArgRecordFields(0, "SignalRequest", declared)
			if recordErr != nil {
				return luascript.Nil(), recordErr
			}
			member, present := record.Get("stance")
			if !present || member.IsNil() {
				return luascript.Nil(), bt.LuaRecordMissing("SignalRequest", "stance")
			}
			stance, stringErr := bt.LuaRecordString("SignalRequest", "stance", member)
			if stringErr != nil {
				return luascript.Nil(), stringErr
			}
			observedStance = stance
			return luascript.Bool(true), nil
		},
	)

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	registry.SetLuaBridge(bridge)

	runLeaf := func(source string) (bt.Status, []bt.LuaFault) {
		treeSet, compileErr := registry.CompileTreeSet(
			map[string][]byte{"tree.json": []byte(`{
				"schema_version": 1,
				"name": "tree",
				"root": { "type": "lua:leaf" }
			}`)},
			bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{{
				Type:       "lua:leaf",
				APIVersion: bt.LuaLeafAPIVersion,
				Source:     []byte(source),
			}}},
		)
		require.NoError(t, compileErr)
		runtime, runtimeErr := bt.NewLuaRuntime(bt.DefaultLuaLimits())
		require.NoError(t, runtimeErr)
		status := treeSet.MustBuild("tree", bt.Empty{}).Tick(&bt.Tick[bt.Empty, bt.Empty]{
			Number:     1,
			Blackboard: &bt.Blackboard[bt.Empty]{},
			Lua:        runtime,
		})
		return status, runtime.Faults()
	}

	status, faults := runLeaf(`
return function(ctx, args)
	if ctx.check_signal({ stance = "hold" }) then
		return "success"
	end
	return "failure"
end
`)
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	assert.Equal(t, "hold", observedStance)

	status, faults = runLeaf(`
return function(ctx, args)
	ctx.check_signal({ unknown = 1 })
	return "success"
end
`)
	assert.Equal(t, bt.Failure, status)
	require.Len(t, faults, 1)
	assert.Contains(t, faults[0].Detail, "argument #1")
	assert.Contains(t, faults[0].Detail, "SignalRequest.unknown")
}

func BenchmarkLuaRecordFields(b *testing.B) {
	declared := []bt.LuaFieldDoc{
		{Name: "stance", Type: "string"},
		{Name: "range", Type: "int32", Nullable: true},
		{Name: "wound", Type: "table", Nullable: true},
	}
	table := luascript.Table(map[string]luascript.Value{
		"stance": luascript.String("defend"),
		"range":  luascript.Int(12),
	})

	b.ReportAllocs()
	for b.Loop() {
		record, err := bt.LuaRecordFields(table, "SignalRequest", declared)
		if err != nil {
			b.Fatal(err)
		}
		if _, present := record.Get("stance"); !present {
			b.Fatal("expected stance")
		}
	}
}
