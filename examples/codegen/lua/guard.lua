-- Retreats when wounded, otherwise keeps a speed buff up while a target is
-- close enough to matter. Returns failure when nothing worth reacting to is
-- visible, so a Selector can fall through to another branch.
---@param ctx BT.Context
---@return BT.Decision
local function guard(ctx)
	local target = ctx.observe()
	if target == nil or target.distance > 3 then
		return "failure"
	end

	if ctx.self_hp < 40 then
		ctx.flee()
		return "success"
	end

	if not ctx.is_boosted("speed") then
		ctx.boost("speed")
	end
	return "running"
end

return guard
