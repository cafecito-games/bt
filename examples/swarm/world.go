// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"math/rand/v2"

	"github.com/cafecito-games/bt/pkg/bt"
)

// archetype is one kind of townsperson: the tree it runs and how common it is.
type archetype struct {
	// name is the compiled tree's name.
	name string
	// weight is this archetype's share of the population, relative to the rest.
	weight int
}

// archetypes is the town's population mix, in a fixed order so a given seed and
// entity count always produce the same town.
var archetypes = []archetype{
	{name: "civilian", weight: 10},
	{name: "guard", weight: 4},
	{name: "archer", weight: 3},
	{name: "scout", weight: 2},
	{name: "commander", weight: 1},
}

// archetypeNames lists every archetype name in population order.
func archetypeNames() []string {
	names := make([]string, 0, len(archetypes))
	for _, kind := range archetypes {
		names = append(names, kind.name)
	}
	return names
}

// Entity is one townsperson: a built tree, the blackboard it carries across
// ticks, and the world its tick reads and writes.
//
// Both the world and its contact buffer are allocated once and refreshed in
// place, so the report measures what the engine allocates per tick rather than
// what this harness does.
type Entity struct {
	// Archetype names the tree this entity runs.
	Archetype string
	// Root is the built tree.
	Root Node
	// Blackboard persists across this entity's ticks.
	Blackboard *bt.Blackboard[Town]
	// World is reused every tick.
	World *World
	// random drives this entity's world refresh, seeded per entity so one
	// entity's sequence never depends on how many others were built.
	random *rand.Rand
}

// populationPlan is how many of each archetype a town of total entities holds.
//
// Remainders go to the heaviest archetypes in population order, so a town of
// three is not silently empty.
func populationPlan(total int) (map[string]int, error) {
	if total <= 0 {
		return nil, fmt.Errorf("a town needs at least one entity, got %d", total)
	}
	var weightSum int
	for _, kind := range archetypes {
		weightSum += kind.weight
	}
	plan := make(map[string]int, len(archetypes))
	assigned := 0
	for _, kind := range archetypes {
		count := total * kind.weight / weightSum
		plan[kind.name] = count
		assigned += count
	}
	for index := 0; assigned < total; index = (index + 1) % len(archetypes) {
		plan[archetypes[index].name]++
		assigned++
	}
	return plan, nil
}

// singleArchetypePlan is a town made entirely of one archetype, which is how a
// run isolates what that one tree costs.
func singleArchetypePlan(name string, total int) (map[string]int, error) {
	if total <= 0 {
		return nil, fmt.Errorf("a town needs at least one entity, got %d", total)
	}
	for _, kind := range archetypes {
		if kind.name == name {
			return map[string]int{name: total}, nil
		}
	}
	return nil, fmt.Errorf("unknown archetype %q, want one of %v", name, archetypeNames())
}

// buildPopulation instantiates every entity the plan calls for, resolving each
// one's `bind` parameters and `include_when` branches from its own params.
func buildPopulation(
	treeSet *bt.TreeSet[Town, *World, EntityParams],
	plan map[string]int,
	settings worldSettings,
) ([]Entity, error) {
	total := 0
	for _, kind := range archetypes {
		total += plan[kind.name]
	}
	population := make([]Entity, 0, total)

	// Iterating archetypes rather than the plan map keeps the order fixed.
	index := 0
	for _, kind := range archetypes {
		for member := 0; member < plan[kind.name]; member++ {
			params := entityParams(kind.name, index, settings)
			root, err := treeSet.Build(kind.name, params)
			if err != nil {
				return nil, err
			}
			population = append(population, Entity{
				Archetype:  kind.name,
				Root:       root,
				Blackboard: &bt.Blackboard[Town]{Data: Town{Rally: params.Callsign}},
				World:      newWorld(settings.visible),
				random:     rand.New(rand.NewPCG(settings.seed, uint64(index))),
			})
			index++
		}
	}
	return population, nil
}

// entityParams derives one entity's build-time parameters. Every value is a
// function of the entity's index, so a town is reproducible without consuming
// randomness during the build.
func entityParams(name string, index int, settings worldSettings) EntityParams {
	veteran := settings.veteranShare > 0 &&
		float64(index%100)/100 < settings.veteranShare
	return EntityParams{
		Vigilance:    int32(index % 4),
		PatrolLength: int32(4 + index%5),
		Callsign:     fmt.Sprintf("%s-%d", name, index),
		Veteran:      veteran,
	}
}

// newWorld allocates one entity's reusable world, including the contact buffer
// its perception queries read.
func newWorld(visible int) *World {
	world := &World{
		Self:    Vitals{HP: 100, Ammo: 20},
		Visible: make([]Contact, visible),
		Orders:  make([]string, 0, 8),
		Events:  make([]RecordedEvent, 0, 4),
	}
	for index := range world.Visible {
		// One wound per contact, so the leaf that filters on wounds has
		// something to walk without the buffer growing per tick.
		world.Visible[index].Wounds = make([]Wound, 1)
	}
	return world
}

// refresh advances one entity's view of the world by one tick, writing into the
// buffers the entity already owns.
func (entity *Entity) refresh() {
	world := entity.World
	world.Orders = world.Orders[:0]
	world.Events = world.Events[:0]
	world.Threat = int32(entity.random.IntN(6))
	world.Self.HP = int32(10 + entity.random.IntN(91))
	world.Self.Ammo = int32(entity.random.IntN(8))
	world.Self.Position = Position{X: int32(entity.random.IntN(64)), Y: int32(entity.random.IntN(64))}

	for index := range world.Visible {
		contact := &world.Visible[index]
		contact.Ref = entity.Blackboard.Data.Rally
		contact.HP = int32(1 + entity.random.IntN(100))
		// Nearest first, which is the order the perception queries promise.
		contact.Distance = int32(index + 1)
		contact.Hostile = entity.random.IntN(3) != 0
		contact.Movement.State = "moving"
		contact.Movement.NextStep = nil
		contact.Wounds[0] = Wound{
			ID:             "gash",
			RemainingTicks: int32(entity.random.IntN(8)),
			Severity:       float64(entity.random.IntN(100)) / 100,
		}
	}
}
