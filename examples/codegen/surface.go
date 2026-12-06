// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package codegen shows a Lua host surface declared as ordinary Go. Run
// `go generate ./examples/codegen` to regenerate the bridge registration.
package codegen

import (
	"context"
	"fmt"

	"github.com/cafecito-games/bt/pkg/bt"
)

// scanCostPerEntity is what one entity of a Scan sweep costs the leaf's
// execution budget. Eight entities exceed the default per-call ceiling, so a
// crowded sweep faults rather than running free.
const scanCostPerEntity = 2_000

//go:generate go run ../../cmd/bt codegen . --out surface_gen.go
//go:generate go test . -run TestCommittedDefinitionsAreCurrent -update-golden

// Stat names a character statistic a buff may modify.
type Stat string

// The closed vocabulary of modifiable statistics.
const (
	StatAttack  Stat = "attack"
	StatDefense Stat = "defense"
	StatSpeed   Stat = "speed"
)

// Observed is a snapshot of one visible entity.
type Observed struct {
	// Opaque reference accepted by other host calls.
	Ref string
	// Current health points.
	HP int32
	// Manhattan distance from the acting entity.
	Distance int32
	// Whether a clear line of sight holds.
	HasLineOfSight bool
}

// World is the host simulation this surface reads and mutates.
type World struct {
	SelfHP  int32
	Target  *Observed
	Actions []string
	Boosted map[Stat]bool
	// Visible is every entity in range, nearest first.
	Visible []Observed
	// SquadSize counts the allies sharing a squad.
	SquadSize int
	// LastOrderTick is nil until an order is issued.
	LastOrderTick *int64
	TickSeen      int64
}

// Squad is the host blackboard: state every node in one tree shares for the
// duration of a tick, committed together when a leaf returns cleanly.
type Squad struct {
	// Alerts counts how many leaves have raised an alarm this tick.
	Alerts int32
	// LeaderRef is the entity the squad rallies to.
	LeaderRef string
}

// SquadFields expose host blackboard values under ctx.blackboard, read without
// a call. Holding the blackboard is safe here because nothing writes it.
type SquadFields struct {
	bt.BlackboardFieldGroup
	squad *Squad
}

// LeaderRef is the entity the squad is currently rallying to.
func (f *SquadFields) LeaderRef() string { return f.squad.LeaderRef }

// SquadMethods update the host blackboard under ctx.blackboard. It holds no
// *Squad: writing through the handle is what marks the blackboard dirty, so a
// change committed by one leaf is visible to the next.
type SquadMethods struct {
	bt.BlackboardMethodGroup
}

// RaiseAlert records that the acting entity saw something worth sharing, and
// reports the squad's alert count including this one.
func (m *SquadMethods) RaiseAlert(board bt.BlackboardWriter[Squad]) int32 {
	var total int32
	board.Update(func(squad *Squad) {
		squad.Alerts++
		total = squad.Alerts
	})
	return total
}

// Fields are lazily resolved read-only values on ctx.
type Fields struct {
	bt.FieldGroup
	world *World
}

// SelfHP is the acting entity's current health points.
func (f *Fields) SelfHP() int32 { return f.world.SelfHP }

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

// Visible returns every entity the acting entity can currently see, nearest
// first. The list is empty when nothing is visible.
func (q *Queries) Visible() []Observed { return q.world.Visible }

// GapTo reports the distance to a record a leaf already holds, so a leaf can
// pass an entity straight back instead of carrying its reference around.
//
// target: a record taken from ctx.visible() or ctx.observe().
func (q *Queries) GapTo(target *Observed) int32 {
	if target == nil {
		return -1
	}
	return target.Distance
}

// SquadSize reports how many allies share the acting entity's squad.
func (q *Queries) SquadSize() int { return q.world.SquadSize }

// Scan sweeps every visible entity and charges the leaf for the work, so a
// leaf cannot sweep without bound inside its per-tick budget.
func (q *Queries) Scan(budget bt.Budget) int32 {
	budget.ChargeExecution(uint64(len(q.world.Visible)) * scanCostPerEntity)
	return int32(len(q.world.Visible))
}

// IsCancelled reports whether the host has asked the current tick to stop
// early, so a long survey can abandon its remaining work.
func (q *Queries) IsCancelled(ctx context.Context) bool { return ctx.Err() != nil }

// LastOrderTick reports the tick an order was last issued on, or nil when the
// acting entity has never been given one.
func (q *Queries) LastOrderTick() *int64 { return q.world.LastOrderTick }

// Distance reports the gap between the acting entity and ref, and fails when
// ref names an entity that is not visible.
//
// ref: an opaque entity reference taken from a visible record.
func (q *Queries) Distance(ref string) (int32, error) {
	for index := range q.world.Visible {
		if q.world.Visible[index].Ref == ref {
			return q.world.Visible[index].Distance, nil
		}
	}
	return 0, fmt.Errorf("entity %q is not visible", ref)
}

// Actions stage mutations that commit when the leaf returns running or success.
// It deliberately holds no *World: an action reaches the world only through its
// bt.Intents parameter, so a leaf that fails or faults leaves nothing behind.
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

// Boost stages a buff on stat for the acting entity.
//
// stat: which statistic the buff modifies.
func (a *Actions) Boost(stage bt.Intents[*World], stat Stat) bool {
	stage.Do(func(world *World) {
		if world.Boosted == nil {
			world.Boosted = map[Stat]bool{}
		}
		world.Boosted[stat] = true
	})
	return true
}

// NewSquadFields resolves the blackboard field group for one leaf invocation.
func NewSquadFields(session *bt.LuaSession[Squad, *World]) *SquadFields {
	return &SquadFields{squad: session.Blackboard()}
}

// NewSquadMethods resolves the blackboard method group for one leaf invocation.
func NewSquadMethods(_ *bt.LuaSession[Squad, *World]) *SquadMethods {
	return &SquadMethods{}
}

// NewFields resolves the field group for one leaf invocation.
func NewFields(session *bt.LuaSession[Squad, *World]) *Fields {
	return &Fields{world: session.Env()}
}

// NewQueries resolves the query group for one leaf invocation.
func NewQueries(session *bt.LuaSession[Squad, *World]) *Queries {
	return &Queries{world: session.Env()}
}

// NewActions resolves the action group for one leaf invocation.
func NewActions(_ *bt.LuaSession[Squad, *World]) *Actions {
	return &Actions{}
}
