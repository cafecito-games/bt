# Native reactive evaluation

**Recommendation.** Offer the plan as an opt-in for long-lived, fixed,
branch-heavy native trees. Both population batches improved by over 20%
with zero tick allocations. Cluster AI improved 12.1% across six pairs, with no clear p95 win.
Keep normal builds for short-lived roots, inspection and shallow or wide
trees. The higher construction cost and variable join timings rule out a
blanket switch. Uzir and LuaScript remain unchanged.

## Scope and method

Compared bt `074cd0749707d71db68210390eb3453f19fc097e` (origin/main and v0.10.0)
with the benchmarks from `08ed700e671f8747cda9f30fa819a2454e2c4ae4` and
the opt-in plan at `735184b23e8f3a29b1ce9e1e64f258eb08ad5224`.
Linux 6.8.0-151-generic amd64, Ryzen 7 PRO 8845HS, Go 1.26.12,
GOMAXPROCS=2, normal GC. LuaScript v0.7.0 throughout, Forge v0.4.0 in Uzir.
Unless noted, rows show medians of six fresh processes per side in alternating AB/BA pairs.
Deltas are medians of within-pair percentage changes. Ranges are min–max.
Profiles and state dumps ran separately. Shared machine, no CPU pinning.
A preliminary server series overlapped unrelated builds (cluster maxima
above 100 ms on both sides). We repeated the entire series, polling for
builds every 400 ms and retrying interrupted pairs.

## Why this approach

The initial batch CPU profile sampled 36.3% flat in Selector, 26.2% in
Sequence and 25.8% in the probe. Composite samples include indirect calls
and loads through child interfaces. They do not isolate cache misses.
There are no type assertions or allocations in either composite loop.
Go reported inlining cost 81 against a budget of 80. Replacing both switches
with two status comparisons and a direct return preserved unknown statuses
but moved the cheap batch from 25.23 to 25.75 ns and scans from 34.7 to
35.0 ns in six 150 ms pairs. Rejected.

Documents fix node kinds, paths and parameter resolvers. Overlays can change
the document, and Build selects children and binds fields per entity.
CompileReactive therefore takes an already built graph. It checks the whole
tree before emitting 24-byte instructions on amd64. Reverse emission makes
the next sibling available when wiring success, failure and invalid-status
destinations. Running terminates immediately. Each tick starts at the entry
with a local cursor. No shared cache, new leaf copies or persistent decisions.
An earlier 32-byte prototype looked weak on the population scan. Signed
16-bit destinations bound the final representation to 32,767 nodes with
fallback beyond that limit.

The plan owns a snapshot of the topology and shares the input's leaf instances.
Use separate builds for separate entities. Keep normal builds for graph
inspection, rendering, mutable topology and traces. Lua, wrappers implementing
NodeUnwrapper and tracing fall back even with a permissive predicate.
Custom nodes require an explicit concrete allowlist. Approval alone cannot
prove that inputs are safe to reuse.

## Library measurements

Median ns/tick, with observed ranges for the population cases. The
8,192-root round robin uses separate boards and cycles through all four
shapes. Scan adds a minimum over eight distances per leaf. All tick rows
allocated 0 B and 0 objects. Visits matched in every pair (4.832 per
batch tick with or without the scan).

| Workload | Base | Plan | Paired |
|---|---:|---:|---:|
| Batch | 24.70 (24.31–25.23) | 18.70 (18.29–19.21) | −24.0% |
| Batch with scan | 34.23 (33.73–35.47) | 27.09 (26.85–27.30) | −20.9% |
| Melee | 27.83 | 16.68 | −40.0% |
| Ranged | 24.23 | 15.04 | −38.6% |
| Passive | 7.11 | 6.55 | −8.0% |
| Guard | 21.45 | 12.46 | −42.2% |
| Early success | 4.65 | 5.20 | +11.6% |
| Early failure | 4.85 | 5.30 | +9.2% |
| Running | 6.97 | 6.38 | −9.3% |
| Deep (24 levels) | 177.8 | 49.55 | −71.9% |
| Wide (64 leaves) | 117.1 | 124.0 | +6.5% |
| Traced fallback | 74.02 | 63.80 | −13.3% |
| Lua control | 533.4 | 545.0 | +2.0% |

The plan skips repeated composite calls but still loads a successor after
each leaf. Short and flat loops offer little to remove. The deep baseline
varied from 120 to 206 ns. Tracing and Lua use unchanged evaluators, so
their differences cannot be credited to the plan.

Four-document compilation took 222.3 → 218.8 µs (paired +1.3%).
Per-entity construction rose from 1,082 to 1,452 ns (+32.1%), 703 → 1,107 B
and 34 → 36 allocations. Replacing roots in a live population took
1,136 → 1,474 ns. Across 16,384 roots the forced-GC delta fell from
547 to 463 B/root (−15.4%), excluding handles, boards and shared documents.
This requires releasing the source graph. The extra build cost takes
roughly 50–65 batch ticks to recover at these rates. Do not extrapolate
that estimate to other workloads.

The isolated Lua slowdown repeated at +2.1% in six 500 ms pairs and
+1.5% with the candidate's new tests excluded and the exact base benchmark
file overlaid. No VM changes or native plan calls occur in this benchmark.
The cause remains unresolved. A separate mixed native/Lua control from
`2458196734d37bd76110861c8802e7c57050b659` ran both leaves in 310.8 ns
direct versus 307.4 ns after fallback (six 300 ms pairs, 0 B/op).

## Go 1.27 baseline

The measurements above used Go 1.26.12. This section compares bt `a578de6`
on Go 1.26.12 and 1.27.5, and `a2ff4b6` on 1.27.5, on the same machine with
GOMAXPROCS=2. Rows show medians of six fresh processes per side (twelve for
Lua) in rotating order, with 100–120 ms per benchmark. The machine was shared,
so treat differences under about 10% as indicative. Uzir was not measured.

| Workload | Old, 1.26 | Old, 1.27 | New, 1.27 |
|---|---:|---:|---:|
| Compile four documents | 230.3 µs | 145.4 µs | 125.0 µs |
| Compile, allocations | 4,253 | 2,203 | 1,837 |
| Build one entity | 1,102 ns | 1,033 ns | 1,088 ns |
| Batch tick | 25.23 ns | 24.61 ns | 24.29 ns |
| Batch tick, plan | 18.14 ns | 18.20 ns | 18.11 ns |
| Deep tick (24 levels) | 187.5 ns | 129.6 ns | 135.8 ns |
| Lua leaf tick | 534.1 ns | 496.3 ns | 513.5 ns |

Compilation improved clearly, mostly from the toolchain and partly from the
new decoder. Batch and per-entity construction differences were not
significant. The plan's advantage on the batch is unchanged. Deep native trees
gained from the toolchain, though that row has varied widely between runs.

## Downstream experiment

TestMobScale uses 100 players, 836 existing and 12,000 added mobs, 40 warm-up
and 120 measured ticks. Full-cycle milliseconds include outbound serialization
through a counting stream. ENet delivery, clients, disk and sleeps are excluded.
Max is the median of run maxima. Late counts span all 720 cycles per row.

| Layout | Engine | p50 | p95 (range) | p99 | Max | Worst | >50 ms |
|---|---|---:|---:|---:|---:|---:|---:|
| Cluster | Base | 23.68 | 35.57 (33.59–37.44) | 44.33 | 49.01 | 51.99 | 2 |
| Cluster | Plan | 22.96 | 35.23 (32.27–36.37) | 43.32 | 45.11 | 50.25 | 1 |
| Far | Base | 4.12 | 8.25 (8.15–8.34) | 8.62 | 8.79 | 9.14 | 0 |
| Far | Plan | 4.08 | 8.17 (8.08–8.30) | 8.39 | 8.63 | 8.75 | 0 |

| Layout | Engine | Mean AI ms | Mean path ms | B/tick | Allocs/tick | Live MB | Auto GC |
|---|---|---:|---:|---:|---:|---:|---:|
| Cluster | Base | 7.037 | 3.763 | 3,408,000 | 38,592 | 88.73 | 5 |
| Cluster | Plan | 6.174 | 3.747 | 3,409,000 | 38,592 | 86.78 | 5 |
| Far | Base | 1.074 | 0.186 | 221,600 | 2,423 | 76.95 | 0 |
| Far | Plan | 1.060 | 0.185 | 222,300 | 2,423 | 75.16 | 0 |

Rounded process-wide allocation deltas. Live heap follows forced GC with
the world reachable. Cluster had 5–6 automatic GCs on either side. AI fell
in all six cluster pairs (6.979–7.138 → 6.025–6.216 ms, paired −12.1%).
Mean cycle fell 3.36%, p50 2.97%, p99 3.12%. Cluster p95 split three wins
and three losses (paired −0.72%). Far p95 changed −0.91%. No reliable
tail-latency or pathfinding win. The 25 ms stretch target remains open.

| Zero-based measured step | 5 | 10 | 25 | 30 |
|---|---:|---:|---:|---:|
| Cluster ms | 43.89 → 43.79 | 42.94 → 42.87 | 40.26 → 39.31 | 49.01 → 44.93 |
| Far ms | 8.75 → 8.63 | 8.37 → 8.17 | 8.19 → 8.02 | 8.28 → 8.21 |

All runs retained 12,836 mobs. Frames totaled 321,582 / 6,249 per run
(cluster / far). Mean trees 6,601.23 / 48.72, perceptions 7,140.48 / 6,421.16,
hits 55.67 / 2.06 and moves 5.17 / 10.13 matched exactly before rounding.
In separate seed-42 runs, after each measured Step we serialized ordered event
types and JSON payloads plus complete movement snapshots (including private
revision fields), entity IDs, HP, tile coordinates, current and retaliation
targets, borrowing flags and paths. Both 120-step files compared byte-for-byte
equal to their respective baselines.

BenchmarkAISystem_100EngagedMobs_LuaVsNative measured 28.45 → 27.39 µs
native and 322.3 → 322.5 µs Lua. Zero limit trips. BenchmarkWorldTick
without TICK_SAP measures internal p95 and full-cycle maximum separately.

| Scenario | Tick p95 ms | Cycle max ms |
|---|---:|---:|
| Walk | 0.221 → 0.218 | 0.258 → 0.256 |
| 10 players | 0.481 → 0.483 | 0.529 → 0.665 |
| 100 players | 6.64 → 6.49 | 8.90 → 8.08 |
| Join 10 | 0.700 → 0.713 | 0.812 → 0.828 |
| Join 50 | 3.21 → 2.14 | 3.93 → 2.78 |
| Join 100 | 4.93 → 6.28 | 5.90 → 7.65 |
| 100 moving, 50 joining | 11.72 → 10.92 | 14.96 → 15.60 |

Join 100's paired p95 increase of 21.5% warrants caution. Only 14 samples
determine each run's p95, which is also its maximum internal tick. On
candidate worst ticks, broadcast took 3.25–5.91 ms and simulation 0.95–1.97 ms.
Six more alternating pairs gave 5.41 → 5.47 ms (+2.0% paired) with normal GC
and another six gave 4.12 → 4.16 ms (+0.24%) with GOGC=off. The apparent
Join 50 gain also disappeared (2.10 → 2.13 ms on repeat). GC timing is a
possible contributor. These controls do not establish causality.

## Profiles and correctness

The final batch profiles put 56.6% flat in the two composite loops versus
66.3% in program.Tick, with probes at 26.3% and 25.1%. Profile durations
include different iteration counts. Compare time per tick above. Sampled
allocations concentrate in reflective construction and plan creation.
Cluster profiles showed 220 ms Selector and 190 ms Sequence flat in 4.33 CPU s,
versus 280 ms program.Tick in 4.19 CPU s. This confirms plan execution.
Perception was 120 ms cumulative on both sides and gcDrain 180 → 160 ms.
Cumulative samples overlap. Allocation profiles still show host work
including picking walkable tiles and building mob inputs.

The ordinary evaluator is the oracle for 128 seeded tree pairs over 24
ticks each. Tests compare ordered leaf calls, stateful counters, draws,
host and script memory, outputs and statuses. Additional cases cover
interruption, empty/deep/wide trees, invalid statuses, panic propagation,
parallel builds, overlay binding, labels and traces, rejecting retaining
nodes and wrappers, and mixed Lua success, rollback and quota exhaustion.

Passed `task test` and `task ci`. With the temporary adapter and local
replacement, Uzir passed focused AI, BT, replay, non-interference and
reconnect checks under both -race and -tags=forge_debug, the complete
server suite and both Godot Twin-Client tests.

## Next steps

1. Before enabling plans in a server, measure spawn bursts, join timing
   and live heap on representative content. Recheck the leaf allowlist
   whenever a host adds callbacks or changes how long inputs live.
2. Profile synchronized steps individually. Cluster p95 still exceeds
   the 25 ms stretch target even with faster AI.
3. If construction dominates, investigate emitting directly from bound
   documents, preserving include and binding order and validation.

## Reproduction

Use separate checkouts for 08ed700 (benchmark-only) and 735184b
(candidate). Build once per checkout with the same toolchain.

```bash
export GOMAXPROCS=2 GOTOOLCHAIN=go1.26.12
go test -c ./pkg/bt -o "$D/lib-$side"
# Run from a scratch directory, alternating order for six pairs.
# Use Native on the benchmark base and Reactive on the candidate.
"$D/lib-$side" -test.run '^$' -test.bench "$prefix|LuaLeafTick" \
  -test.benchmem -test.benchtime 200ms
# For separate profiles use -test.bench "${prefix}Tick/(batch|scan)"
# and either -test.cpuprofile or -test.memprofile with a unique filename.
```

Use the detached Uzir report commit `202eec183734c0cb86552966faff60a9f3b27263`
(parent `4221f9283554802652cc33620e3a77bf2ba226eb`). Follow the
TestExport overlay in its docs/server-ai-performance.md once. Reuse
the same generated pack. From apps, with absolute scratch and checkout paths,
repeat for each side.

```bash
cp go.mod "$D/$side.mod"
cp go.sum "$D/$side.sum"
go mod edit -modfile="$D/$side.mod" -replace="github.com/cafecito-games/bt=$checkout"
go list -modfile="$D/$side.mod" -m github.com/cafecito-games/{bt,luascript}
go test -modfile="$D/$side.mod" -c ./server/internal/game -o "$D/game-$side"
go test -modfile="$D/$side.mod" -c ./server/internal/sim/systems -o "$D/sys-$side"
```

For both sides read MemStats immediately around measureMobScale. Subtract
forced collections from the NumGC delta, then call runtime.GC, read
HeapAlloc and call runtime.KeepAlive(w). For the candidate only, add this
adapter to sim/bt/registry.go and return true for exactly *auditedRoot
in CanBorrowTick.

```go
type auditedRoot struct{ Node }

func SnapshotRoot(n Node) Node {
    plan, ok := libbt.CompileReactive(n, CanBorrowTick)
    if !ok {
        return n
    }
    return &auditedRoot{plan}
}
```

In systems/respawn.go declareMobComponents wrap the RootNode initializer
with bt.SnapshotRoot. Do the same in BenchmarkAISystem_100EngagedMobs_LuaVsNative
which constructs its own roots. We used temporary edits and Go overlays.
Only the server's existing synchronous leaf allowlist qualifies. The private
wrapper marks plans created by that audit. Keep normal Lua scheduling,
root replacement checks and all perception work. The wrapper is opaque
to rendering. Use the original build for tools.

From scratch, with TICK_SAP unset outside the mob command, run each side
in alternating order for six pairs. Give every run a unique id.

```bash
for mode in cluster far; do
  MOB_SCALE_PLAYERS=100 MOB_SCALE_MOBS=12000 MOB_SCALE_TICKS=120 \
    MOB_SCALE_MODE=$mode TICK_SAP="$D/world.zip" MOB_REPORT="$D/$id-$mode.json" \
    "$D/game-$side" -test.run '^TestMobScale$' -test.v
done
TICK_REPORT="$D/$id-control.json" "$D/game-$side" -test.run '^$' \
  -test.bench '^BenchmarkWorldTick$' -test.benchtime 1x
"$D/sys-$side" -test.run '^$' -test.bench AISystem_100EngagedMobs_LuaVsNative \
  -test.benchtime 200ms -test.benchmem
```

For profiles repeat cluster separately with CPU and memory flags as above.
Use `go tool pprof -top` and `-alloc_space`. Profiles include setup and warm-up.
For downstream tests export GOFLAGS with the absolute candidate -modfile
and any -overlay so child Go commands inherit both. Deterministic replay
also re-executes the built test binary.

For the mixed control run `-bench 'MixedTick/(base|fallback)'` at 2458196.
For the Uzir checks, run from apps with the candidate GOFLAGS.

```bash
for flag in -race -tags=forge_debug; do
  go test "$flag" -count=1 ./server/internal/sim/{bt,components,systems} \
    ./server/internal/game -run 'Test(AISystem|BehaviorTree|PathfindingSystem|Perception|DeterministicReplay|NonInterference|.*Follow.*Claim|ReconnectEquivalence|BuildTree|Lua)'
done
go test ./server/... -count=1 -p 4
(cd .. && task test:reconnect-equivalence)
```
