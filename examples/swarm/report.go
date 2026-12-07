// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/cafecito-games/bt/pkg/bt"
)

// memorySample is the slice of runtime.MemStats this report cares about.
type memorySample struct {
	totalAlloc     uint64
	mallocs        uint64
	heapAlloc      uint64
	sys            uint64
	numGC          uint32
	pauseTotalNano uint64
}

// sampleMemory reads the current allocator counters.
func sampleMemory() memorySample {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return memorySample{
		totalAlloc:     stats.TotalAlloc,
		mallocs:        stats.Mallocs,
		heapAlloc:      stats.HeapAlloc,
		sys:            stats.Sys,
		numGC:          stats.NumGC,
		pauseTotalNano: stats.PauseTotalNs,
	}
}

// phase is what one measured stretch of work cost.
type phase struct {
	// name labels the stretch in the report.
	name string
	// elapsed is how long it took.
	elapsed time.Duration
	// bytes is how many bytes were allocated during it.
	bytes uint64
	// allocations is how many objects were allocated during it.
	allocations uint64
	// collections is how many garbage collections ran during it.
	collections uint32
	// pause is the total time those collections spent stopping the world.
	pause time.Duration
}

// measure runs work and reports what it cost.
func measure(name string, work func() error) (phase, error) {
	before := sampleMemory()
	started := time.Now()
	err := work()
	elapsed := time.Since(started)
	after := sampleMemory()
	return phase{
		name:        name,
		elapsed:     elapsed,
		bytes:       after.totalAlloc - before.totalAlloc,
		allocations: after.mallocs - before.mallocs,
		collections: after.numGC - before.numGC,
		pause:       time.Duration(after.pauseTotalNano - before.pauseTotalNano),
	}, err
}

// report is everything one run of the simulation observed.
type report struct {
	// settings is the run that produced these numbers.
	settings runSettings
	// plan is how many of each archetype the town held.
	plan map[string]int
	// nodes counts the built nodes the town is made of.
	nodes int
	// phases are the measured stretches, in the order they ran.
	phases []phase
	// entityTicks is how many entity ticks the tick phase performed.
	entityTicks int64
	// statuses counts how each entity tick ended.
	statuses map[bt.Status]int64
	// peakHeap is the largest heap seen while ticking.
	peakHeap uint64
	// liveHeap is what remains live after ticking and a forced collection.
	liveHeap uint64
	// lua is what the Lua runtime charged across the whole run.
	lua bt.LuaMetrics
	// limits are the Lua budgets that run was held to.
	limits bt.LuaLimits
	// faults counts the bounded fault diagnostics the runtime recorded.
	faults int
	// faultReasons counts those faults by reason.
	faultReasons map[bt.LuaFaultReason]int
	// orders and events count what the town produced, so a run that measured
	// nothing is visibly distinct from one that did the work.
	orders int64
	events int64
}

// tickPhase returns the measured tick loop, which is the phase the headline
// per-tick numbers are derived from.
func (summary report) tickPhase() phase {
	for _, measured := range summary.phases {
		if measured.name == tickPhaseName {
			return measured
		}
	}
	return phase{}
}

// tickPhaseName labels the stretch that ticks the town.
const tickPhaseName = "tick"

// write renders the report.
func (summary report) write(out io.Writer) {
	// A report written to a closed stream is not worth failing a measured run
	// over, so the only writer here drops the error deliberately.
	line := func(format string, args ...any) {
		_, _ = fmt.Fprintf(out, format, args...)
	}
	settings := summary.settings
	line("bt swarm -- %d entities x %d ticks, %d contacts each\n",
		settings.entities, settings.ticks, settings.visible)
	line("  seed=%d veteran-share=%.2f overlay=%t go=%s %s/%s procs=%d\n\n",
		settings.seed, settings.veteranShare, settings.overlay,
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))

	line("population (%d nodes built)\n", summary.nodes)
	for _, name := range archetypeNames() {
		if count := summary.plan[name]; count > 0 {
			line("  %-10s %7d\n", name, count)
		}
	}

	line("\nphases\n")
	line("  %-10s %12s %14s %12s %6s %10s\n",
		"phase", "elapsed", "bytes", "allocs", "gc", "gc pause")
	for _, measured := range summary.phases {
		line("  %-10s %12s %14s %12s %6d %10s\n",
			measured.name,
			measured.elapsed.Round(time.Microsecond),
			formatBytes(measured.bytes),
			formatCount(measured.allocations),
			measured.collections,
			measured.pause.Round(time.Microsecond))
	}

	ticked := summary.tickPhase()
	line("\nthroughput\n")
	if summary.entityTicks > 0 && ticked.elapsed > 0 {
		perEntityTick := ticked.elapsed / time.Duration(summary.entityTicks)
		line("  entity ticks         %12s\n", formatCount(uint64(summary.entityTicks)))
		line("  per entity tick      %12s\n", perEntityTick)
		line("  entity ticks/sec     %12s\n",
			formatCount(uint64(float64(summary.entityTicks)/ticked.elapsed.Seconds())))
		line("  sim ticks/sec        %12s\n",
			formatCount(uint64(float64(settings.ticks)/ticked.elapsed.Seconds())))
		line("  bytes/entity tick    %12.1f\n",
			float64(ticked.bytes)/float64(summary.entityTicks))
		line("  allocs/entity tick   %12.2f\n",
			float64(ticked.allocations)/float64(summary.entityTicks))
	}

	line("\nmemory\n")
	line("  peak heap while ticking  %12s\n", formatBytes(summary.peakHeap))
	line("  live heap after ticking   %11s\n", formatBytes(summary.liveHeap))

	line("\nstatuses\n")
	for _, status := range []bt.Status{bt.Success, bt.Failure, bt.Running} {
		line("  %-10s %12s\n", status, formatCount(uint64(summary.statuses[status])))
	}

	line("\nlua\n")
	line("  per-call unit ceiling  %10s\n", formatCount(summary.limits.MaxExecutionUnitsPerCall))
	line("  per-tick unit budget   %10s\n", formatCount(summary.limits.TickExecutionUnitBudget))
	line("  per-tick memory budget %10s\n", formatBytes(summary.limits.TickMemoryByteBudget))
	line("  leaf calls           %12s\n", formatCount(summary.lua.TotalCalls))
	line("  success calls        %12s\n", formatCount(summary.lua.SuccessCalls))
	line("  fault calls          %12s\n", formatCount(summary.lua.FaultCalls))
	line("  execution units      %12s\n", formatCount(summary.lua.TotalExecutionUnits))
	line("  charged memory       %12s\n", formatBytes(summary.lua.TotalMemoryBytes))
	if summary.lua.TotalCalls > 0 {
		line("  units/leaf call      %12.1f\n",
			float64(summary.lua.TotalExecutionUnits)/float64(summary.lua.TotalCalls))
	}
	line("  recorded faults      %12d\n", summary.faults)
	for _, reason := range sortedFaultReasons(summary.faultReasons) {
		line("    %-18s %12d\n", reason, summary.faultReasons[bt.LuaFaultReason(reason)])
	}

	line("\nwork produced\n")
	line("  orders               %12s\n", formatCount(uint64(summary.orders)))
	line("  events               %12s\n", formatCount(uint64(summary.events)))
}

// sortedFaultReasons orders recorded reasons so the report is deterministic.
func sortedFaultReasons(counts map[bt.LuaFaultReason]int) []string {
	reasons := make([]string, 0, len(counts))
	for reason := range counts {
		reasons = append(reasons, string(reason))
	}
	sort.Strings(reasons)
	return reasons
}

// formatBytes renders a byte count in the largest unit that keeps it readable.
func formatBytes(value uint64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	size := float64(value)
	for _, suffix := range []string{"KiB", "MiB", "GiB", "TiB"} {
		size /= unit
		if size < unit {
			return fmt.Sprintf("%.1f %s", size, suffix)
		}
	}
	return fmt.Sprintf("%.1f PiB", size)
}

// formatCount renders a count with thousands separators, so a seven-digit
// number is readable at a glance.
func formatCount(value uint64) string {
	digits := fmt.Sprintf("%d", value)
	if len(digits) <= 3 {
		return digits
	}
	var builder strings.Builder
	leading := len(digits) % 3
	if leading > 0 {
		builder.WriteString(digits[:leading])
	}
	for index := leading; index < len(digits); index += 3 {
		if builder.Len() > 0 {
			builder.WriteByte(',')
		}
		builder.WriteString(digits[index : index+3])
	}
	return builder.String()
}
