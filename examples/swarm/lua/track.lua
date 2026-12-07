-- Keeps a running count of the hostiles this scout has swept, remembering the
-- nearest contact between ticks in this node instance's private state. Returns
-- failure when nothing is in range so a Selector falls through to patrolling.
---@param ctx BT.Context
---@param args { sweep_at: integer }
---@return BT.Decision
local function track(ctx, args)
	local nearest = ctx.nearest()
	if nearest == nil then
		ctx.state.clear("last_contact")
		return "failure"
	end

	-- gap_to takes the record back, so the leaf never carries a reference.
	if ctx.gap_to(nearest) > args.sweep_at then
		ctx.state.set("last_contact", nearest.ref)
		return "running"
	end

	-- A sweep is charged per contact, so a crowded field costs more budget.
	local hostile = ctx.sweep()
	ctx.state.set("seen", ctx.state.get("seen") + hostile)
	ctx.state.set("last_contact", nearest.ref)

	if hostile == 0 then
		return "running"
	end
	return "success"
end

return track
