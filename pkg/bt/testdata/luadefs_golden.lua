---@meta _
-- Generated from a test fixture.
---@alias DemoBT.Decision "success" | "failure" | "running"

---@alias DemoBT.BuffModifierStat "attack" | "speed"

---@class DemoBT.Self
---@field hp integer Current health points.
---@field ratio number Health ratio.
---@field tally integer Collapses onto one Lua type.

---@class DemoBT.Step
---@field x integer Destination tile column.

---@class DemoBT.Candidate
---@field ref string Opaque entity reference.
---@field step? DemoBT.Step The tile this candidate is gliding into.

---@class DemoBT.BlackboardCustom
---@field get fun(key: string): boolean | integer | string | nil Reads tree-shared memory.

---@class DemoBT.Blackboard
---@field spawn_x integer Spawn anchor tile X.
---@field custom DemoBT.BlackboardCustom Tree-shared typed memory.
---@field read fun(): table Returns a fresh frozen snapshot.

---@class DemoBT.State
---@field get fun(key: string): boolean | integer | string | nil Reads per-node memory.

---@class DemoBT.ObserveResult
---@field ref string Observed entity reference.
---@field alive boolean Whether the entity is alive.

---@class DemoBT.CastIfCondition
---@field mode string Match mode.
---@field stat? DemoBT.BuffModifierStat Optional stat filter.

---@class DemoBT.Context
---@field tick integer Current authoritative simulation tick.
---@field distance? integer Manhattan distance to the target.
---@field eligible_slots integer[] Viable slot indices.
---@field self DemoBT.Self Frozen snapshot of the acting entity.
---@field candidates DemoBT.Candidate[] Visible candidates in deterministic order.
---@field nearest? DemoBT.Candidate The closest visible candidate, or nil when none is visible.
---@field blackboard DemoBT.Blackboard Host blackboard view.
---@field state DemoBT.State Per-node-instance typed memory.
---@field observe fun(ref: string): DemoBT.ObserveResult | nil Observes a visible entity.
---@field closest fun(): DemoBT.Candidate | nil Returns the same record candidates and nearest carry.
---@field track_target fun(grace_ticks?: integer): boolean Refreshes target tracking.
---@field cast_if fun(slot: integer, condition: DemoBT.CastIfCondition): boolean Stages a conditional cast.
