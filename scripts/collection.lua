-- A moderator leaves a request. The news script, running on its own, waits
-- for it with -await-collection. Requests lapse if nobody picks them up.
local p, op, now, stale = ARGV[1], ARGV[2], tonumber(ARGV[3]), tonumber(ARGV[4])
local call = redis.call
local info, request, listener = p..'collection', p..'collection-request', p..'collection-listener'
local state, updated, used, limit, resets = unpack(call('HMGET',info,'state','updated','used','limit','resets'))
local running = state == 'running' and tonumber(updated) + stale > now

if op == 'await' then
    call('SET',listener,1,'EX',15)
    if call('DEL',request) == 0 or running then return 'wait' end
    -- Close the gap until the first report, so a second request is refused.
    call('HSET',info,'state','running','started',now,'updated',now,'checked',0,'total',0,'message','')
    return 'start'
end
if op == 'request' then
    local user = ARGV[5]
    if barred(p,user,'',now) then return restriction end
    if not moderates(p..'u:'..user,'') then return '!Only Home moderators can manage drafts.' end
    if running or call('EXISTS',request) == 1 then return '!A collection is already running.' end
    if tonumber(limit or 0) > 0 and now < tonumber(resets) and tonumber(used) >= tonumber(limit) then
        return '!The daily limit of articles to check has been reached. Try again tomorrow.'
    end
    if call('EXISTS',listener) == 0 then return '!The news script is not listening. Try again later.' end
    call('SET',request,now,'EX',60)
    return 'ok'
end
return '!Unknown decision.'
