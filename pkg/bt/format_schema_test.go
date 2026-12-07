// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/bt/pkg/bt"
)

// TestDocumentTypeSlicesAreDeclaredNonNullable pins the tag a schema generator
// reads. A Go slice can be nil, so a generator that is not told otherwise
// renders the property as nullable, and a client generated from that schema
// gets an optional type for a field a document either omits or fills. Omitted
// and null are the same thing to the loader, so the distinction buys a consumer
// nothing and costs it an unwrapping.
//
// Only slices are covered. A pointer field here means a value a document may
// leave out, which is what nullable says, so the two are not in conflict.
func TestDocumentTypeSlicesAreDeclaredNonNullable(t *testing.T) {
	documentTypes := []any{
		bt.TreeDocument{},
		bt.NodeSpec{},
		bt.EnumSpec{},
	}
	for _, document := range documentTypes {
		structType := reflect.TypeOf(document)
		t.Run(structType.Name(), func(t *testing.T) {
			checked := 0
			for field := range structType.Fields() {
				if !field.IsExported() {
					continue
				}
				if field.Type.Kind() != reflect.Slice {
					continue
				}
				checked++
				assert.Equal(t, "false", field.Tag.Get("nullable"),
					"%s.%s is a slice, so a schema generator renders it nullable unless "+
						`the field carries nullable:"false"`,
					structType.Name(), field.Name)
			}
			require.Positive(t, checked,
				"this guard found no slice field on %s, so it is no longer guarding anything; "+
					"drop the type from the list or fix the walk",
				structType.Name())
		})
	}
}
