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

func TestHostCallTableArgAndLuaRecordTableView(t *testing.T) {
	t.Parallel()

	// Nil HostCall returns zero TableView and false.
	var nilCall *bt.HostCall
	view, ok := nilCall.TableArg(0)
	assert.False(t, ok)
	assert.False(t, view.Valid())

	// Zero TableView fails validation cleanly.
	_, err := bt.LuaRecordTableView(luascript.TableView{}, "SignalRequest", nil)
	var recordErr *bt.LuaRecordError
	require.ErrorAs(t, err, &recordErr)
	assert.Equal(t, "SignalRequest", recordErr.Class)
	assert.Contains(t, recordErr.Reason, "expected a table")

	// Value-backed LuaRecord does not expose a TableView.
	valueRecord, err := bt.LuaRecordFields(luascript.Table(nil), "Empty", nil)
	require.NoError(t, err)
	_, hasView := valueRecord.TableView()
	assert.False(t, hasView)

	// Error helpers format expected messages.
	require.ErrorAs(t, bt.LuaRecordExpectedTableError("Req", luascript.Int(1)), &recordErr)
	assert.Equal(t, "bt: Req: expected a table, got integer", recordErr.Error())
	require.ErrorAs(t, bt.LuaRecordTypeError("Req", "name", "a string", luascript.Bool(true)), &recordErr)
	assert.Equal(t, "bt: Req.name: expected a string, got boolean", recordErr.Error())
	require.ErrorAs(t, bt.LuaRecordIntRangeError("Req", "range", 999, 0, 100), &recordErr)
	assert.Equal(t, "bt: Req.range: integer 999 is outside [0, 100]", recordErr.Error())
	require.NoError(t, bt.LuaRecordCheckFiniteFloat("Req", "ratio", 1.5))
	require.ErrorAs(t, bt.LuaRecordCheckFiniteFloat("Req", "ratio", math.NaN()), &recordErr)
	assert.Contains(t, recordErr.Reason, "finite number")

	declared := []bt.LuaFieldDoc{
		{Name: "stance", Type: "string"},
		{Name: "range", Type: "int32", Nullable: true},
	}

	bridge, err := bt.NewLuaBridge[bt.Empty, bt.Empty]()
	require.NoError(t, err)

	var observedStance string
	var observedRange int64
	var observedLen int
	var observedEntries map[string]luascript.Value
	bridge.Query(
		"inspect_view",
		bt.LuaFunctionDoc{
			Parameters: []bt.LuaFunctionParamDoc{{Name: "request", Type: "table"}},
			Returns:    "bool",
		},
		luascript.Bool(false),
		func(_ *bt.LuaSession[bt.Empty, bt.Empty], call *bt.HostCall) (luascript.Value, error) {
			if _, negOK := call.TableArg(-1); negOK {
				return luascript.Nil(), fmt.Errorf("negative index must fail")
			}
			record, recordErr := call.ArgRecordFields(0, "SignalRequest", declared)
			if recordErr != nil {
				return luascript.Nil(), recordErr
			}
			tableView, isView := record.TableView()
			if !isView || !tableView.Valid() {
				return luascript.Nil(), fmt.Errorf("expected valid TableView")
			}
			observedLen = record.Len()
			observedEntries = maps.Collect(record.Entries())
			observedStance, _ = tableView.String("stance")
			observedRange, _ = tableView.Int("range")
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

	// Valid table populates fields via zero-copy TableView.
	status, faults := runLeaf(`
return function(ctx)
	if ctx.inspect_view({ stance = "advance", range = 12 }) then
		return "success"
	end
	return "failure"
end
`)
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	assert.Equal(t, 2, observedLen)
	assert.Equal(t, "advance", observedStance)
	assert.Equal(t, int64(12), observedRange)
	assert.Equal(t, map[string]luascript.Value{
		"stance": luascript.String("advance"),
		"range":  luascript.Int(12),
	}, observedEntries)

	// Empty table is accepted.
	status, faults = runLeaf(`
return function(ctx)
	if ctx.inspect_view({}) then
		return "success"
	end
	return "failure"
end
`)
	assert.Equal(t, bt.Success, status)
	assert.Empty(t, faults)
	assert.Equal(t, 0, observedLen)

	// Non-table argument is rejected.
	status, faults = runLeaf(`
return function(ctx)
	ctx.inspect_view("not-a-table")
	return "success"
end
`)
	assert.Equal(t, bt.Failure, status)
	require.Len(t, faults, 1)
	assert.Contains(t, faults[0].Detail, "expected a table, got string")

	// Sequence list is rejected as a list.
	status, faults = runLeaf(`
return function(ctx)
	ctx.inspect_view({ 1, 2 })
	return "success"
end
`)
	assert.Equal(t, bt.Failure, status)
	require.Len(t, faults, 1)
	assert.Contains(t, faults[0].Detail, "expected a table, got list")

	// Mixed integer and string keys are rejected.
	status, faults = runLeaf(`
return function(ctx)
	ctx.inspect_view({ [1] = "x", stance = "hold" })
	return "success"
end
`)
	assert.Equal(t, bt.Failure, status)
	require.Len(t, faults, 1)
	assert.Contains(t, faults[0].Detail, "expected string keys")

	// Multiple unknown keys report the lexicographically smallest key.
	status, faults = runLeaf(`
return function(ctx)
	ctx.inspect_view({ zeta = 1, alpha = 2 })
	return "success"
end
`)
	assert.Equal(t, bt.Failure, status)
	require.Len(t, faults, 1)
	assert.Contains(t, faults[0].Detail, "SignalRequest.alpha")
}
