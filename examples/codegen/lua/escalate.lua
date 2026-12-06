-- Buffs the acting entity's attack unless the target already carries a chill
-- that still has a while to run. The guard is one table the leaf writes, which
-- the host decodes against its declared shape before acting on it.
---@param ctx BT.Context
---@param args table
---@return BT.Decision
return function(ctx, args)
  local target = ctx.observe()
  if target == nil then
    return "failure"
  end

  if ctx.boost_unless("attack", {
    mode = "absent",
    id = "chill",
    modifier = { stat = "speed", min_remaining_ticks = 5 },
  }) then
    return "success"
  end

  return "failure"
end
