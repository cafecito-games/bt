// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

// Surface group markers opt a host type into Lua code generation. Embed one in
// a struct and `bt codegen` treats that struct's exported methods, declared in
// the same package, as part of the leaf context surface. Nothing else is
// exposed, so the surface stays something a host declares rather than
// something a generator infers.
//
// Each marker is zero-sized and carries no behavior; it exists so the opt-in is
// ordinary Go that the compiler and go/types can both see.
type (
	// FieldGroup marks a struct whose exported zero-argument methods become
	// lazily resolved read-only fields on ctx.<name>.
	FieldGroup struct{}

	// QueryGroup marks a struct whose exported methods become charged,
	// read-only host functions on ctx.<name>(...).
	QueryGroup struct{}

	// ActionGroup marks a struct whose exported methods become charged,
	// mutating host actions on ctx.<name>(...). Staged mutations commit when
	// the leaf returns running or success.
	ActionGroup struct{}
)

// SurfaceGroupKinds names every marker type recognized by `bt codegen`, in the
// order a generated registration applies them.
func SurfaceGroupKinds() []string {
	return []string{"FieldGroup", "QueryGroup", "ActionGroup"}
}
