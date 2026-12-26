// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnalyzeRejectsPromotedMethods(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/badembed", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "promotes its methods")
}

func TestAnalyzeRejectsUndocumentedMember(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/undocumented", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no doc comment")

	// The same package analyzes once documentation is not required.
	surface, err := Analyze("testdata/undocumented", "", false)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)
	assert.Len(t, surface.Groups[0].Members, 1)
}

func TestAnalyzeRejectsLuaNameCollision(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/collision", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "both map to Lua name")
}

func TestAnalyzeRejectsGenericMethod(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/genericmethod", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Queries.Closest declares type parameters")
}

func TestAnalyzeSkipsUnexportedMethods(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/goodsurface", "", true)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)
	require.Len(t, surface.Groups[0].Members, 1)
	assert.Equal(t, "distance", surface.Groups[0].Members[0].LuaName)
	assert.Equal(t, KindQuery, surface.Groups[0].Kind)
}

func TestAnalyzeRejectsActionThatDoesNotStage(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/unstagedaction", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot stage a host mutation")
	assert.Contains(t, err.Error(), "breaking rollback")
}

func TestAnalyzeRejectsActionGroupHoldingTheEnvironment(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/envfield", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "holds the host environment")
}

func TestAnalyzeRejectsHandleAfterLuaParameter(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/handleorder", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must come first")
}

func TestAnalyzeRejectsChargingFromAField(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/fieldbudget", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot charge")
}

func TestAnalyzeRejectsBlackboardGroupHoldingTheBlackboard(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/bbdirect", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "holds the host blackboard")
	assert.Contains(t, err.Error(), "without marking it dirty")
}

func TestAnalyzeToleratesReferencesToPendingGeneratedSymbols(t *testing.T) {
	t.Parallel()

	// A host wires up RegisterQueries before the generated file declaring it
	// exists. Refusing that would make the first generation impossible.
	surface, err := Analyze("testdata/bootstrap", "", true)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)
	assert.Equal(t, "Queries", surface.Groups[0].GoName)
}

func TestAnalyzeRejectsAHandleWrappingAScalar(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/badhandle", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "which only wraps a struct the surface projects")
}

func TestEmitRejectsAListInsideATableALeafAuthors(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/listliteral", "", true)
	require.NoError(t, err, "the shape is analyzable; only decoding it is not")

	_, err = Emit(surface)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is a list of Tag inside a table a leaf authors")
	assert.Contains(t, err.Error(), "bt.Handle[Filter]")
}

func TestAnalyzeRejectsARequiredParameterAfterAnOptionalOne(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/optionalorder", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "every optional parameter must come last")
}

func TestAnalyzeOverridesARecordClassName(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/classoverride", "", true)
	require.NoError(t, err)

	classes := map[string]string{}
	for _, record := range surface.Records {
		classes[record.GoName] = record.Class
	}
	assert.Equal(t, map[string]string{
		"LuaTarget": "Target",
		"LuaStep":   "Step",
		"LuaTag":    "Tag",
		"LuaFilter": "Filter",
	}, classes, "the Go name stays as written; only the class moves")

	for _, record := range surface.Records {
		assert.NotContains(t, record.Description, "bt:class",
			"%s leaks the directive into its hover documentation", record.GoName)
	}
}

func TestEmitRendersAnOverriddenRecordClassEverywhereItIsReached(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/classoverride", "", true)
	require.NoError(t, err)
	generated, err := Emit(surface)
	require.NoError(t, err)
	source := string(generated)

	// A field, a nullable field, a list element, a parameter, and a return.
	assert.Contains(t, source, `{Name: "step", Type: "table", Nullable: true, Description: `+
		`"The step the target has committed to, or nil when it stands at rest.", Class: "Step"`)
	assert.Contains(t, source, `{Name: "tags", Type: "list<table>", Nullable: false, Description: `+
		`"Every tag the target carries.", Class: "Tag"`)
	assert.Contains(t, source, `{Name: "filter", Type: "table", Nullable: false, Description: `+
		`"the tag a target must carry.", Class: "Filter"`)
	assert.Regexp(t, `ReturnClass: +"Target",`, source)

	// Generated Go identifiers stay derived from the Go type name, so an
	// override moves only the editor-facing surface.
	assert.Contains(t, source, "var luaTargetFields = []bt.LuaFieldDoc{")
	assert.NotContains(t, source, `Class: "LuaTarget"`)
	assert.NotRegexp(t, `ReturnClass: +"LuaTarget"`, source)
}

func TestAnalyzeRejectsAMalformedClassOverride(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/badclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "LuaTarget")
	assert.Contains(t, err.Error(), `//bt:class "lua_target"`)
}

func TestAnalyzeRejectsTwoRecordsClaimingOneClass(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/dupclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "both render as Lua class Target")
	assert.Contains(t, err.Error(), "traversal order")
}

func TestAnalyzeRejectsAClassCollidingWithAnEnumAlias(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/enumclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already the alias for enum TargetKind")
}

func TestAnalyzeRejectsAClassOverrideOnSomethingThatIsNotARecord(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/strayclass", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Queries declares //bt:class Lookups")
	assert.Contains(t, err.Error(), "does not project it as a record")
}

func TestAnalyzeReadsAnActionChannel(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/channels", "", true)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)

	channels := map[string]string{}
	for _, member := range surface.Groups[0].Members {
		channels[member.LuaName] = member.Channel
	}
	assert.Equal(t, map[string]string{
		"wander":   "movement",
		"chase":    "movement",
		"retreat":  "movement",
		"cast":     "cast",
		"dash":     "movement",
		"shout":    "",
		"set_home": "return_home",
	}, channels, "an action declares its own channel; omitting the directive declares none")

	for _, member := range surface.Groups[0].Members {
		assert.NotContains(t, member.Description, "bt:channel",
			"%s leaks the directive into its hover documentation", member.GoName)
	}
}

func TestEmitPublishesAnActionChannel(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/channels", "", true)
	require.NoError(t, err)
	generated, err := Emit(surface)
	require.NoError(t, err)
	source := string(generated)

	assert.Regexp(t, `Name: +"chase",\n\s+Channel: +"movement",`, source)
	assert.Regexp(t, `Name: +"cast",\n\s+Channel: +"cast",`, source)
	// The channel is independent of a //bt:name override.
	assert.Regexp(t, `Name: +"set_home",\n\s+Channel: +"return_home",`, source)

	// A directive written directly against a parameter documentation line is
	// still the member's, and leaks into neither the parameter's hover text nor
	// the member's.
	assert.Regexp(t, `Name: +"dash",\n\s+Channel: +"movement",`, source)
	assert.NotContains(t, source, "bt:channel")

	// An action without the directive carries no channel key at all, so a
	// surface that declares none regenerates unchanged.
	assert.Regexp(t, `Name: +"shout",\n\s+Returns: +"bool",`, source)
	assert.Equal(t, 6, strings.Count(source, "Channel:"),
		"a channel is emitted for each of the six actions that declares one, and for no other")
}

func TestAnalyzeRejectsAChannelOnAMemberThatDoesNotStage(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/channelonquery", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Queries.Reachable declares //bt:channel movement")
	assert.Contains(t, err.Error(), "only an action stages onto a channel")
}

func TestAnalyzeRejectsAMalformedChannel(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/badchannel", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Actions.Chase declares //bt:channel "Movement"`)
	assert.Contains(t, err.Error(), "[a-z][a-z0-9_]*")
}

func TestAnalyzeRejectsAHostActionOnTheEngineOwnedEventsChannel(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/eventschannel", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Actions.Announce declares //bt:channel events")
	assert.Contains(t, err.Error(), "the engine owns for ctx.emit")
}

func TestAnalyzeRejectsAChannelOnAType(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/channeltype", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Step declares //bt:channel movement")
	assert.Contains(t, err.Error(), "a type does not stage")
}

func TestAnalyzeRejectsAChannelOnAnActionThatCannotStage(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/channelunstaged", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not take a bt.Intents parameter")
}

func TestAnalyzeAllowsActionWithBlackboardWriter(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/actionbb", "", true)
	require.NoError(t, err)
	require.Len(t, surface.Groups, 1)

	group := surface.Groups[0]
	assert.Equal(t, KindAction, group.Kind)
	assert.Equal(t, "*World", group.EnvGoName)
	assert.Equal(t, "Squad", group.BlackboardGoName)
	require.Len(t, group.Members, 2)

	// Members are sorted by Go method name: Flee, Rally.
	assert.Equal(t, "Flee", group.Members[0].GoName)
	assert.True(t, group.Members[0].Stages)
	assert.False(t, group.Members[0].Mutates)

	rally := group.Members[1]
	assert.Equal(t, "Rally", rally.GoName)
	assert.True(t, rally.Stages)
	assert.True(t, rally.Mutates)

	generated, err := Emit(surface)
	require.NoError(t, err)
	source := string(generated)

	// Pinning both blackboard and environment drops all type parameters on RegisterActions.
	assert.Contains(t, source,
		"func RegisterActions(bridge *bt.LuaBridge[Squad, *World], resolve func(*bt.LuaSession[Squad, *World]) *Actions)")
	assert.Contains(t, source,
		"resolveGroup(session).Rally(call.Context(), bt.SessionIntents(session), bt.SessionBlackboardWriter(session), bt.CallBudget(call), arg0)")
	assert.Contains(t, source,
		`{Name: "leader", Type: "string", Nullable: false, Description: "entity reference the squad rallies to."}`)
}

func TestAnalyzeRejectsActionWithBlackboardWriterButNoIntents(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/actionbbnointents", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not take a bt.Intents parameter")
}

func TestAnalyzeRejectsActionGroupHoldingTheBlackboard(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/actionbbdirect", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "holds the host blackboard")
	assert.Contains(t, err.Error(), "without marking it dirty")
}

func TestAnalyzeRejectsBlackboardWriterOnQuery(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/querybb", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only a blackboard method or action may write the host blackboard")
}

func TestAnalyzeDetectsValueReceiverSurfaceGroups(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/valuereceiver", "", true)
	require.NoError(t, err)

	valueReceivers := map[string]bool{}
	for _, group := range surface.Groups {
		valueReceivers[group.GoName] = group.ValueReceiver
	}
	assert.Equal(t, map[string]bool{
		"Fields":  true,
		"Mixed":   false,
		"Queries": false,
	}, valueReceivers)
}

func TestEmitPoolsHandlesCachesFieldDocsAndHandlesGroupReceivers(t *testing.T) {
	t.Parallel()

	surface, err := Analyze("testdata/valuereceiver", "", true)
	require.NoError(t, err)
	generated, err := Emit(surface)
	require.NoError(t, err)
	source := string(generated)

	// Value-receiver groups return by value without allocating a session cache slot.
	assert.Contains(t, source, "func RegisterFields[B, E any](bridge *bt.LuaBridge[B, E], resolve func(*bt.LuaSession[B, E]) Fields)")
	assert.Contains(t, source, "result := resolve(session).Self()")
	assert.Contains(t, source, "return session.NewHandle(itemHandleType, &result)")

	// Pointer-receiver and mixed-receiver groups cache resolved pointers per session.
	assert.Contains(t, source, "func RegisterQueries[B, E any](bridge *bt.LuaBridge[B, E], resolve func(*bt.LuaSession[B, E]) *Queries)")
	assert.Contains(t, source, "func RegisterMixed[B, E any](bridge *bt.LuaBridge[B, E], resolve func(*bt.LuaSession[B, E]) *Mixed)")
	assert.Equal(t, 2, strings.Count(source, "groupSlot := bridge.AllocGroupSlot()"))
	assert.Equal(t, 2, strings.Count(source, "bt.SessionGroup(session, groupSlot, resolve)"))

	// Record handles are pooled through session.NewHandle and call.NewHandle.
	assert.Contains(t, source, "return session.NewHandle(itemListHandleType, result), nil")
	assert.Contains(t, source, "return luaOptionalHandle(session, result, itemHandleType), nil")
	assert.Contains(t, source, "func itemField(call *luascript.HostCall, value *Item, field string) luascript.Value")
	assert.Contains(t, source, "return call.NewHandle(pointHandleType, &value.Origin)")
	assert.Contains(t, source, "return luaOptionalHandle(call, value.Destination, pointHandleType)")
	assert.Contains(t, source, "return call.NewHandle(itemHandleType, &records[index-1]), nil")
	assert.Contains(t, source, "return luascript.Int(index), call.NewHandle(itemHandleType, &records[index-1]), nil")
	assert.Contains(t, source, "func pointField(value *Point, field string) luascript.Value")

	// Field docs are cached package-level slices referenced directly by decoders,
	// which decode straight from a zero-copy TableView into stack-owned storage.
	assert.Contains(t, source, "var filterFields = []bt.LuaFieldDoc{")
	assert.Contains(t, source, "type filterStorage struct {")
	assert.Contains(t, source, "func filterFromLuaCall(call *bt.HostCall, argument int, storage *filterStorage) (bool, error)")
	assert.Contains(t, source, "func filterFromLua(view luascript.TableView, argument int, storage *filterStorage) error")
	assert.Contains(t, source, `bt.LuaRecordCheckUnknownKeys(view, argument, "Filter", filterFields)`)
	assert.NotContains(t, source, "filterFields()")
}

func TestStaleResolverTransitionMatchesOnlyPointerValueSwitch(t *testing.T) {
	t.Parallel()

	groups := map[string]Group{
		"RegisterFields":  {GoName: "Fields", ValueReceiver: true},
		"RegisterQueries": {GoName: "Queries", ValueReceiver: false},
	}

	// Valid pointer-to-value and value-to-pointer transitions (generic and non-generic).
	assert.True(t, staleResolverTransition(
		"in call to RegisterFields, type func(session *bt.LuaSession[Town, *World]) Fields of NewFields does not match inferred type func(*bt.LuaSession[Town, *World]) *Fields for func(*bt.LuaSession[B, E]) *Fields",
		groups,
	))
	assert.True(t, staleResolverTransition(
		"cannot use NewFields (value of type func(*bt.LuaSession[Town, *World]) Fields) as func(*bt.LuaSession[Town, *World]) *Fields value in argument to RegisterFields",
		groups,
	))
	assert.True(t, staleResolverTransition(
		"in call to RegisterQueries, type func(*bt.LuaSession[Town, *World]) *Queries of NewQueries does not match inferred type func(*bt.LuaSession[Town, *World]) Queries for func(*bt.LuaSession[B, E]) Queries",
		groups,
	))
	assert.True(t, staleResolverTransition(
		"cannot use NewQueries (value of type func(*bt.LuaSession[Town, *World]) *Queries) as func(*bt.LuaSession[Town, *World]) Queries value in argument to RegisterQueries",
		groups,
	))

	// Unrelated resolver errors must still fail closed.
	assert.False(t, staleResolverTransition(
		"cannot use NewQueries (value of type func(*bt.LuaSession[Town, *World]) int) as func(*bt.LuaSession[Town, *World]) *Queries value in argument to RegisterQueries",
		groups,
	))
	assert.False(t, staleResolverTransition(
		"cannot use badResolver (value of type func() Fields) as func(*bt.LuaSession[Town, *World]) *Fields value in argument to RegisterFields",
		groups,
	))
	assert.False(t, staleResolverTransition(
		"in call to RegisterFields, type func(*bt.LuaSession[Town, *World]) int of NewFields does not match inferred type func(*bt.LuaSession[Town, *World]) *Fields for func(*bt.LuaSession[B, E]) *Fields",
		groups,
	))
	assert.False(t, staleResolverTransition(
		"cannot use 42 (untyped int constant) as func(*bt.LuaSession[Town, *World]) *Fields value in argument to RegisterFields",
		groups,
	))
	// Mismatched LuaSession type parameters must still fail closed even when the
	// return type matches the pointer/value transition.
	assert.False(t, staleResolverTransition(
		"in call to RegisterFields, type func(*bt.LuaSession[OtherTown, *World]) Fields of NewFields does not match inferred type func(*bt.LuaSession[Town, *World]) *Fields for func(*bt.LuaSession[B, E]) *Fields",
		groups,
	))
	assert.False(t, staleResolverTransition(
		"cannot use NewFields (value of type func(*bt.LuaSession[OtherTown, *World]) Fields) as func(*bt.LuaSession[Town, *World]) *Fields value in argument to RegisterFields",
		groups,
	))
	assert.False(t, staleResolverTransition(
		"cannot use NewFields (value of type func(*bt.LuaSession[Town, *World], int) Fields) as func(*bt.LuaSession[Town, *World]) *Fields value in argument to RegisterFields",
		groups,
	))
}

func TestAnalyzeRejectsUnrelatedResolverErrorAtRegistrarCall(t *testing.T) {
	t.Parallel()

	_, err := Analyze("testdata/wrongresolver", "testdata/wrongresolver/surface_gen.go", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RegisterQueries")
}
