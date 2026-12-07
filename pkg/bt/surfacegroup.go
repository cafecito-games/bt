// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

// Embedding one of these markers in a struct declares it a Lua surface group:
// `bt codegen` projects the struct's exported methods onto the host surface it
// names. A struct embedding anything else alongside a marker is refused, since
// Go would promote the embedded type's methods onto the Lua surface without
// anyone declaring them.
type (
	// FieldGroup exposes zero-argument methods as lazily resolved ctx.<name>
	// values, read without a call.
	FieldGroup struct{}
	// QueryGroup exposes methods as charged, read-only ctx.<name>(...) calls.
	QueryGroup struct{}
	// ActionGroup exposes methods as charged, mutating ctx.<name>(...) calls.
	// Every method must stage its mutation through a bt.Intents parameter, and
	// may also take a bt.BlackboardWriter parameter to update the host
	// blackboard.
	ActionGroup struct{}
	// BlackboardFieldGroup exposes zero-argument methods as host blackboard
	// values under ctx.blackboard.<name>.
	BlackboardFieldGroup struct{}
	// BlackboardMethodGroup exposes methods as ctx.blackboard.<name>(...)
	// calls. A method that takes a bt.BlackboardWriter parameter is registered
	// as mutating; one that does not is registered as read-only.
	BlackboardMethodGroup struct{}
)

// SurfaceGroupKinds names every marker `bt codegen` recognizes, in the order
// they are documented.
func SurfaceGroupKinds() []string {
	return []string{
		"FieldGroup",
		"QueryGroup",
		"ActionGroup",
		"BlackboardFieldGroup",
		"BlackboardMethodGroup",
	}
}
