# Adopting the Lua authoring workflow

Start with two leaves in [sentry](../examples/sentry). Then follow the
[codegen example](../examples/codegen) to give LuaScript the same fields,
queries, actions, and enums that a Go host exposes at runtime. The same
workflow works with a hand-written bridge.

## Try it from a fresh checkout

From the repository root, use Go 1.27+ to build `bt` and the matching
LuaScript CLI into a temporary directory. The headless queries and optional
LuaLS setup below use the separate `luascript` executable. `bt` embeds
both the analyzer and the language server. LuaScript v0.9.1 adds the
per-document context support used by `bt lsp`.

```sh
work=$(mktemp -d)
go build -o "$work/bt" ./cmd/bt
go build -o "$work/luascript" github.com/cafecito-games/luascript/cmd/luascript
"$work/bt" check --analyze-lua --json --lua-dir examples/sentry/lua examples/sentry/sentry.json
```

Keep `work` set for the rest of the tutorial. To inspect what the analyzer
sees, export the CLI host's **profile** and a **document context** for one
leaf. These commands read declarations, so they also work while the Lua
source is incomplete or missing.

```sh
"$work/bt" describe --profile > "$work/profile.json"
"$work/bt" describe --context --lua-leaf examples/sentry/lua/raise-alert.json \
  --tree examples/sentry/sentry.json > "$work/alert.json"
"$work/luascript" diagnose --json --profile "$work/profile.json" \
  --context "$work/alert.json" examples/sentry/lua/raise-alert.lua
```

Expect an empty diagnostics list. Now introduce a typo in memory. The
`unknown-member` diagnostic highlights `staet` and suggests `state`.

```sh
sed 's/ctx\.env/ctx.staet/' examples/sentry/lua/raise-alert.lua |
  "$work/luascript" diagnose --json --profile "$work/profile.json" --context "$work/alert.json" -
```

The profile gives the returned function a `Context` and an `Args` parameter
by position. Its first result must be `"running"`, `"success"`, or
`"failure"`. The context fills in the declarations that vary by leaf and tree.

| In sentry | Where it comes from | Where it works |
|---|---|---|
| `args.threshold` | `raise-alert.json` declares an `int32` parameter | Only `lua:raise-alert` |
| `ctx.state.get("steps")` | `patrol.json` declares a private integer key | Each `lua:patrol` instance has its own value |
| `ctx.blackboard.custom.set("alert_level", 2)` | `sentry.json` declares a shared integer key | Both leaves in this tree |
| `ctx.emit("alert", { tick = ctx.tick })` | The CLI host registers an event sink | Both leaves, with or without a payload |

For an immediate editor check, launch the following stdio server from the
repository root through your editor's Lua language client. In `raise-alert.lua`, request
completion after `args.`. In `patrol.lua`, request completion between the
quotes in `ctx.state.get("")`. [Step 5](#step-5--set-up-the-editor-workspace) covers selection
and refresh for larger workspaces.

```sh
"$work/bt" lsp --lua-dir examples/sentry/lua --tree examples/sentry/sentry.json
```

## What you generate for your own host

| Artifact | Source | Consumer |
|---|---|---|
| `surface_gen.go` | Go types, methods, and doc comments | The game's registry |
| Host API JSON | `registry.LuaLeafAPIMetadata()` | `bt describe --api` and `bt lsp --api` |
| LuaScript profile and contexts | Registry, leaf descriptors, and selected trees | Headless queries and Go tests |

The JSON files are useful when crossing a process boundary. In Go, the
[analysis API](#step-7--test-the-leaf) accepts these declarations directly.
Existing LuaLS projects can [keep their generated definitions](#keeping-luals-during-migration).

## Step 1 — Declare the surface as plain Go

A *group* embeds one of the markers below. Its exported methods define the
surface.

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

### Staging actions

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

The handle fixes this group's environment type to `*World`. The example's
`RallySquad` action also takes a `bt.BlackboardWriter[Squad]`, so the
generated `RegisterActions` expects a `*bt.LuaBridge[Squad, *World]`.

### Generated handles

`bt.Intents` is one of the handles the generator supplies. None appears in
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

The LuaScript profile calls this record `SummonerTarget`. LuaLS definitions
add the namespace, giving `BT.SummonerTarget` by default. Generated Go
identifiers stay derived from `LuaSummonerTarget`.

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

LuaScript sees the channel as effect metadata. A host that wants one
movement action per invocation enforces that in its own action bodies.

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

The published API includes this parameter description. LuaScript shows it
with the function's documentation. LuaLS has no separate parameter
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
func NewBridge() *bt.LuaBridge[Squad, *World] {
    bridge := bt.MustNewLuaBridge[Squad, *World]()
    RegisterFields(bridge, NewFields)
    RegisterQueries(bridge, NewQueries)
    RegisterActions(bridge, NewActions)
    RegisterSquadFields(bridge, NewSquadFields)
    RegisterSquadMethods(bridge, NewSquadMethods)
    return bridge
}
```

Use the same [registry constructor](../examples/codegen/registry.go) for
gameplay, editor tooling, and tests. Registering the generated enums here
makes their literals available to every consumer.

```go
func NewRegistry() (*bt.Registry[Squad, *World, bt.Empty], error) {
    registry := bt.NewRegistry[Squad, *World, bt.Empty]().SetLuaBridge(NewBridge())
    if err := RegisterSurfaceEnums(registry); err != nil {
        return nil, err
    }
    return registry, nil
}
```

## Step 4 — Publish the game API

The built-in CLI knows `ctx.env` and `ctx.emit`. Your game might expose
`ctx.observe()`, `ctx.visible()`, and `ctx.flee()`. Publish the raw
`LuaLeafAPISpec` from your game's registry so `bt` can read those
declarations without linking the game or loading its code. The JSON report
from `bt describe --json` wraps its own spec inside an `api` field.

Try this small exporter from the repository root. It uses the same
`codegen.NewRegistry` as the example's runtime tests.

```sh
cat > "$work/export.go" <<'GO'
package main

import (
    "encoding/json"
    "log"
    "os"

    "github.com/cafecito-games/bt/examples/codegen"
)

func main() {
    registry, err := codegen.NewRegistry()
    if err != nil {
        log.Fatal(err)
    }
    spec, err := registry.LuaLeafAPIMetadata()
    if err != nil {
        log.Fatal(err)
    }
    if err := json.NewEncoder(os.Stdout).Encode(spec); err != nil {
        log.Fatal(err)
    }
}
GO
go run "$work/export.go" > "$work/game-api.json"
"$work/bt" describe --profile --api "$work/game-api.json" > "$work/game-profile.json"
```

The example embeds its leaves in Go. To try the file-based workflow, copy
one into the temporary directory and declare it in a sibling manifest.

```sh
cp examples/codegen/lua/guard.lua "$work/guard.lua"
cat > "$work/guard.json" <<'JSON'
{"type":"lua:guard","api_version":1,"source_file":"guard.lua"}
JSON
"$work/bt" describe --context --api - --lua-leaf "$work/guard.json" \
  < "$work/game-api.json" > "$work/guard-context.json"
"$work/luascript" diagnose --json --profile "$work/game-profile.json" \
  --context "$work/guard-context.json" "$work/guard.lua"
```

`--profile` and `--context` produce separate JSON documents. Each accepts
`--api`, and `--context` requires exactly one `--lua-leaf` manifest. Add
`--tree` for shared memory. Its document must reference the selected leaf
type. Only one input may read stdin using `-`. The exports reject malformed
or unsupported declarations and report errors on stderr.

## Step 5 — Set up the editor workspace

Launch `bt lsp` as a stdio language server for the Lua files you author.
For the game example, give the editor the absolute paths corresponding to
the shell variables in this command and open the copy of `guard.lua`.

```sh
"$work/bt" lsp --api "$work/game-api.json" --lua-leaf "$work/guard.json"
```

For a directory like `examples/sentry/lua`, `--lua-dir` reads the JSON
manifests directly under that directory. Use repeated `--lua-leaf` flags
to select specific manifests when the directory contains other JSON files.
The server reserves stdin and stdout for the protocol. Pass file paths for
all declarations and omit `--json`. Each declaration can use up to 1 MiB
and 128 levels of JSON nesting. A server accepts up to 256 manifests
and 256 trees. A workspace accepts up to 256 manifests
and 256 trees. The server and the two contract exports limit each input
declaration to 1 MiB and 128 levels of JSON nesting.

- **Source selection.** Each manifest identifies a sibling `source_file`.
  The server matches its full file URI. A same-named file elsewhere uses
  the session default context, empty unless supplied by the client.
  If two manifests share a source, choose one explicitly. Duplicate leaf
  types also prevent startup.
- **Tree selection.** A leaf referenced by one supplied tree gets that
  tree's shared keys. Repeat `--tree` for disjoint leaves. Multiple matching
  trees produce a sorted list of candidates, so choose one per session.
  Each supplied tree must reference at least one selected leaf.
  A standalone leaf has no selected tree. Its context omits `Shared`, while
  a selected tree with zero keys has an empty `Shared` map.
- **Updates.** Queries and diagnostics use the editor's current text, even
  for incomplete, unsaved changes. Restart the server after changing the
  API, manifests, or tree files on disk. A client can also send the
  `luascript/setDocumentContext` notification with `{uri, context}` for an
  open document. Send a complete replacement. A valid update refreshes
  diagnostics without a text edit. An invalid update reports the error via
  `window/showMessage` and keeps the last good context. Closing and
  reopening restores the startup context.

Under the strict policy, a literal key must be declared in its scope.
With `--allow-dynamic-memory` on the built-in host, undeclared keys are
dynamic and declared keys stay typed. Use the same policy for exporting,
serving, and checking. A published `--api` supplies its own policy. An
unset memory key can read as `nil`, and `set(key, nil)` clears it. Host
blackboard fields have separate rules. Only writable fields are offered
by the host's `ctx.blackboard.set`, and `nil` cannot clear a host field.

## Step 6 — Write a leaf

LuaScript binds the function that the file returns. Both a named function
and `return function(ctx, args) ... end` work. This guard uses no arguments
from a manifest, so it only declares its first parameter.

```lua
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

Try changing `"speed"` to `"speeed"` in the editor. The enum comes from
the host's registered `Stat` values. For a list example, see
[scout.lua](../examples/codegen/lua/scout.lua). `ctx.visible()[1]` has
the same record type as a non-nil `ctx.observe()`, so completing
`nearest.` offers `ref`, even when the runtime list happens to be empty.

## Step 7 — Test the leaf

Go tests can analyze the original source of an embedded leaf without
files or a subprocess. Use `github.com/cafecito-games/luascript/pkg/analysis`
for the upstream types. In the codegen tests, `guardLeaf` is a `[]byte`
populated by `//go:embed lua/guard.lua`.

```go
registry, err := codegen.NewRegistry()
require.NoError(t, err)
profile, err := registry.LuaProfile()
require.NoError(t, err)
validated, err := analysis.ValidateProfile(profile)
require.NoError(t, err)

leaf := bt.LuaLeafDescriptor{
    Type:       "lua:guard",
    APIVersion: bt.LuaLeafAPIVersion,
    SourceName: "lua/guard.lua",
    Source:     guardLeaf,
}
document, err := registry.LuaDocumentContext(leaf, nil)
require.NoError(t, err)
result, err := bt.AnalyzeLua(validated, document, leaf.Source, analysis.DiagnoseOptions{})
require.NoError(t, err)
require.True(t, result.OK, "%v", result.Diagnostics)
```

Reuse the validated profile across leaves. The Go error reports an invalid
input or a failed pass. Check `result.OK` too, since source errors and
incomplete analysis are reported in the result.

Choose the declaration source that matches your host.

| Input | Go API |
|---|---|
| Manifest and optional tree, before compilation | Decode with `bt.DecodeLuaLeafManifest` and `bt.DecodeLuaTreeDeclarations`. Pass the descriptor and a `*bt.TreeDocument` to `registry.LuaDocumentContext`. Use `nil` for a standalone leaf. |
| Published API | Decode with `bt.DecodeLuaLeafAPISpec`. Call `bt.BuildLuaProfile(spec)` and `bt.BuildLuaDocumentContext(spec, leaf, tree)`. |
| Compiled set or overlay | Call `set.LuaDocumentContext(leaf.Type, treeName)` on the active set. This includes externally supplied shared keys and replacements. Iterate `set.LuaLeafTrees(leaf.Type)` to analyze every matching tree. An empty tree name selects the sole match, returns a standalone context for an unused leaf, or reports ambiguity. |

The [codegen tests](../examples/codegen/luaprofile_test.go) check the real
embedded leaves and introduce mistakes in memory. The [swarm tests](../examples/swarm/luaprofile_test.go)
exercise a custom memory codec and an overlay. Register a codec with
`bridge.RegisterMemoryCodec`, and set `LuaType` on its `bt.MemoryCodec` to
publish a concrete Lua type. Opaque values remain dynamic, and the host still
validates actual values at runtime.

## Step 8 — Guard it in CI

`bt check` compiles and probes Lua leaves and builds the supplied trees.
`--analyze-lua` adds a static pass after those checks, with no additional
VM calls. The pass checks each distinct leaf type once per referencing tree
and checks unused descriptors as standalone leaves. Supply every applicable
tree to catch scripts that work under one shared schema and fail under
another. For custom game surfaces, run the Go tests above or diagnose
against the exported game contracts. `bt check` uses the CLI registry.

```sh
go test -count=1 ./examples/... ./cmd/bt/... ./pkg/bt
"$work/bt" check --analyze-lua --json --lua-dir examples/sentry/lua examples/sentry/sentry.json
"$work/bt" test --lua-dir examples/sentry/lua --cases examples/sentry/cases.json examples/sentry/sentry.json
```

For `bt check`, use the exit status in CI. A check with definite errors
or incomplete analysis exits `1` with `ok: false`. A budget warning can
indicate incomplete analysis, so preserve its severity and inspect the
overall result. Incorrect usage exits `2`. JSON ranges count lines and
UTF-16 code units from zero. The text report displays one-based locations.

For `luascript diagnose`, exit `0` means the query ran. Inspect the returned
diagnostics even on success. In a Go host, fail the test on either a
non-nil error or `!result.OK`.

Static analysis cannot establish how actions, quotas, or rollback behave
across ticks. Keep runtime scenarios and host tests for those guarantees.
The [sentry fixture](../examples/sentry/cases.json) checks the alert and
patrol paths. Profile export, context export, headless diagnosis, and the
editor server run without executing a leaf.

## Keeping LuaLS during migration

Existing `---@param ctx BT.Context` and `---@return BT.Decision` annotations
can stay in place. For a LuaLS workspace, keep `.luarc.json`, generated
definitions, and any parameter annotations. Try `bt lsp` on one leaf
directory at a time. Configure a single language server per buffer to avoid
duplicate diagnostics.

The example still guards the generated LuaLS definitions in
[`TestCommittedDefinitionsAreCurrent`](../examples/codegen/surface_test.go).
Regenerate the bridge and definitions together with
`go generate ./examples/codegen`. The same host can call
`registry.LuaDefinitions(bt.LuaDefinitionsOptions{Namespace: "BT"})`
or render a published API from the command line.

```sh
"$work/bt" describe --definitions --api "$work/game-api.json" --namespace BT > "$work/game.d.lua"
"$work/luascript" describe --luarc
"$work/luascript" describe --definitions > "$work/sandbox.d.lua"
```

For the CLI registry, omit `--api`. Check the committed sentry definitions
against current output with the following commands.

```sh
"$work/bt" describe --definitions > "$work/bt.d.lua"
diff examples/sentry/tools/lua/bt.d.lua "$work/bt.d.lua"
```

Put the definition files in the workspace's library directory and merge
the builtin settings from `--luarc` into [.luarc.json](../examples/sentry/.luarc.json).
If you already run `lua-language-server --check examples/codegen --checklevel=Information`,
you can keep that separate LuaLS check alongside the Go suite.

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
