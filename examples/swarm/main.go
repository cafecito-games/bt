// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"

	"github.com/cafecito-games/bt/pkg/bt"
)

// townFS carries the tree documents and Lua leaves, so the example runs from
// any working directory without pointing a flag at its own source tree.
//
//go:embed trees/*.json overlay/*.json lua/*.json lua/*.lua
var townFS embed.FS

// worldSettings are the knobs the world generator reads.
type worldSettings struct {
	// visible is how many contacts each entity perceives per tick.
	visible int
	// seed makes a town reproducible.
	seed uint64
	// veteranShare is the fraction of entities that compile their veteran
	// branches, between 0 and 1.
	veteranShare float64
}

// runSettings is one whole run.
type runSettings struct {
	worldSettings
	// entities is how many townspeople to build.
	entities int
	// ticks is how many simulation ticks to run.
	ticks int
	// only, when set, names the single archetype the town is made of.
	only string
	// overlay applies the veteran tier on top of the base tree set.
	overlay bool
	// heapSampleEvery is how many ticks apart the peak-heap samples are taken.
	// Reading MemStats stops the world, so sampling every tick would measure
	// the sampler.
	heapSampleEvery int
	// defaultLuaLimits keeps bt.DefaultLuaLimits() as-is instead of scaling the
	// per-tick aggregates to the population, which is how a run reproduces a
	// town exhausting its shared budget.
	defaultLuaLimits bool
}

// townLuaLimits sizes the Lua budgets for a town of entities.
//
// MaxExecutionUnitsPerCall and MaxMemoryBytesPerCall bound one leaf call and
// need no scaling. TickExecutionUnitBudget and TickMemoryByteBudget are
// aggregates held by the LuaRuntime, and one runtime ticks the whole town, so
// at their defaults they are a town-wide ceiling sized for a single tree: a few
// hundred entities spend it and every entity ticked afterward faults with
// tick_budget_exhausted for the rest of that tick.
//
// Giving each entity room for one full-budget call per tick is what makes the
// headline run measure the engine working rather than the engine refusing.
func townLuaLimits(entities int) bt.LuaLimits {
	limits := bt.DefaultLuaLimits()
	limits.TickExecutionUnitBudget = limits.MaxExecutionUnitsPerCall * uint64(entities)
	limits.TickMemoryByteBudget = limits.MaxMemoryBytesPerCall * uint64(entities)
	return limits
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		os.Exit(1)
	}
}

// run parses the flags, builds the town, ticks it, and writes the report.
func run() error {
	var settings runSettings
	var cpuProfilePath, memoryProfilePath, tracePath string

	flag.IntVar(&settings.entities, "entities", 2000, "how many townspeople to build")
	flag.IntVar(&settings.ticks, "ticks", 600, "how many simulation ticks to run")
	flag.IntVar(&settings.visible, "visible", 8,
		"contacts each entity perceives per tick; a charged sweep starts exhausting its "+
			"per-call budget around 84")
	flag.Uint64Var(&settings.seed, "seed", 1, "seed making a town reproducible")
	flag.Float64Var(&settings.veteranShare, "veteran-share", 0.25,
		"fraction of entities compiling their veteran branches")
	flag.StringVar(&settings.only, "only", "",
		"build the town from one archetype only, to isolate what that tree costs")
	flag.BoolVar(&settings.overlay, "overlay", true,
		"apply the veteran tier overlay on top of the base tree set")
	flag.IntVar(&settings.heapSampleEvery, "heap-sample-every", 16,
		"ticks between peak-heap samples; reading them stops the world")
	flag.BoolVar(&settings.defaultLuaLimits, "default-lua-limits", false,
		"keep bt.DefaultLuaLimits() instead of scaling the per-tick aggregates to the "+
			"population, which makes a town of this size exhaust its shared budget")
	flag.StringVar(&cpuProfilePath, "cpuprofile", "", "write a CPU profile to this path")
	flag.StringVar(&memoryProfilePath, "memprofile", "", "write a heap profile to this path")
	flag.StringVar(&tracePath, "trace", "", "write an execution trace to this path")
	flag.Parse()

	if err := settings.validate(); err != nil {
		return err
	}

	stop, err := startProfiling(cpuProfilePath, tracePath)
	if err != nil {
		return err
	}
	defer stop()

	summary, err := simulate(settings)
	if err != nil {
		return err
	}
	summary.write(os.Stdout)

	return writeHeapProfile(memoryProfilePath)
}

// validate refuses a run whose settings cannot produce meaningful numbers.
func (settings runSettings) validate() error {
	switch {
	case settings.entities <= 0:
		return fmt.Errorf("--entities must be positive, got %d", settings.entities)
	case settings.ticks <= 0:
		return fmt.Errorf("--ticks must be positive, got %d", settings.ticks)
	case settings.visible < 0:
		return fmt.Errorf("--visible cannot be negative, got %d", settings.visible)
	case settings.veteranShare < 0 || settings.veteranShare > 1:
		return fmt.Errorf("--veteran-share must be between 0 and 1, got %v", settings.veteranShare)
	case settings.heapSampleEvery <= 0:
		return fmt.Errorf("--heap-sample-every must be positive, got %d", settings.heapSampleEvery)
	}
	return nil
}

// simulate builds the town and ticks it, measuring each phase separately so the
// one-time compile and build costs never hide inside the tick numbers.
func simulate(settings runSettings) (report, error) {
	summary := report{
		settings:     settings,
		statuses:     map[bt.Status]int64{},
		faultReasons: map[bt.LuaFaultReason]int{},
	}

	var treeSet *bt.TreeSet[Town, *World, EntityParams]
	compilePhase, err := measure("compile", func() error {
		var compileErr error
		treeSet, compileErr = compileTown(settings.overlay)
		return compileErr
	})
	if err != nil {
		return report{}, err
	}
	summary.phases = append(summary.phases, compilePhase)

	plan, err := summary.settings.populationPlan()
	if err != nil {
		return report{}, err
	}
	summary.plan = plan

	var population []Entity
	buildPhase, err := measure("build", func() error {
		var buildErr error
		population, buildErr = buildPopulation(treeSet, plan, settings.worldSettings)
		return buildErr
	})
	if err != nil {
		return report{}, err
	}
	summary.phases = append(summary.phases, buildPhase)
	summary.nodes = countNodes(treeSet, population)

	// One runtime for the whole run: LuaRuntime owns the per-tick budgets and
	// the fault log, and this simulation is single-threaded by design.
	limits := townLuaLimits(settings.entities)
	if settings.defaultLuaLimits {
		limits = bt.DefaultLuaLimits()
	}
	luaRuntime, err := bt.NewLuaRuntime(limits)
	if err != nil {
		return report{}, err
	}
	summary.limits = limits

	tickPhase, err := measure(tickPhaseName, func() error {
		tickTown(&summary, population, luaRuntime, settings)
		return nil
	})
	if err != nil {
		return report{}, err
	}
	summary.phases = append(summary.phases, tickPhase)

	// A forced collection before reading the live heap separates what the town
	// still holds from what ticking merely churned through.
	runtime.GC()
	summary.liveHeap = sampleMemory().heapAlloc

	summary.lua = luaRuntime.Metrics()
	faults := luaRuntime.Faults()
	summary.faults = len(faults)
	for _, fault := range faults {
		summary.faultReasons[fault.Reason]++
	}

	// Referencing the population after the heap reading keeps it live, so the
	// live-heap number includes the town rather than a town already collected.
	runtime.KeepAlive(population)
	return summary, nil
}

// populationPlan is how many of each archetype this run's town holds.
func (settings runSettings) populationPlan() (map[string]int, error) {
	if settings.only != "" {
		return singleArchetypePlan(settings.only, settings.entities)
	}
	return populationPlan(settings.entities)
}

// tickTown runs the simulation loop, accumulating what each entity tick did.
func tickTown(
	summary *report,
	population []Entity,
	luaRuntime *bt.LuaRuntime,
	settings runSettings,
) {
	for tickNumber := 1; tickNumber <= settings.ticks; tickNumber++ {
		// BeginTick resets the per-tick aggregate Lua budgets, so one tick's
		// spending never charges the next.
		luaRuntime.BeginTick(int64(tickNumber))

		for index := range population {
			entity := &population[index]
			entity.refresh()
			status := entity.Root.Tick(&Tick{
				Number:     int64(tickNumber),
				Blackboard: entity.Blackboard,
				Env:        entity.World,
				Lua:        luaRuntime,
			})
			summary.statuses[status]++
			summary.entityTicks++
			summary.orders += int64(len(entity.World.Orders))
			summary.events += int64(len(entity.World.Events))
		}

		if tickNumber%settings.heapSampleEvery == 0 {
			if heap := sampleMemory().heapAlloc; heap > summary.peakHeap {
				summary.peakHeap = heap
			}
		}
	}
}

// compileTown compiles the base tree set, optionally layering the veteran tier
// on top of it. Overlay validates both sets together and leaves the base
// untouched, so the tier is a new immutable set rather than a mutation.
func compileTown(withOverlay bool) (*bt.TreeSet[Town, *World, EntityParams], error) {
	registry, err := NewRegistry()
	if err != nil {
		return nil, err
	}
	baseSet, err := registry.LoadTreeSet(townFS, "trees", "lua")
	if err != nil {
		return nil, err
	}
	if !withOverlay {
		return baseSet, nil
	}
	documents, err := readTreeDocuments("overlay")
	if err != nil {
		return nil, err
	}
	return baseSet.Overlay(documents, bt.CompileOptions{})
}

// readTreeDocuments reads every tree document in an embedded directory.
func readTreeDocuments(directory string) (map[string][]byte, error) {
	sources, err := bt.TreeSetSources(townFS, directory)
	if err != nil {
		return nil, err
	}
	documents := make(map[string][]byte, len(sources))
	for _, source := range sources {
		data, readErr := fs.ReadFile(townFS, directory+"/"+source)
		if readErr != nil {
			return nil, readErr
		}
		documents[source] = data
	}
	return documents, nil
}

// countNodes totals the rendered nodes every entity's tree holds, which is a
// closer measure of what the town costs to keep than the entity count is.
func countNodes(treeSet *bt.TreeSet[Town, *World, EntityParams], population []Entity) int {
	perArchetype := make(map[string]int, len(archetypes))
	total := 0
	for index := range population {
		name := population[index].Archetype
		if _, measured := perArchetype[name]; !measured {
			perArchetype[name] = countRenderedNodes(treeSet, population[index].Root)
		}
		total += perArchetype[name]
	}
	return total
}

// countRenderedNodes counts one built tree's nodes through the deterministic
// renderer, which is the only view of a built tree's shape the engine exposes.
func countRenderedNodes(treeSet *bt.TreeSet[Town, *World, EntityParams], root Node) int {
	rendered := treeSet.RenderTree(root)
	count := 0
	for _, character := range rendered {
		if character == '\n' {
			count++
		}
	}
	return count
}

// startProfiling turns on whichever profilers the flags asked for and returns
// the function that stops them.
func startProfiling(cpuProfilePath, tracePath string) (func(), error) {
	var stops []func()
	stop := func() {
		// Unwind in reverse, so each profiler stops before the file it writes
		// into is closed.
		for index := len(stops) - 1; index >= 0; index-- {
			stops[index]()
		}
	}

	if cpuProfilePath != "" {
		file, err := os.Create(cpuProfilePath)
		if err != nil {
			stop()
			return nil, fmt.Errorf("creating CPU profile: %w", err)
		}
		if err := pprof.StartCPUProfile(file); err != nil {
			_ = file.Close()
			stop()
			return nil, fmt.Errorf("starting CPU profile: %w", err)
		}
		stops = append(stops, func() { _ = file.Close() }, pprof.StopCPUProfile)
	}

	if tracePath != "" {
		file, err := os.Create(tracePath)
		if err != nil {
			stop()
			return nil, fmt.Errorf("creating trace: %w", err)
		}
		if err := trace.Start(file); err != nil {
			_ = file.Close()
			stop()
			return nil, fmt.Errorf("starting trace: %w", err)
		}
		stops = append(stops, func() { _ = file.Close() }, trace.Stop)
	}

	return stop, nil
}

// writeHeapProfile writes a heap profile when one was asked for.
func writeHeapProfile(path string) error {
	if path == "" {
		return nil
	}
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating heap profile: %w", err)
	}
	defer func() { _ = file.Close() }()
	// A collection first makes the profile describe what is live rather than
	// what has merely not been swept yet.
	runtime.GC()
	if err := pprof.WriteHeapProfile(file); err != nil {
		return fmt.Errorf("writing heap profile: %w", err)
	}
	return nil
}
