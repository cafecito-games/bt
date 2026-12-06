# Repository Guidelines

## Project Structure and Module Organization

- `pkg/bt/` exposes the behavior tree engine, generic typed blackboard, strict document compiler, `TreeSet` overlays, tracing, deterministic rendering, and sandboxed `luascript` leaf runtime.
- `cmd/bt/` contains the Cobra CLI (`describe`, `check`, `render`, `run`, `test`) with `--json` structured diagnostics designed for both humans and AI agents.
- `examples/` contains runnable examples demonstrating turnkey key-value blackboards and ECS-style struct-backed blackboards with Lua leaves.
- Tests live alongside Go source in `*_test.go` files.

## Build, Test, and Development Commands

Use Go 1.26 or later, Task, and golangci-lint v2. Run these commands from the repository root.

- `task ci` runs formatting checks, module tidiness, vet, lint, race tests, and a CGO-disabled build.
- `task build` compiles all packages with `CGO_ENABLED=0`.
- `task test` runs the full test suite without caching. Use `task test:race` for race detection and `task bench` for benchmarks with allocation counts.
- `task format` formats Go files and tidies module dependencies. Use `task format:check` to check formatting and `task lint` to run the linter.

## Coding Style and Naming

Use tabs for Go indentation and standard Go naming. Use MixedCaps for identifiers, avoid uncommon abbreviations in variable names, and document exported symbols in `pkg/bt/`. The formatter applies simplified `gofmt` and `goimports`, with module-local imports grouped separately. Keep `pkg/bt/` pure Go depending only on the standard library and `github.com/cafecito-games/luascript`. Preserve deterministic compilation, deterministic evaluation, fail-closed validation, quota accounting, and transactional rollback on Lua faults.

## Testing Guidelines

Use Go's `testing` package and Testify assertions. Name tests `Test<Behavior>` and benchmarks `Benchmark<Behavior>`. Cover compilation errors, tree execution, blackboard projection and rollback, Lua quota limits, and CLI JSON reports.

## Using the CLI

Run from a checkout with `go run ./cmd/bt` or build a binary with `go build ./cmd/bt`:

- `bt describe --json` outputs the schema version, built-in nodes, memory types, Lua API limits, and commit semantics.
- `bt check --json [--lua-dir <dir>] <tree.json>` strictly validates tree documents and Lua leaves.
- `bt render --json [--lua-dir <dir>] <tree.json>` renders a deterministic tree outline and labels.
- `bt run --json [--lua-dir <dir>] [--ticks N] <tree.json>` ticks a tree and reports traces, emitted events, blackboard state, and Lua usage.
- `bt test --json [--lua-dir <dir>] --cases <cases.json> <tree.json>` runs declarative multi-tick scenario fixtures.
