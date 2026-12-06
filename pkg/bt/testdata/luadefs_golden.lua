---@meta _

-- Generated from a test fixture.

---@alias DemoBT.BuffModifierStat
---| "attack"
---| "speed"

---The status a leaf returns.
---@alias DemoBT.Decision
---| "failure"
---| "running"
---| "success"

---@class DemoBT.Blackboard
---@field custom DemoBT.BlackboardCustom # Tree-shared typed memory.
---@field read fun(): table # Returns a fresh frozen snapshot.
---@field spawn_x integer # Spawn anchor tile X.

---@class DemoBT.BlackboardCustom
---@field get fun(key: string): boolean | integer | string | nil # Reads tree-shared memory.

---@class DemoBT.Candidate
---@field ref string # Opaque entity reference.
---@field step? DemoBT.Step # The tile this candidate is gliding into.

---@class DemoBT.CastIfCondition
---@field mode string # Match mode.
---@field stat? DemoBT.BuffModifierStat # Optional stat filter.

---The context one leaf invocation receives.
---@class DemoBT.Context
---@field blackboard DemoBT.Blackboard # Host blackboard view.
---@field candidates DemoBT.Candidate[] # Visible candidates in deterministic order.
---@field cast_if fun(slot: integer, condition: DemoBT.CastIfCondition): boolean # Stages a conditional cast.
---@field closest fun(): DemoBT.Candidate | nil # Returns the same record candidates and nearest carry.
---@field distance? integer # Manhattan distance to the target.
---@field eligible_slots integer[] # Viable slot indices.
---@field nearest? DemoBT.Candidate # The closest visible candidate, or nil when none is visible.
---@field observe fun(ref: string): DemoBT.ObserveResult | nil # Observes a visible entity.
---@field self DemoBT.Self # Frozen snapshot of the acting entity.
---@field state DemoBT.State # Per-node-instance typed memory.
---@field tick integer # Current authoritative simulation tick.
---@field track_target fun(grace_ticks?: integer): boolean # Refreshes target tracking.

---@class DemoBT.ObserveResult
---@field alive boolean # Whether the entity is alive.
---@field ref string # Observed entity reference.

---@class DemoBT.Self
---@field hp integer # Current health points.
---@field ratio number # Health ratio.
---@field tally integer # Collapses onto one Lua type.

---@class DemoBT.State
---@field get fun(key: string): boolean | integer | string | nil # Reads per-node memory.

---@class DemoBT.Step
---@field x integer # Destination tile column.
