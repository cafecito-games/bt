# bt

**Deterministic, extensible behavior trees for Go 1.26 with sandboxed Lua 5.5 leaf nodes powered by [luascript](https://github.com/cafecito-games/luascript).**

`bt` provides a reactive behavior tree engine designed for realtime game servers and simulations where native Go nodes and untrusted, designer-authored Lua leaves share the same tree, blackboard, and deterministic tick loop.

## Key Properties

- **Hybrid generic blackboard (`Blackboard[B]`):**
  - Embed a typed host Go struct `B` by value (zero allocations on native Go ticks) with opt-in `bt:"name[,readonly][,maxbytes=N]"` tags that compile once into lazy `luascript.HandleType` projections.
  - Or use `bt.SimpleBlackboard` (`Blackboard[bt.Empty]`) with compile-time-safe `bt.Key[T]` tokens when you don't need a custom struct.
  - Built-in host-owned typed **tree-shared memory** (`shared_blackboard_keys`) and **per-node-instance private state** (`state_keys`), with pluggable custom memory types (`MemoryTypeCodec`).
- **Transactional rollback on Lua faults:**
  - `running` / `success` commits staged host struct changes, script memory, and staged host intents.
  - `failure` commits staged host struct and script memory while discarding intents.
  - Any Lua fault (runtime error, invalid status, host-call limit, per-call or per-tick quota exhaustion) rolls back **everything**, records a bounded `LuaFault`, and returns `Failure`.
- **Fail-closed JSON tree compiler & immutable `TreeSet` overlays:**
  - Rejects unknown fields, trailing tokens, explicit `null`, empty strings where invalid, duplicate keys, non-canonical key casing, unpaired UTF-16 surrogates, duplicate labels, and structural size overruns (`MaxNodes`, `MaxDepth`).
  - Supports build-time parameter `bind`, conditional `include_when`, tracing (`BuildTraced`), deterministic `RenderTree`, and machine-readable metadata (`LuaLeafAPIMetadata`).
- **AI-agent-friendly Cobra CLI (`cmd/bt`):**
  - `bt describe --json`, `bt check --json`, `bt render --json`, `bt run --json`, and `bt test --json --cases <file>` emit structured JSON diagnostics and predictable exit codes (`0` ok, `1` validation/test/fault failure, `2` invalid invocation).

## Install

```sh
go get github.com/cafecito-games/bt/pkg/bt
```

## Quick Start

Run the included guard example (combining native Go nodes, a struct-backed ECS blackboard, and a sandboxed Lua leaf):

```sh
go run ./examples/guard
```

Or use the CLI to inspect, validate, render, run, and test behavior trees:

```sh
go run ./cmd/bt describe --json
go run ./cmd/bt check --json --lua-dir ./lua ./tree.json
go run ./cmd/bt render --json --lua-dir ./lua ./tree.json
go run ./cmd/bt run --json --lua-dir ./lua --env '{"hp": 20}' ./tree.json
go run ./cmd/bt test --json --lua-dir ./lua --cases ./cases.json ./tree.json
```

## Development

Requires Go 1.26+, [Task](https://taskfile.dev), and `golangci-lint` v2.

```sh
task ci
```

## License

MIT License. See [LICENSE](LICENSE).
