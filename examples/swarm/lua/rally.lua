-- Reports hostiles through the town blackboard, raises the alert level to match
-- what it saw, and records the posture the town should hold in tree-shared
-- memory so every other leaf in this tree reads the same decision.
---@param ctx BT.Context
---@return BT.Decision
local function rally(ctx)
	local hostile = ctx.sweep()
	if hostile == 0 then
		ctx.blackboard.custom.set("posture", "hold")
		return "failure"
	end

	-- A blackboard method writes through a handle, so the next leaf in this
	-- tick sees the staged count.
	local sightings = ctx.blackboard.sight()
	local level = ctx.blackboard.escalate(hostile)

	if ctx.blackboard.rally == "" then
		ctx.blackboard.custom.set("posture", "hold")
		return "failure"
	end

	if level > 2 then
		ctx.blackboard.custom.set("posture", "withdraw")
		ctx.blackboard.custom.set("last_alert_tick", ctx.tick)
		ctx.signal({
			stance = "withdraw",
			range = 4,
			wound = { min_severity = 0.25 },
		})
		ctx.emit("retreat", { tick = ctx.tick, sightings = sightings })
		return "success"
	end

	ctx.blackboard.custom.set("posture", "advance")
	ctx.signal({ stance = "advance" })
	return "running"
end

return rally
