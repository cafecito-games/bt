-- Sends a civilian toward the rally point while the town is alarmed, and leaves
-- them where they stand otherwise. The cheapest leaf here: it reads two fields
-- and makes at most one host call, so it is the control case the benchmarks
-- measure the busier leaves against.
---@param ctx BT.Context
---@return BT.Decision
local function shelter(ctx)
	if ctx.blackboard.alert_level == 0 and ctx.threat == 0 then
		return "failure"
	end

	ctx.fall_back(1)
	return "success"
end

return shelter
