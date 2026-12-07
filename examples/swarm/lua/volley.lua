-- Looses a volley at the nearest hostile inside range, and withdraws instead
-- when out of ammo. Returns failure when there is nothing to shoot at, so a
-- Selector can fall through to a quieter branch.
---@param ctx BT.Context
---@param args { range: integer }
---@return BT.Decision
local function volley(ctx, args)
	local target = ctx.nearest()
	if target == nil or not target.hostile or ctx.gap_to(target) > args.range then
		return "failure"
	end

	local self = ctx.self
	if self.ammo <= 0 then
		-- Omitting the optional argument falls back one tile.
		ctx.fall_back()
		return "success"
	end

	if self.hp < 30 then
		ctx.fall_back(2)
		ctx.order("withdraw")
		return "success"
	end

	ctx.order("advance")
	return "running"
end

return volley
