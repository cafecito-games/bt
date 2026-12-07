// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package codegen derives a behavior tree Lua host surface from ordinary Go
// declarations and renders the bridge registration for it.
package codegen

// Kind is the surface role a marked group plays.
type Kind string

const (
	// KindField exposes zero-argument methods as lazy ctx.<name> fields.
	KindField Kind = "field"
	// KindQuery exposes methods as charged read-only ctx.<name>(...) calls.
	KindQuery Kind = "query"
	// KindAction exposes methods as charged mutating ctx.<name>(...) calls.
	KindAction Kind = "action"
	// KindBlackboardField exposes methods as ctx.blackboard.<name> values.
	KindBlackboardField Kind = "blackboard field"
	// KindBlackboardMethod exposes methods as ctx.blackboard.<name>(...) calls.
	KindBlackboardMethod Kind = "blackboard method"
)

// Group is one marked host struct and the surface members declared on it.
type Group struct {
	// GoName is the struct's Go type name, used for the generated receiver.
	GoName string
	Kind   Kind
	// Members are the exported methods declared on the group, in source order.
	Members []Member
	// EnvGoName is the host environment type a bt.Intents parameter pins the
	// group to, written as Go source. Empty when the group stages nothing, in
	// which case registration stays generic over the environment.
	EnvGoName string
	// BlackboardGoName is the host blackboard type a bt.BlackboardWriter
	// parameter pins the group to. Empty when no method writes the blackboard.
	BlackboardGoName string
	// ValueReceiver is set when every exported method on the group has a value
	// receiver, so resolve can return the group by value without heap-allocating.
	ValueReceiver bool
}

// Member is one exported method projected onto the Lua surface.
type Member struct {
	GoName      string
	LuaName     string
	Description string
	Params      []Param
	Return      Value
	// ReturnsError is set when the method returns a trailing error, which the
	// generated wrapper surfaces to Lua as a host call failure.
	ReturnsError bool
	// Stages is set when the method takes a bt.Intents parameter, which an
	// action must and nothing else may.
	Stages bool
	// Channel is the named side-effect channel this action stages onto, which a
	// //bt:channel directive declares. Empty when the action declares none.
	// Only an action may carry one, since a channel says the call stages.
	Channel string
	// Mutates is set when a blackboard method or action takes a
	// bt.BlackboardWriter parameter, pinning the group's blackboard type and
	// registering a blackboard method as mutating.
	Mutates bool
}

// Injection names a parameter the generator supplies rather than decoding from
// Lua, so it never appears in the Lua signature.
type Injection string

const (
	// InjectNone marks an ordinary parameter decoded from the Lua call.
	InjectNone Injection = ""
	// InjectContext supplies the host call's context.Context.
	InjectContext Injection = "context"
	// InjectIntents supplies the staging handle for host mutations.
	InjectIntents Injection = "intents"
	// InjectBudget supplies the quota charging handle.
	InjectBudget Injection = "budget"
	// InjectBlackboard supplies the host blackboard read/update handle.
	InjectBlackboard Injection = "blackboard"
)

// Param is one method parameter.
type Param struct {
	GoName      string
	LuaName     string
	Description string
	Type        Type
	// Inject names the handle the generator supplies for this parameter, or
	// InjectNone when the value is decoded from the Lua call.
	Inject Injection
}

// Value is a method result.
type Value struct {
	Type Type
}

// Type is a Go type resolved onto the bt API type vocabulary.
type Type struct {
	// API is the bt type name, such as int32, string, table, or list<table>.
	API string
	// GoName is the Go type as written, for generated conversions.
	GoName string
	// Nullable is set for pointer types, which Lua sees as a value or nil.
	Nullable bool
	// Record names the struct type this value projects, when API is table or
	// list<table>.
	Record string
	// RecordClass is the Lua class name the struct named by Record renders as.
	// It differs from Record when the type carries a //bt:class override.
	RecordClass string
	// Enum marks a named string type with a closed constant vocabulary.
	Enum bool
	// Handle marks a record parameter wrapped in bt.Handle, which Lua must pass
	// back as a value the host produced rather than author as a table literal.
	Handle bool
	// Optional marks a trailing parameter wrapped in bt.Optional, which a leaf
	// may leave out of the call entirely.
	Optional bool
	// Minimum and Maximum bound an integer value to the Go type's own range, so
	// an argument Lua supplies outside it is refused instead of truncated.
	// Both are zero for a non-integer type.
	Minimum, Maximum int64
	// Element is the element type of a slice, or the pointed-to type of a
	// pointer, so conversions can recurse into it.
	Element *Type
}

// Record is a struct type projected into a Lua table.
type Record struct {
	GoName string
	// Class is the Lua class name designers read, which a //bt:class directive
	// may set independently of GoName. It defaults to GoName. Generated Go
	// identifiers stay derived from GoName, so an override moves only the
	// editor-facing surface.
	Class       string
	Description string
	Fields      []RecordField
}

// RecordField is one exported field of a projected struct.
type RecordField struct {
	GoName      string
	LuaName     string
	Description string
	Type        Type
}

// Enum is a named string type whose package-scope constants form a closed
// vocabulary.
type Enum struct {
	GoName      string
	LuaName     string
	Description string
	Values      []string
}

// Surface is everything `bt codegen` derived from one package.
type Surface struct {
	PackageName string
	Groups      []Group
	Records     []Record
	Enums       []Enum
	// Imports are extra package paths the generated file needs, beyond bt and
	// luascript, sorted and deduplicated. A host environment type declared
	// outside the analyzed package lands here.
	Imports []string
}
