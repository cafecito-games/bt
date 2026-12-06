-- Raises the tree-wide alert level and emits one alert event when self is
-- wounded below args.threshold. Returns failure while healthy so the selector
-- falls through to the patrol leaf.
---@param ctx BT.Context
---@param args { threshold: integer }
---@return BT.Decision
local function raise_alert(ctx, args)
	if ctx.env.hp >= args.threshold then
		return "failure"
	end

	ctx.blackboard.custom.set("alert_level", 2)
	ctx.emit("alert", { tick = ctx.tick })
	return "success"
end

return raise_alert
