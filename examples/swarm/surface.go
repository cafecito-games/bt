// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package main ticks a town full of behavior trees and reports what the engine
// cost to run it. Run `go generate ./examples/swarm` to regenerate the bridge
// registration and the editor definitions.
package main

import (
	"fmt"

	"github.com/cafecito-games/bt/pkg/bt"
)

// sweepCostPerContact is what one contact of a Sweep costs the leaf's execution
// budget. The default crowd stays well inside the per-call ceiling; a large
// enough --visible makes a sweep fault instead of running free, which is the
// point of charging for it.
const sweepCostPerContact = 100

//go:generate go run ../../cmd/bt codegen . --out surface_gen.go
//go:generate go test . -run TestCommittedDefinitionsAreCurrent -update-golden

// Stance names a posture a leaf may order an entity into.
type Stance string

// The closed vocabulary of orderable stances.
const (
	StanceHold     Stance = "hold"
	StanceAdvance  Stance = "advance"
	StanceWithdraw Stance = "withdraw"
)

// Vitals is the acting entity's own frozen view of itself.
type Vitals struct {
	// Current health points.
	HP int32
	// Remaining arrows, bolts, or equivalent.
	Ammo int32
	// Where the acting entity stands.
	Position Position
}

// Position is a tile on the town map.
type Position struct {
	// Tile column.
	X int32
	// Tile row.
	Y int32
}

// Contact is a snapshot of one entity the acting entity can see.
type Contact struct {
	// Opaque reference accepted by other host calls.
	Ref string
	// Current health points.
	HP int32
	// Manhattan distance from the acting entity.
	Distance int32
	// Whether the contact is hostile to the town.
	Hostile bool
	// Where the contact stands and the step it has committed to.
	Movement Movement
	// Every wound the contact currently carries.
	Wounds []Wound
}

// Movement is where an entity stands and the step it has committed to.
type Movement struct {
	// One of idle, moving, or blocked.
	State string
	// The tile the entity is gliding into, or nil when it stands at rest.
	NextStep *Position
}

// Wound is one injury an entity carries.
type Wound struct {
	// Authored identifier of the wound.
	ID string
	// Ticks until the wound heals; zero when it is permanent.
	RemainingTicks int32
	// Fraction of maximum health the wound still costs.
	Severity float64
}

// World is the host simulation one entity's tick reads and mutates. It is the
// per-tick Env: reads come from it, and staged intents land in it.
type World struct {
	// Threat is how dangerous the town currently believes its surroundings are.
	Threat int32
	// Self is the acting entity's own vitals.
	Self Vitals
	// Visible is every contact in range, nearest first.
	Visible []Contact
	// Orders accumulates the stances leaves asked for this tick.
	Orders []string
	// FallBackSteps accumulates the tiles leaves asked to withdraw.
	FallBackSteps int32
	// Signals counts the signals leaves raised.
	Signals int32
	// Events collects what leaves emitted on the engine's events channel this
	// tick, in emission order.
	Events []RecordedEvent
}

// RecordedEvent is one event observed by the synchronous event view sink
// without allocating a detached map[string]any payload.
type RecordedEvent struct {
	Name      string
	Tick      int64
	Sightings int64
}

// Town is the host blackboard: state every node in one entity's tree shares,
// persisting across ticks and committed together when a leaf returns cleanly.
type Town struct {
	// AlertLevel is how loudly the town is currently calling for help.
	AlertLevel int32
	// Sightings counts hostile contacts reported through the blackboard.
	Sightings int32
	// Rally is the entity every tree in this town falls back toward.
	Rally string
	// PatrolStep is where a native patrol node has walked to.
	PatrolStep int32
}

// TownFields expose host blackboard values under ctx.blackboard, read without a
// call. Holding the blackboard is safe here because nothing writes it.
type TownFields struct {
	bt.BlackboardFieldGroup
	town *Town
}

// Rally is the entity the town is currently falling back toward.
func (f TownFields) Rally() string { return f.town.Rally }

// AlertLevel is how loudly the town is currently calling for help.
func (f TownFields) AlertLevel() int32 { return f.town.AlertLevel }

// TownMethods update the host blackboard under ctx.blackboard. It holds no
// *Town: writing through the handle is what marks the blackboard dirty, so a
// change committed by one leaf is visible to the next.
type TownMethods struct {
	bt.BlackboardMethodGroup
}

// Sight records that the acting entity saw a hostile worth sharing, and reports
// the town's sighting count including this one.
func (m TownMethods) Sight(board bt.BlackboardWriter[Town]) int32 {
	var total int32
	board.Update(func(town *Town) {
		town.Sightings++
		total = town.Sightings
	})
	return total
}

// Escalate raises the town's alert level to at least level and reports the level
// in force afterward, so a leaf cannot quietly lower an alarm another raised.
//
// level: the alert level to raise to.
func (m TownMethods) Escalate(board bt.BlackboardWriter[Town], level int32) int32 {
	var inForce int32
	board.Update(func(town *Town) {
		if level > town.AlertLevel {
			town.AlertLevel = level
		}
		inForce = town.AlertLevel
	})
	return inForce
}

// Fields are lazily resolved read-only values on ctx.
type Fields struct {
	bt.FieldGroup
	world *World
}

// Threat is how dangerous the town currently believes its surroundings are.
func (f Fields) Threat() int32 { return f.world.Threat }

// Self is the acting entity's own vitals, read without a call.
func (f Fields) Self() Vitals { return f.world.Self }

// Queries are charged, read-only host functions on ctx.
type Queries struct {
	bt.QueryGroup
	world *World
}

// Contacts returns every entity the acting entity can currently see, nearest
// first. The list is empty when nothing is visible.
func (q Queries) Contacts() []Contact { return q.world.Visible }

// Nearest returns the closest visible contact, or nil when nothing is in range.
func (q Queries) Nearest() *Contact {
	if len(q.world.Visible) == 0 {
		return nil
	}
	return &q.world.Visible[0]
}

// GapTo reports the distance to a contact a leaf already holds, so a leaf can
// pass a record straight back instead of carrying its reference around.
//
// Wrapping the parameter in bt.Handle asks for a record this host produced, so
// a leaf cannot describe a contact it never saw by writing a table.
//
// target: a record taken from ctx.contacts() or ctx.nearest().
func (q Queries) GapTo(target bt.Handle[Contact]) int32 {
	contact := target.Value()
	if contact == nil {
		return -1
	}
	return contact.Distance
}

// Sweep surveys every visible contact and charges the leaf for the work, so a
// leaf cannot sweep without bound inside its per-call budget. It reports how
// many of the contacts are hostile.
func (q Queries) Sweep(budget bt.Budget) int32 {
	budget.ChargeExecution(uint64(len(q.world.Visible)) * sweepCostPerContact)
	var hostile int32
	for index := range q.world.Visible {
		if q.world.Visible[index].Hostile {
			hostile++
		}
	}
	return hostile
}

// DistanceTo reports the gap to ref, and fails when ref names a contact that is
// not visible.
//
// ref: an opaque entity reference taken from a contact record.
func (q Queries) DistanceTo(ref string) (int32, error) {
	for index := range q.world.Visible {
		if q.world.Visible[index].Ref == ref {
			return q.world.Visible[index].Distance, nil
		}
	}
	return 0, fmt.Errorf("contact %q is not visible", ref)
}

// Actions stage mutations that commit when the leaf returns running or success.
// It deliberately holds no *World: an action reaches the world only through its
// bt.Intents parameter, so a leaf that fails or faults leaves nothing behind.
type Actions struct {
	bt.ActionGroup
}

// Order stages a stance change for the acting entity.
//
// stance: the posture to adopt.
func (a Actions) Order(stage bt.Intents[*World], stance Stance) bool {
	bt.StageValue(stage, stance, func(world *World, stance Stance) {
		world.Orders = append(world.Orders, string(stance))
	})
	return true
}

// FallBack stages a withdrawal toward the rally point.
//
// steps: how many tiles to fall back; omit to fall back one tile.
func (a Actions) FallBack(stage bt.Intents[*World], steps bt.Optional[int32]) bool {
	tiles := steps.Or(1)
	if tiles <= 0 {
		return false
	}
	bt.StageValue(stage, tiles, func(world *World, tiles int32) {
		world.FallBackSteps += tiles
	})
	return true
}

// SignalRequest describes the signal a leaf wants raised. A leaf writes one as a
// table literal, so it is decoded against this shape rather than passed back as
// something the host made.
type SignalRequest struct {
	// Which stance the signal asks nearby allies to adopt.
	Stance Stance
	// How far the signal carries, in tiles; omit for the default range.
	Range *int32
	// Narrows the signal to contacts matching a wound.
	Wound *WoundFilter
}

// WoundFilter narrows a signal to contacts carrying a matching wound.
type WoundFilter struct {
	// Authored wound identifier to match; omit to match any wound.
	ID *string
	// Minimum severity the wound must still cost; omit to accept any.
	MinSeverity *float64
}

// Valid reports whether the combination of fields is meaningful. Decoding checks
// the shape; which combinations mean something is this host's rule.
func (request SignalRequest) Valid() bool {
	if request.Range != nil && *request.Range <= 0 {
		return false
	}
	switch request.Stance {
	case StanceHold, StanceAdvance, StanceWithdraw:
		return true
	default:
		return false
	}
}

// Signal stages a call to nearby allies unless no visible contact matches the
// request's wound filter, so a leaf can express a guard without two round trips.
//
// request: which stance to call for, and which contacts it concerns.
func (a Actions) Signal(stage bt.Intents[*World], request SignalRequest) bool {
	if !request.Valid() {
		return false
	}
	// Reading through the staging handle, rather than holding the world, is what
	// keeps the only route to a mutation the deferred one.
	matched := request.Wound == nil
	if !matched {
		stage.Read(func(world *World) { matched = woundFilterMatches(world, *request.Wound) })
	}
	if !matched {
		return false
	}
	bt.StageValue(stage, request.Stance, func(world *World, stance Stance) {
		world.Signals++
		world.Orders = append(world.Orders, "signal:"+string(stance))
	})
	return true
}

// woundFilterMatches reports whether any visible contact carries a matching
// wound.
func woundFilterMatches(world *World, filter WoundFilter) bool {
	if world == nil {
		return false
	}
	for index := range world.Visible {
		for _, wound := range world.Visible[index].Wounds {
			if filter.ID != nil && wound.ID != *filter.ID {
				continue
			}
			if filter.MinSeverity != nil && wound.Severity < *filter.MinSeverity {
				continue
			}
			return true
		}
	}
	return false
}

// NewTownFields resolves the blackboard field group for one leaf invocation.
func NewTownFields(session *bt.LuaSession[Town, *World]) TownFields {
	return TownFields{town: session.Blackboard()}
}

// NewTownMethods resolves the blackboard method group for one leaf invocation.
func NewTownMethods(_ *bt.LuaSession[Town, *World]) TownMethods {
	return TownMethods{}
}

// NewFields resolves the field group for one leaf invocation.
func NewFields(session *bt.LuaSession[Town, *World]) Fields {
	return Fields{world: session.Env()}
}

// NewQueries resolves the query group for one leaf invocation.
func NewQueries(session *bt.LuaSession[Town, *World]) Queries {
	return Queries{world: session.Env()}
}

// NewActions resolves the action group for one leaf invocation.
func NewActions(_ *bt.LuaSession[Town, *World]) Actions {
	return Actions{}
}
