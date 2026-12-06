-- Counts patrol steps in this node instance's private state and stays running
-- so the tree keeps ticking it.
---@param ctx BT.Context
---@return BT.Decision
local function patrol(ctx)
	ctx.state.set("steps", (ctx.state.get("steps") or 0) + 1)
	return "running"
end

return patrol
