# Adopting the Lua authoring workflow

This tutorial takes a Go host from "designers can't touch the AI" to "designers
write Lua leaves with autocomplete, hover docs, and errors in their editor" —
without the host hand-maintaining a line of binding or documentation code.

Everything here is a tour of [`examples/codegen`](../examples/codegen). Every
command works against a fresh checkout; run them as you read.

## What you end up with

Three generated artifacts, all derived from ordinary Go, all guarded in CI:

| Artifact | Generated from | Who reads it |
|---|---|---|
| `surface_gen.go` | your Go types and doc comments | the engine, at registry build |
| `tools/lua/bt.d.lua` | your registry | the designer's editor |
| `.luarc.json` | `luascript describe --luarc` | the designer's editor |

And one rule that makes the whole thing hold: **a doc comment on a Go field is
the hover text a designer sees.** There is no second place to update.

## Before you start

```sh
brew install cafecito-games/tap/bt
brew install cafecito-games/tap/luascript
brew install lua-language-server
```

Plus Go 1.26+ for the generator, which reads your package's source.

> **Version note.** `bt codegen` and `bt describe --definitions` landed after
> v0.1.0. Check with `bt --help`; if your release predates them, run the CLI
> from a checkout with `go run ./cmd/bt` until the next release. Everything
> else in this tutorial works on v0.1.0.

Commands below are written as `go run ./cmd/bt` so you can follow along inside
this repository. In your own project, substitute the installed `bt`.

## Step 1 — Declare the surface as plain Go

A *group* is a struct embedding one of three markers. Its exported methods are
the surface; nothing else is exposed.

```go
// Queries are charged, read-only host functions on ctx.
type Queries struct {
    bt.QueryGroup
    world *World
}

// Observe returns a snapshot of the current target, or nil when nothing is
// tracked or the target is no longer visible.
func (q *Queries) Observe() *Observed { return q.world.Target }

// IsBoosted reports whether the acting entity currently has a buff on stat.
func (q *Queries) IsBoosted(stat Stat) bool { return q.world.Boosted[stat] }
```

| Marker | Becomes | Called as |
|---|---|---|
| `bt.FieldGroup` | lazily resolved read-only values | `ctx.self_hp` |
| `bt.QueryGroup` | charged read-only functions | `ctx.observe()` |
| `bt.ActionGroup` | charged mutating actions | `ctx.flee()` |
| `bt.BlackboardFieldGroup` | host blackboard values | `ctx.blackboard.leader_ref` |
| `bt.BlackboardMethodGroup` | host blackboard calls | `ctx.blackboard.raise_alert()` |

Field groups take no parameters — a field is read without a call. Put anything
with arguments in a query or action group.

### Actions stage; they do not mutate

An action must not touch the host environment directly. bt discards staged
intents when a leaf returns failure and rolls them back when it faults, so a
direct mutation would survive both and break the guarantee the engine is built
on.

So an action takes a `bt.Intents[E]` handle as its first parameter, and the
generator supplies it. Designers never see it:

```go
// Actions deliberately holds no *World: an action reaches the world only
// through its staging handle.
type Actions struct {
    bt.ActionGroup
}

// Flee stages a retreat toward the spawn anchor.
func (a *Actions) Flee(stage bt.Intents[*World]) bool {
    stage.Do(func(world *World) {
        world.Actions = append(world.Actions, "flee")
    })
    return true
}
```

```lua
---@field flee fun(): boolean # Flee stages a retreat toward the spawn anchor.
```

Two rules follow, both enforced:

- An action method that takes no `bt.Intents` is refused. One that mutates
  nothing is a query, so put it on a `QueryGroup`.
- An action group that holds the environment in a field is refused, because it
  leaves a route around the handle.

An action often has to *look* at the world before deciding whether to stage
anything -- whether an ability is off cooldown, whether the target already
carries an effect. Read through the same handle:

```go
matched := false
stage.Read(func(world *World) { matched = effectFilterMatches(world, filter) })
if matched {
    return false
}
```

`Read` runs now; `Do` runs when the leaf returns cleanly. Reading through the
handle is what lets the group hold nothing, which is what keeps the deferred
path the only route to a mutation.

Because the handle names the environment, registration for that group is
generic only over the blackboard: `RegisterActions[B any](bridge
*bt.LuaBridge[B, *World], ...)`.

### Generated handles

`bt.Intents` is one of three handles the generator supplies. None appears in
the Lua signature, and all must come before the parameters a leaf passes:

| Handle | For | Available on |
|---|---|---|
| `bt.Intents[E]` | staging host mutations | actions (required) |
| `bt.BlackboardWriter[B]` | updating the host blackboard | blackboard methods, actions |
| `bt.Budget` | charging the leaf's quotas | queries, actions, blackboard methods |
| `context.Context` | cancellation | queries, actions, blackboard methods |

Charge when a method does materially more work than a field read. The bridge
charges a fixed cost per host call, so without this a leaf can call something
expensive without bound inside its per-tick budget:

```go
// Scan sweeps every visible entity and charges the leaf for the work.
func (q *Queries) Scan(budget bt.Budget) int32 {
	budget.ChargeExecution(uint64(len(q.world.Visible)) * scanCostPerEntity)
	return int32(len(q.world.Visible))
}
```

Exhausting a budget faults the leaf, which rolls back everything it staged.
A field is resolved without a host call, so it can take neither handle and the
generator says so.

### The host blackboard

Blackboard groups land under `ctx.blackboard` instead of on `ctx` directly. A
write has to mark the blackboard dirty or the engine drops it, so writing goes
through `bt.BlackboardWriter[B]`, and taking that handle is what registers the
method as mutating:

```go
// SquadMethods holds no *Squad: writing through the handle is what marks the
// blackboard dirty.
type SquadMethods struct {
	bt.BlackboardMethodGroup
}

// RaiseAlert records that the acting entity saw something worth sharing.
func (m *SquadMethods) RaiseAlert(board bt.BlackboardWriter[Squad]) int32 {
	var total int32
	board.Update(func(squad *Squad) {
		squad.Alerts++
		total = squad.Alerts
	})
	return total
}
```

Worth knowing, because it differs from actions: a blackboard write is **not**
an intent. Failure commits it and only a fault rolls it back, while a staged
intent is discarded on failure too. An action may take `bt.BlackboardWriter[B]`
alongside `bt.Intents[E]` when a single call needs both; on `Running` or
`Success` both commit, on `Failure` the blackboard write commits and the staged
intent is discarded, and on a fault both roll back. `bt describe --json` prints
the full `commit_semantics` table.

A read-only blackboard group can hold `*B` from its resolver, as
`SquadFields` does. A group that writes cannot, since that would leave a route
that never marks dirty.

#### Native Go nodes reach the same state by a different door

Everything above is the sandbox's view of `B`: filtered to the fields you
expose, charged per call, staged into a copy and committed only when the leaf
returns a valid status. A native Go node is trusted and runs outside that
transaction, so it reads and writes `B` directly:

```go
func (node *TrackTarget) Tick(tick *bt.Tick[Squad, *World]) bt.Status {
	squad := tick.HostBlackboard() // *Squad, live state
	squad.Alerts++                 // lands immediately, uncharged
	return bt.Success
}
```

Use `tick.HostBlackboard()` rather than taking a local of
`tick.Blackboard.Data`. `Data` is held by value, so a local taken from it is a
copy; writes through the copy are discarded, and neither the compiler nor
`go vet` reports it. Direct field access such as
`tick.Blackboard.Data.Alerts++` is fine — it goes through the pointer — but the
local is the shape a node usually wants and the one that goes wrong quietly.

Structs you return become records with their own editor class, and their field
comments become field documentation:

```go
// Observed is a snapshot of one visible entity.
type Observed struct {
    // Opaque reference accepted by other host calls.
    Ref string
    // Manhattan distance from the acting entity.
    Distance int32
}
```

A record is projected **lazily**: the Go value stays in Go and a field is read
only when Lua asks for it. A leaf that reads two fields of one entity out of
thirty-two pays for two field reads, not thirty-two tables. It measured about
2.5× faster and used a third of the memory even on a full sweep, which is the
pattern lazy projection should be worst at — see
[`projection_bench_test.go`](../examples/codegen/projection_bench_test.go).

Records therefore behave like tables but are not tables. Field reads, `#`,
`ipairs`, and `pairs` all work, and `pairs` iterates in Go declaration order.
The one visible difference is `type()`, which reports `userdata` rather than
`table`, so do not branch on it. Nothing in the editor types changes.

A named string type with package-scope constants becomes a closed vocabulary,
with no annotation at all:

```go
// Stat names a character statistic a buff may modify.
type Stat string

// The closed vocabulary of modifiable statistics.
const (
    StatAttack  Stat = "attack"
    StatDefense Stat = "defense"
    StatSpeed   Stat = "speed"
)
```

Designers then get `"attack" | "defense" | "speed"` as completions, and a typo
is an editor error.

### What gets derived

| In Go | On the Lua side |
|---|---|
| `SelfHP` | `self_hp` |
| `int`, `int8`…`int64`, `uint8`…`uint32` | `integer` |
| `float32`, `float64` | `number` |
| `*Observed` | `Observed \| nil` |
| `*int64` | `integer \| nil` |
| `[]Observed` | `Observed[]`, one-indexed |
| `Stat` (named string + constants) | `"attack" \| "defense" \| "speed"` |
| `(int32, error)` | `integer`; a non-nil error faults the leaf |
| doc comment | hover documentation |

`uint`, `uint64`, and `uintptr` are refused: their upper range cannot
round-trip through a Lua integer, and silently truncating a host value is worse
than refusing to generate for it.

`//bt:name other_name` overrides a name camel-to-snake cannot produce,
`//bt:class OtherName` overrides the class name a record projects as, and
`//bt:channel name` declares the side-effect channel an action stages onto.
Those are the only three directives, and most surfaces never need any of them.

### Naming a record's class

A record's editor class is its Go type name, which is usually what you want.
When it is not -- a host whose domain already owns the good name, so the
projection has to be called something else in Go -- `//bt:class` lets the two
names differ:

```go
// LuaSummonerTarget is the target this mob's summoner is engaging.
//
//bt:class SummonerTarget
type LuaSummonerTarget struct { ... }
```

The Go type stays `LuaSummonerTarget`, so it still reads in Go as the
sandbox-facing struct, while designers get `BT.SummonerTarget` instead of
`BT.LuaSummonerTarget` inside a namespace that already says `BT`. The directive
moves only the editor-facing name: generated Go identifiers stay derived from
the Go type.

It fails closed. A class that is not a plain identifier, two records claiming
one class, a class that collides with a parameter enum's alias, and the
directive on anything the surface does not project as a record are each refused
at generate time, naming the Go declaration at fault.

### Declaring an action's channel

An action may name the side-effect channel it stages onto, which groups the
actions that compete for the same host resource. The channel reaches the
published spec as `LuaActionDoc.Channel`, and the engine lists each channel with
the actions that feed it under `LuaLeafAPISpec.Channels`, which is what editor
tooling reads to tell a movement action from a cast one:

```go
// Chase stages a step toward the tracked target.
//
//bt:channel movement
func (actions *Actions) Chase(stage bt.Intents[*World]) bool { ... }
```

Several actions may share a channel; the spec lists them under one entry, in
deterministic order. Omitting the directive declares no channel, which is what
every action did before the directive existed.

The channel declares the grouping, not a rule: `bt` publishes which actions
stage onto a channel and enforces nothing about how many of them may accept in
one leaf invocation. A host that wants one movement action per invocation
enforces that in its own action bodies.

It fails closed. A channel name that is not `lower_snake_case`, the directive on
anything that does not stage -- a query, a field, a blackboard member, a type --
and a host action claiming `events`, which the engine owns for `ctx.emit` and
publishes with commit semantics it would not apply to a host action, are each
refused at generate time, naming the Go declaration at fault. An action that
takes no `bt.Intents` handle is already refused outright, so a channel can never
be declared by something with no way to stage onto it.

### Documenting a parameter

Go has no place to document a parameter, so a trailing `name: text` line in the
method's doc comment does it. The line stays readable in `go doc` and is lifted
out of the description:

```go
// Boost stages a buff on stat for the acting entity.
//
// stat: which statistic the buff modifies.
func (a *Actions) Boost(stage bt.Intents[*World], stat Stat) bool
```

This reaches `bt describe --json`, which is what agents and other tooling read.
It does not reach the editor: LuaLS has nowhere to hang a parameter
description on a `fun(...)` field type.

### Table parameters: the two kinds of record

A record parameter is one of two quite different things, and the surface says
which.

**A table the leaf writes.** A predicate, a filter, an options bag -- something
a designer types out at the call site. Take it as a plain struct:

```go
// BoostUnless stages a buff on stat unless the target already carries an
// effect the filter matches.
//
// stat: which statistic the buff modifies.
// filter: the effect the target must not already carry.
func (a *Actions) BoostUnless(stage bt.Intents[*World], stat Stat, filter EffectFilter) bool
```

```lua
ctx.boost_unless("attack", {
  mode = "absent",
  id = "chill",
  modifier = { stat = "speed", min_remaining_ticks = 5 },
})
```

The generated binding decodes that table against the declared shape before the
method runs. A key the struct does not declare, a member of the wrong type, an
integer outside the Go field's range, a non-finite number: each is refused, and
the leaf faults having changed nothing. Nested structs decode to their full
depth, and a pointer field is simply absent when the table omits it.

The decoder checks the *shape* only. Which combinations of fields are
meaningful -- `mode` must be `present` or `absent`, `compare` requires `value`
-- is the host's own rule, so write it as a method and call it first:

```go
func (filter EffectFilter) Valid() bool {
	return filter.Mode == "present" || filter.Mode == "absent"
}
```

That split keeps the declared type the single source of both the decoder and
the editor class, while judgments about meaning stay in Go where they can be
tested.

**A record the host made.** An entity, a permission, a thing the leaf should
not be able to invent. Wrap it in `bt.Handle`:

```go
// GapTo reports the distance to a record a leaf already holds.
//
// target: a record taken from ctx.visible() or ctx.observe().
func (q *Queries) GapTo(target bt.Handle[Observed]) int32 {
	entity := target.Value()
	if entity == nil {
		return -1
	}
	return entity.Distance
}
```

```lua
local visible = ctx.visible()
local gap = ctx.gap_to(visible[1])
```

Now only a value an earlier host call returned is accepted; a leaf that writes
`ctx.gap_to({ref = "forged", distance = 1})` faults. `Value()` returns nil when
Lua passed nil, so `ctx.gap_to(ctx.observe())` stays legal when nothing is
tracked.

Plain is the default because it is what designers write; the wrapper marks the
stricter case, where the record stands for something the host granted.

### Omittable parameters

A pointer parameter must still be passed; `nil` is a choice the leaf makes. For
one a leaf may leave out of the call, wrap it in `bt.Optional`:

```go
// Retreat stages a withdrawal toward the spawn anchor.
//
// steps: how many tiles to fall back; omit to fall back one tile.
func (a *Actions) Retreat(stage bt.Intents[*World], steps bt.Optional[int32]) bool {
    tiles := steps.Or(1)
    ...
}
```

```lua
---@field retreat fun(steps?: integer): boolean # Retreat stages a withdrawal toward the spawn anchor.
```

`Or` supplies the default, and `Get` returns the value with whether the leaf
supplied one, for a default the host cannot express as a value. Every optional
parameter must come last, since a Lua call omits arguments only from the end.

## Step 2 — Generate the bridge

```sh
go run ./cmd/bt codegen ./examples/codegen --out surface_gen.go
```

```
ok: wrote examples/codegen/surface_gen.go (3 group(s), 5 member(s), 1 record(s), 1 enum(s))
```

In your own project that is just:

```sh
bt codegen . --out surface_gen.go
```

Wire it into the package so nobody has to remember the command:

```go
//go:generate go run ../../cmd/bt codegen . --out surface_gen.go
```

The generated file holds a `Register<Group>` function per group, the
argument decoding, the return boxing, and the documentation trees. Commit it.

## Step 3 — Wire the groups to a registry

Generated registration takes a *resolver*: a function that produces the group
for one leaf invocation. That is where per-tick host state enters, and it is
why groups never become globals.

```go
func NewBridge() *bt.LuaBridge[bt.Empty, *World] {
    bridge := bt.MustNewLuaBridge[bt.Empty, *World]()
    RegisterFields(bridge, NewFields)
    RegisterQueries(bridge, NewQueries)
    RegisterActions(bridge, NewActions)
    return bridge
}

func NewQueries(session *bt.LuaSession[bt.Empty, *World]) *Queries {
    return &Queries{world: session.Env()}
}
```

Keep the registry construction in one function. The engine, the generated
editor types, and your tests should all describe the same surface:

```go
func NewRegistry() (*bt.Registry[bt.Empty, *World, bt.Empty], error) {
    registry := bt.NewRegistry[bt.Empty, *World, bt.Empty]().SetLuaBridge(NewBridge())
    if err := RegisterSurfaceEnums(registry); err != nil {
        return nil, err
    }
    return registry, nil
}
```

## Step 4 — Generate the editor types

**This is the step most people get wrong.** `bt describe --definitions`
describes the *CLI's* surface — one field and one action. It knows nothing
about your host, and it cannot: `bt` is a compiled binary and your types live
in your package.

Only your registry knows the whole surface — the generated groups, anything
still registered by hand, your blackboard struct, and the built-in memory
scopes. So the definitions are rendered by your code, in three lines:

```go
registry, err := NewRegistry()
definitions, err := registry.LuaDefinitions(bt.LuaDefinitionsOptions{
    Header: []string{"Generated by `go generate ./examples/codegen`. Do not edit."},
})
```

You do not need a program for this. Put it in the test that already guards the
file, behind an update flag — the same `-update-golden` convention `pkg/bt`
uses:

```go
func TestCommittedDefinitionsAreCurrent(t *testing.T) {
	rendered, err := renderDefinitions()
	require.NoError(t, err)

	if *updateGolden {
		require.NoError(t, os.WriteFile(definitionsPath, rendered, 0o600))
		return
	}

	committed, err := os.ReadFile(definitionsPath)
	require.NoError(t, err)
	assert.Equal(t, string(committed), string(rendered),
		"tools/lua/bt.d.lua is stale; regenerate it with `go generate ./examples/codegen`")
}
```

One file both writes the definitions and fails CI when they drift. Wire it to
the same generate line as the bridge:

```go
//go:generate go run ../../cmd/bt codegen . --out surface_gen.go
//go:generate go test . -run TestCommittedDefinitionsAreCurrent -update-golden
```

Now one command rebuilds both artifacts:

```sh
go generate ./examples/codegen
```

Your Go doc comment has arrived where a designer will read it:

```lua
---@field observe fun(): BT.Observed | nil # Observe returns a snapshot of the current target, or nil when nothing is tracked or the target is no longer visible.
```

Pass `Namespace` to prefix the classes with something of your own — `WorldBT`
gives `WorldBT.Context`.

## Step 5 — Set up the editor workspace

Your definitions cover the host surface. The *sandbox* surface — which Lua 5.5
builtins actually exist — comes from luascript:

```sh
luascript describe --luarc          # which builtins to disable
luascript describe --definitions    # stdlib type definitions
```

Put a `.luarc.json` beside your leaves, merging the builtin map with a library
path pointing at your definitions:

```json
{
  "runtime.version": "Lua 5.5",
  "runtime.builtin": {
    "basic": "disable",
    "debug": "disable",
    "io": "disable",
    "os": "disable",
    "package": "disable",
    "string": "disable"
  },
  "workspace.library": ["tools/lua"]
}
```

## Step 6 — Write a leaf

Three annotations connect a leaf to everything above:

```lua
-- Retreats when wounded, otherwise keeps a speed buff up while a target is
-- close enough to matter.
---@param ctx BT.Context
---@return BT.Decision
local function guard(ctx)
	local target = ctx.observe()
	if target == nil or target.distance > 3 then
		return "failure"
	end

	if ctx.self_hp < 40 then
		ctx.flee()
		return "success"
	end

	if not ctx.is_boosted("speed") then
		ctx.boost("speed")
	end
	return "running"
end

return guard
```

Check it:

```sh
lua-language-server --check examples/codegen --checklevel=Information
```

```
Diagnosis completed, no problems found
```

Now break something — change `ctx.observe` to `ctx.observer` — and check again:

```
examples/codegen/lua/guard.lua:7:21 [Warning] Undefined field `observer`. (undefined-field)
```

That error came from a Go doc comment and a Go signature. Nobody wrote it down
twice.

## Step 7 — Test the leaf

Embed the same file your editor checks, so the annotated source a designer
edits is the source your tests execute:

```go
//go:embed lua/guard.lua
var guardLeaf []byte

leaf := bt.LuaLeafDescriptor{
    Type:       "lua:guard",
    APIVersion: bt.LuaLeafAPIVersion,
    Source:     guardLeaf,
    SourceName: "lua/guard.lua",
}
```

See [`surface_test.go`](../examples/codegen/surface_test.go) for the full
example, which exercises a nil projection, an enum round-trip, and an action
committing on success.

For leaves that live on disk with JSON manifests, `bt test --cases` runs
declarative multi-tick scenarios instead. See the
[README](../README.md#bt-test--declarative-scenarios).

## Step 8 — Guard it in CI

Generated files rot the moment someone edits Go and forgets to regenerate. All
three checks are cheap:

```sh
# The generated bridge matches the Go source.
go generate ./... && git diff --exit-code

# The leaves type-check against the generated definitions.
lua-language-server --check examples/codegen --checklevel=Information

# The trees and leaves compile.
bt check --lua-dir <your-lua-dir> <your-tree.json>
```

This repo does the first as a Go test instead, which keeps it inside
`task test`: see `TestCodegenExampleIsCurrent` and
`TestCommittedDefinitionsAreCurrent`.

## Adopting incrementally

You do not have to convert everything at once. Generated registration uses the
same public bridge API as hand-written registration, so the two coexist:

1. Pick one group — a read-only query group is the easiest first move.
2. Add the marker, move those methods onto it, delete the hand-written
   `bridge.Query` calls for exactly those methods.
3. Regenerate, run your tests.
4. Repeat.

Anything the generator does not support yet stays hand-written next to it.

## What the generator refuses, and why

It fails closed rather than guessing, because a silently dropped member is a
surface that disagrees with its own documentation.

| Refused | Why |
|---|---|
| A group embedding a non-marker type | Go promotes the embedded methods, widening your Lua surface without anyone declaring them |
| A signature it cannot map | Better a build error than a member missing from the docs |
| Two methods colliding after snake_case | `SelfHP` and `Self_HP` both want `self_hp` |
| An undocumented exported member | The documentation is the deliverable; pass `--require-docs=false` to allow it |
| A method returning zero or several values | A Lua surface member returns exactly one |
| An action that takes no `bt.Intents` | It could only mutate directly, surviving a failure return and a fault |
| An action group holding the environment | Same reason: it leaves a route around staging |
| One action group staging against two environments | A group serves one host environment |
| A generated handle after a Lua parameter | The Lua signature would depend on where the handle sits |
| `bt.Budget` or `context.Context` on a field | A field is resolved without a host call, so it has neither |
| A group holding `*B` while writing it | It leaves a route that never marks the blackboard dirty |
| `bt.BlackboardWriter` outside a blackboard method or action group | Only a blackboard method or action writes the host blackboard |
| `bt.Handle` wrapping anything but a projected record | There is no handle for a scalar to arrive as |
| A nested list of records in a table a leaf writes | Half-decoding it would drop entries without saying so |
| `bt.Optional` wrapping a record | A record parameter is already absent when the table omits it |
| A required parameter after a `bt.Optional` one | Lua omits arguments only from the end, so it could never be reached |

## Current limits

`bt codegen` is new. Today it does not support:

- **arbitrary host handles** — only a projected record round-trips; an opaque
  host object with its own methods still needs hand-written registration
- **a list inside a table a leaf writes** — a nested list of records is refused
  rather than half-decoded; take the list as its own parameter, or accept the
  record as `bt.Handle[T]`

Hand-written registration covers all of these in the meantime, and mixes freely
with generated groups.

## Where to look next

| | |
|---|---|
| [`examples/codegen`](../examples/codegen) | Everything in this tutorial, as a working package |
| [`examples/sentry`](../examples/sentry) | The CLI-only path: tree JSON, Lua leaves on disk, scenario fixtures |
| [`examples/guard`](../examples/guard) | Hand-written bridge registration, for comparison |
| [README](../README.md#editor-tooling) | Reference for the editor tooling described here |
