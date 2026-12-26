// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

type (
	bindingStance string
	bindingEntity int64
)

type bindingNode struct {
	Stance  bindingStance
	Target  bindingEntity
	Range   int32
	Speed   float32
	Urgency float64
	Armed   bool
}

func (*bindingNode) Tick(*bt.Tick[bt.Empty, bt.Empty]) bt.Status { return bt.Success }

func TestNamedParameterFieldAcceptsLiteral(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]().MustRegisterNode(&bindingNode{})
	set, err := registry.CompileTreeSet(map[string][]byte{"tree.json": []byte(
		`{"schema_version":1,"name":"tree","root":{"type":"bindingNode","params":{"stance":"hold","target":7,"range":3,"speed":1.5,"urgency":0.25,"armed":true}}}`,
	)}, bt.CompileOptions{})
	require.NoError(t, err)

	built, isNode := set.MustBuild("tree", bt.Empty{}).(*bindingNode)
	require.True(t, isNode)
	assert.Equal(t, bindingStance("hold"), built.Stance)
	assert.Equal(t, bindingEntity(7), built.Target)
}

func TestRegisterBindingResolvesEveryScalarKind(t *testing.T) {
	t.Parallel()

	type params struct{ entity bindingEntity }
	registry := bt.NewRegistry[bt.Empty, bt.Empty, params]().MustRegisterNode(&bindingNode{})
	require.NoError(t, registry.RegisterBinding("stance", func(params) bindingStance { return "advance" }))
	require.NoError(t, registry.RegisterBinding("target", func(p params) bindingEntity { return p.entity }))
	require.NoError(t, registry.RegisterBinding("range", func(params) int32 { return 3 }))
	require.NoError(t, registry.RegisterBinding("speed", func(params) float32 { return 1.5 }))
	require.NoError(t, registry.RegisterBinding("urgency", func(params) float64 { return 0.25 }))
	require.NoError(t, registry.RegisterBinding("armed", func(params) bool { return true }))
	// A binding of the plain kind fills a named field, and the reverse.
	require.NoError(t, registry.RegisterStringBinding("plainStance", func(params) string { return "hold" }))
	require.NoError(t, registry.RegisterBinding("namedRange", func(params) namedRange { return 9 }))

	document := func(stance, reach string) []byte {
		return []byte(`{"schema_version":1,"name":"tree","root":{"type":"bindingNode","bind":{
			"stance":"` + stance + `","target":"target","range":"` + reach + `","speed":"speed","urgency":"urgency","armed":"armed"}}}`)
	}
	for _, testCase := range []struct {
		stance, reach string
		want          bindingNode
	}{
		{"stance", "range", bindingNode{"advance", 42, 3, 1.5, 0.25, true}},
		{"plainStance", "namedRange", bindingNode{"hold", 42, 9, 1.5, 0.25, true}},
	} {
		set, err := registry.CompileTreeSet(
			map[string][]byte{"tree.json": document(testCase.stance, testCase.reach)}, bt.CompileOptions{})
		require.NoError(t, err)
		assert.Equal(t, &testCase.want, set.MustBuild("tree", params{entity: 42}))
	}

	_, err := registry.CompileTreeSet(
		map[string][]byte{"tree.json": document("range", "range")}, bt.CompileOptions{})
	var mismatch *bt.BindingTypeError
	require.ErrorAs(t, err, &mismatch)
}

type namedRange int32

func TestRegisterBindingRejectsInvalidRegistration(t *testing.T) {
	t.Parallel()

	registry := bt.NewRegistry[bt.Empty, bt.Empty, bt.Empty]()
	resolver := func(bt.Empty) int32 { return 1 }
	require.Error(t, registry.RegisterBinding("", resolver))
	require.Error(t, registry.RegisterBinding[int32]("missing", nil))
	require.NoError(t, registry.RegisterBinding("value", resolver))
	require.Error(t, registry.RegisterInt32Binding("value", resolver))
}
