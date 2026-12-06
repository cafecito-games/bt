-- Raises a squad alert and rallies to the leader the blackboard names.
---@param ctx BT.Context
---@return BT.Decision
local function rally(ctx)
	local alerts = ctx.blackboard.raise_alert()
	if ctx.blackboard.leader_ref == "" then
		return "failure"
	end
	if alerts > 1 then
		return "success"
	end
	return "running"
end

return rally
