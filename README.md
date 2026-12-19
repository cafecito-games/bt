<div align="center">

<img src="assets/logo.svg" alt="bt" width="140" height="140">

# bt

**Deterministic behavior trees for Go, with sandboxed Lua 5.5 leaves.**

Native Go nodes and untrusted, designer-authored Lua share one tree, one typed
blackboard, and one deterministic tick loop.

[![Go Reference](https://pkg.go.dev/badge/github.com/cafecito-games/bt.svg)](https://pkg.go.dev/github.com/cafecito-games/bt/pkg/bt)
[![Go Report Card](https://goreportcard.com/badge/github.com/cafecito-games/bt)](https://goreportcard.com/report/github.com/cafecito-games/bt)
[![PR Checks](https://github.com/cafecito-games/bt/actions/workflows/pr-checks.yml/badge.svg)](https://github.com/cafecito-games/bt/actions/workflows/pr-checks.yml)
[![Go 1.26](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](https://go.dev/dl/)
[![MIT License](https://img.shields.io/badge/license-MIT-7C5CFF)](LICENSE)

</div>

---

`bt` is a reactive behavior tree engine built for realtime game servers and
simulations. It exists to answer one question: **how do you let designers ship
AI logic without letting them crash, stall, or corrupt the server?**

The answer here is a strict, fail-closed compiler, a typed host blackboard, and
a Lua sandbox with hard execution budgets and transactional rollback — all of it
deterministic, and all of it inspectable from a CLI that speaks JSON.

```sh
go get github.com/cafecito-games/bt/pkg/bt
```

## Why bt

| | |
|---|---|
| **Deterministic** | Same tree, same blackboard, same inputs → same trace, same ordering, same rendered output. Map iteration never leaks into results. |
| **Fail-closed** | The compiler rejects unknown fields, `null`, empty strings, duplicate keys, non-canonical casing, unpaired UTF-16 surrogates, duplicate labels, trailing tokens, and size overruns. A tree that compiles is a tree that runs. |
| **Sandboxed** | Lua leaves get no `io`, no `os`, no `debug`, no filesystem `require`, no bytecode loading — only the host surface you register, charged against per-call and per-tick budgets. |
| **Transactional** | A faulting leaf rolls back every staged blackboard field, memory write, and host intent, records a bounded diagnostic, and returns `Failure`. The tick keeps going. |
| **Lean native path** | Your host blackboard struct is embedded by value, so ticking native nodes and composites adds no heap allocations of its own. Lua projections are built lazily, only when a Lua leaf actually runs. |
| **Agent-friendly** | Every CLI command emits structured JSON with stable diagnostic codes and predictable exit codes, so humans and AI coding agents read the same output. |

## Quick start

### 1. Define your world

A host blackboard is a plain Go struct. `bt` tags mark which fields Lua may see,
and how:

```go
type GuardBlackboard struct {
    HomeX    int32  `bt:"home_x,readonly"`
    Waypoint int32  `bt:"waypoint"`
    Alerted  bool   `bt:"alerted"`
    Note     string `bt:"note,maxbytes=32"`
}

type WorldEnv struct {
    SelfHP  int32
    Actions []string
}
```

`Blackboard[B]` persists across ticks. `Env` is per-tick: read the world through
it, accumulate outputs into it.

### 2. Write native nodes

```go
type Tick = bt.Tick[GuardBlackboard, *WorldEnv]

type PatrolNode struct{}

func (*PatrolNode) Tick(tick *Tick) bt.Status {
    tick.Blackboard.Data.Waypoint++
    tick.Env.Actions = append(tick.Env.Actions, "patrol")
    return bt.Running
}
```

### 3. Expose a host surface to Lua

Nothing reaches Lua that you did not register. Fields are lazy and read-only;
actions are charged and mutating.

```go
bridge := bt.MustNewLuaBridge[GuardBlackboard, *WorldEnv]()

bridge.Field(
    "self_hp",
    bt.LuaFieldDoc{Name: "self_hp", Type: "int32", Description: "Current health points."},
    luascript.Int(100),
    func(session *bt.LuaSession[GuardBlackboard, *WorldEnv]) luascript.Value {
        return luascript.Int(int64(session.Env().SelfHP))
    },
)

bridge.Action(
    "flee",
    bt.LuaActionDoc{Name: "flee", Returns: "bool", Description: "Emit a flee action toward home."},
    luascript.Bool(false),
    func(session *bt.LuaSession[GuardBlackboard, *WorldEnv], _ *bt.HostCall) (luascript.Value, error) {
        session.Blackboard().Alerted = true
        session.MarkBlackboardDirty()
        session.StageIntent(func(env *WorldEnv) {
            env.Actions = append(env.Actions, "flee-home")
        })
        return luascript.Bool(true), nil
    },
)
```

`StageIntent` is the important part: the mutation is queued, not applied. It
lands only if the leaf returns `running` or `success`.

Events are the one channel the engine owns rather than leaving to each host.
Register a sink and `ctx.emit(name, payload)` appears on `ctx` with fixed
semantics: the engine validates the name, converts the payload, and stages the
event so it reaches your sink in emission order only on `running` or `success`:

```go
bridge.WithEventSink(func(env *WorldEnv, event bt.Event) {
    env.Events = append(env.Events, event)
})
```

`bt.Event` carries the name and a JSON-compatible payload (`nil`, `bool`,
`int64`, `float64`, `string`, `[]any`, or `map[string]any`). A name must be
non-empty valid UTF-8 of at most 64 bytes, and a payload may nest at most 16
levels; anything else makes `ctx.emit` return `false` without staging. Because
the rules live in the engine, `expect_events` in a `bt test` fixture means the
same thing in your host as it does in the CLI. Without a sink there is no
`ctx.emit`, and `emit` is reserved on `ctx` either way.

Host actions can name their own channels through `bt.LuaActionDoc.Channel`;
`bt describe --json` lists every channel with the actions that stage onto it.

### 4. Compile and tick

```go
registry := bt.NewRegistry[GuardBlackboard, *WorldEnv, GuardParams]().
    MustRegisterNode(&PatrolNode{}).
    SetLuaBridge(bridge)

treeSet, err := registry.CompileTreeSet(
    map[string][]byte{"city-guard.json": treeJSON},
    bt.CompileOptions{LuaLeaves: []bt.LuaLeafDescriptor{fleeLeaf}},
)

root := treeSet.MustBuild("city-guard", GuardParams{FleeHP: 30})
runtime, _ := bt.NewLuaRuntime(bt.DefaultLuaLimits())
blackboard := &bt.Blackboard[GuardBlackboard]{Data: GuardBlackboard{HomeX: 10}}

status := root.Tick(&Tick{
    Number:     1,
    Blackboard: blackboard,
    Env:        &WorldEnv{SelfHP: 20},
    Lua:        runtime,
})
```

The complete, runnable version lives in [`examples/guard`](examples/guard):

```console
$ go run ./examples/guard
tick 1 (hp=100): status=running actions=[patrol->1] alerted=false note="" waypoint=1
tick 2 (hp=20): status=running actions=[flee-home] alerted=true note="wounded" waypoint=1
```

## Tree documents

Trees are strict JSON. The compiler is deliberately unforgiving — a typo is a
compile error, never a silently ignored field.

```json
{
  "schema_version": 1,
  "name": "sentry",
  "shared_blackboard_keys": [
    { "name": "alert_level", "type": "int32", "default": 0 }
  ],
  "root": {
    "type": "Selector",
    "children": [
      { "type": "lua:raise-alert", "label": "alert", "params": { "threshold": 25 } },
      { "type": "Succeeder", "label": "idle", "child": { "type": "lua:patrol" } }
    ]
  }
}
```

| Field | Purpose |
|---|---|
| `type` | A registered native node type, or a `lua:<kebab-id>` leaf. |
| `label` | Stable name for tracing and test assertions. Unique per tree. |
| `params` | Literal values bound to the node struct's exported fields. |
| `bind` | Resolves a field from build-time parameters `P` instead of a literal. |
| `include_when` | Named predicate over `P`; the subtree is omitted when false. |
| `comment` | Authoring notes, ignored by the compiler. |
| `children` / `child` | Composite and decorator subtrees. |

Built-in nodes are `Sequence`, `Selector`, `Succeeder`, and `Not`. The
composites are **reactive**: each tick restarts at index 0, so a condition
earlier in the list can interrupt a running child when the world changes.

### Built once, reused many times

`CompileTreeSet` compiles a whole directory into an immutable `TreeSet`.
`Build(name, params)` then instantiates it per entity, resolving `bind` and
`include_when` against that entity's parameters. `Overlay` layers a variant set
(a mod, a difficulty tier, a live A/B arm) on top of a base set and validates
the two together, producing a new immutable set and leaving the base untouched.

### Repeated native evaluation

For a long-lived tree with fixed topology, call `bt.CompileReactive(root, approve)`
after a successful build. The predicate should accept only known native leaf
types. The result is an opaque executable and `true`, or the original root and
`false` for unsupported trees, including Lua and tracing. Tick the returned
node in either case. Use the normal build for rendering and inspection.

The plan shares the input's leaf instances. Build independently for each
entity, and compile again when replacing the root. A host that reuses inputs
must separately ensure that every approved leaf consumes the tick and all
borrowed data synchronously. See the [measurements and tradeoffs](docs/native-performance.md)
before opting in. Building takes longer, and short and wide traversals can
be slower.

## Lua leaves

A leaf is a `.lua` file plus a JSON manifest declaring its type, parameters, and
private state keys:

```json
{
  "type": "lua:raise-alert",
  "api_version": 1,
  "source_file": "raise-alert.lua",
  "params": [{ "name": "threshold", "kind": "int32" }]
}
```

```lua
---@param ctx BT.Context
---@param args { threshold: integer }
---@return BT.Decision
local function raise_alert(ctx, args)
	if ctx.env.hp >= args.threshold then
		return "failure"
	end

	ctx.blackboard.custom.set("alert_level", 2)
	ctx.emit("alert", { tick = ctx.tick })
	return "success"
end

return raise_alert
```

The module returns a function. The function returns `"running"`, `"success"`, or
`"failure"` — anything else is a fault. The `---@` annotations are not required
by the runtime; they are what gives designers autocomplete and errors in their
editor. See [Editor tooling](#editor-tooling) below.

### What `ctx` holds

| | |
|---|---|
| `ctx.tick` | The authoritative simulation tick number. |
| `ctx.blackboard.<field>` | Your `bt`-tagged host struct fields, live against staged writes. |
| `ctx.blackboard.set(name, value)` | Writes a non-`readonly` host field, type- and size-checked. |
| `ctx.blackboard.custom` | Tree-shared typed memory (`get` / `set` / `clear`). |
| `ctx.state` | Per-node-instance private memory, keyed by the node's position in the tree. |
| `ctx.emit(name, payload)` | Stages an event on the engine-owned `events` channel, when the host registered a sink. |
| your fields, queries, actions | Whatever the bridge registered. |

`ctx`, `ctx.blackboard`, and `ctx.state` are frozen proxies: assignment raises,
`pairs` iterates in sorted order, and the memo cache is invalidated on every
mutating host call so staged writes are immediately visible.

Memory is **strict** by default: reading or writing an undeclared key is a
fault, not a silent `nil`. `--allow-dynamic-memory` relaxes this to a bounded
dynamic policy for prototyping.

### Commit semantics

| Leaf outcome | Host fields | `ctx.state` + shared memory | Staged intents | Returns |
|---|---|---|---|---|
| `running` | commit | commit | commit | `Running` |
| `success` | commit | commit | commit | `Success` |
| `failure` | commit | commit | **discard** | `Failure` |
| fault | **roll back** | **roll back** | **roll back** | `Failure` |

A fault is any of: a Lua runtime error, an invalid status return, an undeclared
strict memory access, host-call exhaustion, or a per-call or per-tick budget
overrun. It is recorded as a bounded `LuaFault` with a reason code, and the
tree keeps ticking.

### Editor tooling

Lua leaves are authored by people who do not read the Go host. Give them a
typed `ctx` and the sandbox becomes discoverable: autocomplete on
`ctx.blackboard.custom`, a red squiggle on `ctx.staet`, and hover docs on every
action you registered.

Two generated artifacts drive this, both consumed by
[lua-language-server](https://luals.github.io).

**1. The sandbox surface** — which Lua 5.5 builtins actually exist.
[luascript](https://github.com/cafecito-games/luascript) emits both pieces:

```sh
luascript describe --luarc        # .luarc.json snippet disabling absent builtins
luascript describe --definitions  # ---@meta definitions for the sandbox stdlib
```

**2. The host surface** — your `ctx`. `bt` generates this from the registry, so
the definitions cannot drift from the bridge they describe. Which Lua type each
Go value becomes is luascript's own answer, the same one it gives for the
sandbox surface above, so the two files cannot disagree:

```sh
bt describe --definitions > tools/lua/bt.d.lua
```

That command types the built-in CLI surface. Your own host registers its own
fields and actions, so generate from your own registry instead — `--namespace`
is the class and alias prefix:

```go
definitions, err := registry.LuaDefinitions(bt.LuaDefinitionsOptions{
    Namespace: "UzirBT",
    Header:    []string{"Generated from the host registry. Do not edit."},
})
```

The output is one `---@class` per structured value and one `---@field` per
context field, query, and action, with every `description` carried through as
hover documentation:

```lua
---@meta _

---The status a leaf returns.
---@alias BT.Decision
---| "failure"
---| "running"
---| "success"

---@class BT.State
---@field clear fun(key: string): boolean # Stages clearing key in this node instance's private script memory; returns false on an undeclared key.
---@field get fun(key: string): boolean | integer | number | string | nil # Reads the staged or committed value of key in this node instance's private script memory; faults under the strict memory policy when the key is undeclared, and returns nil when the key is unset.
---@field set fun(key: string, value: boolean | integer | number | string | nil): boolean # Stages a validated write into this node instance's private script memory, or clears the key when value is nil; returns false without mutating on an undeclared key, a type mismatch, or an oversized string.

---@class BT.Context
---@field blackboard BT.Blackboard # Host blackboard fields plus tree-shared host-owned typed script memory (custom).
---@field emit fun(name: string, payload?: any): boolean # Stages an event emitted if the leaf returns running or success; discarded on failure or fault.
---@field env table # Read-only frozen table decoded from the tick's JSON --env input (empty table when omitted).
---@field state BT.State # Host-owned typed memory private to this node instance, declared by the leaf's state_keys.
```

Structure comes from the spec, not from naming luck. A query named
`blackboard.custom.get` becomes a method on the class generated for
`ctx.blackboard.custom`; a `LuaFieldDoc` with nested `Fields` becomes its own
class; `list<table>` becomes `Class[]`; `ReturnFields` types a table return;
and a method shadows a same-named field, so a callable field documents as a
function signature. Rendering fails closed if a method nests under a context
field that does not exist, rather than silently dropping it.

Drop both definition files into one directory and point the workspace at it:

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

Commit the generated definitions so a fresh checkout has working editors, and
guard them in CI — the output is deterministic, so a diff is the whole check:

```sh
diff <(bt describe --definitions) tools/lua/bt.d.lua
```

[`examples/sentry`](examples/sentry) is a working instance of this layout:
`.luarc.json`, a generated `tools/lua/bt.d.lua`, and annotated leaves. It checks
clean, and a mistyped field is a real error:

```console
$ lua-language-server --check examples/sentry --checklevel=Information
Diagnosis completed, no problems found

$ lua-language-server --check examples/sentry --checklevel=Information   # after a typo
examples/sentry/lua/patrol.lua:6:6 [Warning] Undefined field `staet`. (undefined-field)
```

Run that alongside `bt check` and a mistyped field never reaches a tree
document.

### Budgets

`DefaultLuaLimits()` gives every leaf 10,000 execution units, 128 KiB, and 32
host calls per invocation, under a per-tick aggregate ceiling of 500,000 units
and 16 MiB. One pathological leaf cannot starve the tick; exceeding a budget is
a fault, which is a rollback, which is a `Failure`.

## CLI

The `bt` command compiles, renders, runs, and tests trees from disk. Every
command takes `--json`; exit codes are `0` ok, `1` validation/test/fault
failure, `2` invalid invocation.

```sh
brew install cafecito-games/tap/bt
# or
go install github.com/cafecito-games/bt/cmd/bt@latest
```

The examples below use [`examples/sentry`](examples/sentry), which is the tree
and leaves shown above.

### `bt check` — strict validation

```console
$ bt check --lua-dir examples/sentry/lua examples/sentry/sentry.json
ok: 1 tree(s), 2 lua leaf(s) validated
```

Failures carry a machine-readable code, source, and path:

```json
{
  "ok": false,
  "diagnostics": [
    {
      "code": "lua_leaf_descriptor",
      "source": "patrol.json",
      "path": "descriptor",
      "message": "bt: lua leaf \"lua:patrol\" (patrol.json): descriptor: json: unknown field \"source\""
    }
  ]
}
```

### `bt render` — deterministic outline

```console
$ bt render --lua-dir examples/sentry/lua examples/sentry/sentry.json
Selector
  lua:raise-alert(threshold=25)
  Succeeder
    lua:patrol
```

### `bt run` — tick it

```console
$ bt run --json --lua-dir examples/sentry/lua --env '{"hp":10}' examples/sentry/sentry.json
{
  "ok": true,
  "name": "sentry",
  "ticks": [
    {
      "tick": 1,
      "status": "success",
      "trace": [
        { "path": "root.children[0]", "label": "alert", "status": "success" },
        { "path": "root", "status": "success" }
      ],
      "events": [{ "name": "alert", "payload": { "tick": 1 } }],
      "blackboard": { "alert_level": 2 }
    }
  ],
  "metrics": {
    "total_calls": 1,
    "success_calls": 1,
    "fault_calls": 0,
    "total_execution_units": 936,
    "total_memory_bytes": 14089
  }
}
```

Useful flags: `--ticks N`, `--env-file`, `--blackboard`, `--fail-on-fault`, and
per-call overrides `--max-execution-units`, `--max-memory-bytes`,
`--max-host-calls`.

### `bt test` — declarative scenarios

Fixtures assert status, active labels or paths, emitted events, blackboard
state, node state, and fault reasons, tick by tick:

```json
{
  "cases": [
    {
      "name": "raises alert when wounded",
      "ticks": [
        {
          "env": { "hp": 10 },
          "expect_status": "success",
          "expect_active_labels": ["alert"],
          "expect_events": [{ "name": "alert", "payload": { "tick": 1 } }],
          "expect_blackboard": { "alert_level": 2 },
          "expect_no_faults": true
        }
      ]
    }
  ]
}
```

```console
$ bt test --lua-dir examples/sentry/lua --cases examples/sentry/cases.json examples/sentry/sentry.json
PASS raises alert when wounded
PASS patrols while healthy
summary: 2 passed, 0 failed
```

### `bt describe` — the machine-readable contract

`bt describe --json` dumps the schema version, built-in node types, parameter
kinds, memory value types, context fields, host queries and actions, the named
side-effect channels those actions stage onto, every Lua limit, the commit
semantics table, and the full list of fault reasons. Point a
code generator or an AI agent at it rather than hardcoding the surface.

`bt describe --definitions` renders the same contract as Lua Language Server
type definitions — see [Editor tooling](#editor-tooling).

## Examples

New to the Lua authoring path? [`docs/tutorial.md`](docs/tutorial.md) walks a
host from plain Go declarations to designers writing leaves with autocomplete
and hover docs.

| | |
|---|---|
| [`examples/guard`](examples/guard) | Native Go nodes, a struct-backed ECS blackboard, a custom Lua bridge, and build-time parameter binding. |
| [`examples/sentry`](examples/sentry) | A CLI-only tree: shared blackboard keys, two typed Lua leaves, a scenario fixture, and a `lua-language-server` workspace. |
| [`examples/codegen`](examples/codegen) | The generated path: a host surface declared as plain Go, with `bt codegen` producing the bridge and the editor types. |
| [`examples/swarm`](examples/swarm) | A town of behavior trees under load: tree documents with `bind`, `include_when`, and an `Overlay` tier, a custom memory value type, and a report of what ticking it costs in time, allocations, and Lua budget. |

### Measuring a population

[`examples/swarm`](examples/swarm) exists to answer what the engine costs at
population scale. It builds a town of five archetypes -- native-only, cheap
Lua, per-node state, record handles, and a commander writing tree-shared typed
memory -- ticks it single-threaded and deterministically, and reports each
phase separately, so the one-time compile and build costs never hide inside the
per-tick numbers.

```sh
go run ./examples/swarm                        # 2000 entities, 600 ticks
go run ./examples/swarm --only guard           # isolate one archetype
go run ./examples/swarm --cpuprofile cpu.out   # also --memprofile, --trace
task bench                                     # per-archetype and per-phase benchmarks
```

Two things it is built to make visible. First, the gap between the two leaf
kinds: a native node ticks in nanoseconds and allocates nothing, while entering
a Lua leaf is a flat per-invocation charge that does not amortize across a tick,
so what bounds a frame is how many Lua leaves it invokes rather than how much
work each one does. Second, that `TickExecutionUnitBudget` and
`TickMemoryByteBudget` are aggregates held by the `LuaRuntime`: one runtime
ticking a whole population spends them across every entity, not per tree, so a
host ticking thousands of entities through one runtime sizes them for the
population. The example does, and `--default-lua-limits` reproduces what
happens when it does not.

## Development

Requires Go 1.26+, [Task](https://taskfile.dev), and `golangci-lint` v2.

```sh
task ci          # format check, tidy check, vet, lint, race tests, CGO-disabled build
task test        # full suite, uncached
task test:race   # race detector
task bench       # benchmarks with allocation counts
task format      # gofmt + goimports + go mod tidy
```

`pkg/bt` depends only on the standard library and
[luascript](https://github.com/cafecito-games/luascript). Contributions must
preserve deterministic compilation, deterministic evaluation, fail-closed
validation, quota accounting, and transactional rollback on Lua faults.

## License

MIT. See [LICENSE](LICENSE).
