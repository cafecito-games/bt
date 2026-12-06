-- Reports on everything currently visible, exercising a record list, a plain
-- integer, a nullable integer, and a host call that can fail.
---@param ctx BT.Context
---@return BT.Decision
local function scout(ctx)
	local visible = ctx.visible()
	if #visible == 0 then
		return "failure"
	end

	-- A record list is one-indexed and each element carries its own class.
	local nearest = visible[1]
	ctx.state.set("nearest_ref", nearest.ref)
	ctx.state.set("nearest_gap", ctx.distance(nearest.ref))
	ctx.state.set("squad", ctx.squad_size())

	local last = ctx.last_order_tick()
	if last == nil then
		return "running"
	end
	return "success"
end

return scout
